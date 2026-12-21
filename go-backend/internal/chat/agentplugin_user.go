package chat

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/httputil"
)

type userPlugin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

const availablePluginsSQL = ` FROM harness_plugins p JOIN harness_plugin_snapshots s ON s.plugin_id=p.id AND s.commit=p.live_commit
 JOIN users u ON u.id=$1 LEFT JOIN harness_plugin_preferences pref ON pref.plugin_id=p.id AND pref.user_id=u.id
 WHERE p.enabled AND (p.available_to='all' OR u.role IN ('admin','superadmin'))`

func (h *AgentChatHandler) UserPlugins(w http.ResponseWriter, r *http.Request) {
	user, def := h.availableAgent(w, r)
	if def == nil {
		return
	}
	ctx := r.Context()
	list := []userPlugin{}
	var id string
	var enabled *bool
	switch r.Method {
	case http.MethodPut:
		var in struct {
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
		}
		if pluginPayload(w, r, &in) != nil || in.Enabled == nil {
			pluginReply(w, r, 0, nil, errPluginInput)
			return
		}
		v, err := uuid.Parse(in.ID)
		if err != nil {
			pluginReply(w, r, 0, nil, errPluginInput)
			return
		}
		id, enabled = v.String(), in.Enabled
	case http.MethodGet, http.MethodHead:
	default:
		writeAgentChatError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	err := pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		sources, err := pluginSources(ctx, tx, enabled != nil)
		if err != nil {
			return err
		}
		if enabled != nil {
			var src *string
			err := tx.QueryRow(ctx, "SELECT p.repository_url"+availablePluginsSQL+" AND p.id=$2 FOR SHARE OF p", user.ID, id).Scan(&src)
			if err != nil {
				return err
			}
			if !pluginSourceAllowed(sources, src) {
				return errPluginMissing
			}
			_, err = tx.Exec(ctx, `INSERT INTO harness_plugin_preferences(user_id,plugin_id,enabled) VALUES($1,$2,$3)
    ON CONFLICT(user_id,plugin_id) DO UPDATE SET enabled=EXCLUDED.enabled`, user.ID, id, *enabled)
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.id::text,p.name,s.content->'manifest'->>'description',COALESCE(pref.enabled,true),p.repository_url`+availablePluginsSQL+" ORDER BY lower(p.name),p.id", user.ID)
		if err != nil {
			return err
		}
		var p userPlugin
		var src *string
		_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.Name, &p.Description, &p.Enabled, &src}, func() error {
			if pluginSourceAllowed(sources, src) {
				list = append(list, p)
			}
			return nil
		})
		return err
	})
	if enabled != nil {
		pluginReply(w, r, 204, nil, err)
		return
	}
	pluginReply(w, r, 200, list, err)
}

type userSkill struct {
	// Command is what follows the slash at the start of a message.
	Command     string `json:"command"`
	Name        string `json:"name"`
	Description string `json:"description"`
	PluginID    string `json:"plugin_id"`
	PluginName  string `json:"plugin_name"`
	// Platform: the skill ships with Atlas.
	Platform bool `json:"platform"`
}

// UserSkills lists the skills a /command at the start of the caller's next
// message loads: those of the plugins a turn would load, unless the agent
// blocks load_skill. For the composer's skill picker.
func (h *AgentChatHandler) UserSkills(w http.ResponseWriter, r *http.Request) {
	user, def := h.availableAgent(w, r)
	if def == nil {
		return
	}
	list := []userSkill{}
	if def.ToolLevel("load_skill") == ToolBlock {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, list)
		return
	}
	plugins, err := h.d.Store.liveSkillCatalog(r.Context(), user.ID)
	if err != nil {
		writeAsyncAgentError(r.Context(), w, fmt.Errorf("list skills: %w", err))
		return
	}
	command := skillCommands(plugins)
	for _, p := range plugins {
		for _, s := range p.Content.Skills {
			list = append(list, userSkill{Command: command(p.ID, s.Name), Name: s.Name, Description: s.Description,
				PluginID: p.ID, PluginName: p.Name, Platform: p.Platform})
		}
	}
	slices.SortFunc(list, func(a, b userSkill) int {
		// Atlas's own skills first, then by name.
		if a.Platform != b.Platform {
			if a.Platform {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Command, b.Command))
	})
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, list)
}

type runtimeConnector struct{ Name, URL, Policy, Secret, DefinitionID string }
type livePlugin struct {
	ID, Commit, Name string
	// Platform: the plugin ships with Atlas (harness_plugins.platform_key).
	Platform   bool
	Content    agentplugin.Snapshot
	Connectors []runtimeConnector
}

// liveSkillCatalog is livePlugins with only what the skill list needs —
// each plugin's id, name, platform flag and its skills' names and
// descriptions — under the same filter: no bodies, resources or connectors.
func (s *PGStore) liveSkillCatalog(ctx context.Context, user string) ([]livePlugin, error) {
	var plugins []livePlugin
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		sources, err := pluginSources(ctx, tx, false)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.id::text,p.name,p.platform_key IS NOT NULL,p.repository_url,COALESCE((
     SELECT jsonb_agg(jsonb_build_object('name',sk->>'name','description',sk->>'description') ORDER BY ord)
     FROM jsonb_array_elements(CASE WHEN jsonb_typeof(s.content->'skills')='array' THEN s.content->'skills' ELSE '[]'::jsonb END) WITH ORDINALITY AS x(sk,ord)),'[]'::jsonb)`+
			availablePluginsSQL+" AND COALESCE(pref.enabled,true) ORDER BY p.id", user)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p livePlugin
			var src *string
			if err := rows.Scan(&p.ID, &p.Name, &p.Platform, &src, &p.Content.Skills); err != nil {
				return err
			}
			if pluginSourceAllowed(sources, src) {
				plugins = append(plugins, p)
			}
		}
		return rows.Err()
	})
	return plugins, err
}

func (s *PGStore) livePlugins(ctx context.Context, user string) ([]livePlugin, error) {
	var plugins []livePlugin
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Uploaded plugins need no allowlist entry, so an empty list still reads them.
		sources, err := pluginSources(ctx, tx, false)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.id::text,p.live_commit,p.name,p.platform_key IS NOT NULL,p.repository_url,s.content,COALESCE((
     SELECT jsonb_agg(jsonb_build_object('name',c.name,'url',c.url,'policy',c.policy,'secret',c.secret,'definitionID',c.definition_id) ORDER BY c.name)
     FROM harness_plugin_connectors c WHERE c.plugin_id=p.id AND c.enabled AND s.content->'connectors'->c.name->>'url'=c.url),'[]'::jsonb)`+
			availablePluginsSQL+" AND COALESCE(pref.enabled,true) ORDER BY p.id", user)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p livePlugin
			var src *string
			if err := rows.Scan(&p.ID, &p.Commit, &p.Name, &p.Platform, &src, &p.Content, &p.Connectors); err != nil {
				return err
			}
			if pluginSourceAllowed(sources, src) {
				plugins = append(plugins, p)
			}
		}
		return rows.Err()
	})
	return plugins, err
}
