package chat

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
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

type runtimeConnector struct{ Name, URL, Policy, Secret, DefinitionID string }
type livePlugin struct {
	ID, Commit, Name string
	Content          agentplugin.Snapshot
	Connectors       []runtimeConnector
}

func (s *PGStore) livePlugins(ctx context.Context, user string) ([]livePlugin, error) {
	var plugins []livePlugin
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Uploaded plugins need no allowlist entry, so an empty list still reads them.
		sources, err := pluginSources(ctx, tx, false)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.id::text,p.live_commit,p.name,p.repository_url,s.content,COALESCE((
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
			if err := rows.Scan(&p.ID, &p.Commit, &p.Name, &src, &p.Content, &p.Connectors); err != nil {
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
