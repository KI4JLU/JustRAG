package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/gitrepo"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// gitCommit is what a Git fetch must return.
var gitCommit = regexp.MustCompile(`^[a-f0-9]{40}$`)

// pluginCommit matches a revision: a Git commit SHA (40 hex) or the content
// hash of an uploaded zip (64 hex, agentplugin.ContentHash).
var pluginCommit = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func pluginPayload(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		return errPluginInput
	}
	return nil
}

func pluginReply(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		err = errPluginMissing
	}
	if err != nil {
		writeAsyncAgentError(r.Context(), w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if status == 204 {
		w.WriteHeader(status)
		return
	}
	httputil.WriteJSONCtx(r.Context(), w, status, v)
}

// AdminPlugins serves the system-admin plugin catalog and its commit lifecycle.
func (h *AgentChatHandler) AdminPlugins(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	// ServeMux also routes HEAD through the matching GET pattern.
	method := r.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	const collection = "/api/admin/agent-plugins"
	_, pattern, _ := strings.Cut(r.Pattern, " ")
	var action string
	switch method + " " + pattern {
	case "GET " + collection, "GET " + collection + "/{id}":
		action = "read"
	case "POST " + collection:
		action = "create"
	case "PUT " + collection + "/{id}":
		action = "update"
	case "DELETE " + collection + "/{id}":
		action = "delete"
	case "POST " + collection + "/{id}/sync":
		action = "sync"
	case "POST " + collection + "/{id}/webhook-secret":
		action = "rotate_webhook"
	case "DELETE " + collection + "/{id}/webhook-secret":
		action = "disable_webhook"
	case "POST " + collection + "/{id}/activate":
		action = "activate"
	default:
		writeAgentChatError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	ctx := r.Context()
	var id string
	if path := r.PathValue("id"); path != "" {
		v, err := uuid.Parse(path)
		if err != nil {
			pluginReply(w, r, 0, nil, errPluginMissing)
			return
		}
		id = v.String()
	}
	if action == "read" {
		if id == "" {
			rows, err := h.d.Store.pool.Query(ctx, pluginSummarySQL+" WHERE p.platform_key IS NULL OR p.live_commit IS NOT NULL ORDER BY lower(p.name),p.id")
			if err != nil {
				pluginReply(w, r, 0, nil, err)
				return
			}
			result, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pluginSummary, error) { return scanPlugin(row) })
			pluginReply(w, r, 200, result, err)
			return
		}
		var d pluginDetail
		err := pgx.BeginTxFunc(ctx, h.d.Store.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			var err error
			d, err = readPlugin(ctx, tx, id)
			return err
		})
		pluginReply(w, r, 200, d, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if action == "sync" {
		result, err := h.syncPlugin(ctx, id, "manual", "", auth.UserFromContext(ctx).ID)
		pluginReply(w, r, 200, map[string]string{"commit": result.commit}, err)
		return
	}
	var result any
	status := 204
	err := pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		diff := map[string]any{}
		if action == "create" {
			var err error
			id, err = createPlugin(ctx, tx, w, r, diff)
			if err != nil {
				return err
			}
			status = 201
			result = map[string]string{"id": id}
		} else {
			// A nil source is an uploaded plugin: no allowlist, no Git settings.
			var src *string
			var platform bool
			if err := tx.QueryRow(ctx, `SELECT repository_url,platform_key IS NOT NULL FROM harness_plugins WHERE id=$1 FOR UPDATE`, id).Scan(&src, &platform); err != nil {
				return err
			}
			if platform && action != "update" {
				// Its content comes with the release: switch it off instead of deleting it.
				return errPluginInput
			}
			switch action {
			case "delete":
				if _, err := tx.Exec(ctx, `DELETE FROM harness_plugins WHERE id=$1`, id); err != nil {
					return err
				}
			case "update":
				if err := updatePlugin(ctx, tx, id, src, platform, w, r, diff); err != nil {
					return err
				}
			case "rotate_webhook", "disable_webhook":
				if src == nil {
					return errPluginInput
				}
				secret, err := setPluginWebhook(ctx, tx, id, action == "rotate_webhook")
				if err != nil {
					return err
				}
				if secret != "" {
					status = 200
					result = map[string]string{"secret": secret}
				}
			case "activate":
				var in struct {
					Commit string `json:"commit"`
				}
				if pluginPayload(w, r, &in) != nil || !pluginCommit.MatchString(in.Commit) {
					return errPluginInput
				}
				if src != nil {
					if err := checkPluginSource(ctx, tx, *src); err != nil {
						return err
					}
				}
				var invalid *string
				if err := tx.QueryRow(ctx, `SELECT validation_error FROM harness_plugin_snapshots WHERE plugin_id=$1 AND commit=$2 AND repository_url IS NOT DISTINCT FROM $3`, id, in.Commit, src).Scan(&invalid); err != nil {
					return err
				}
				if invalid != nil {
					return &agui.InputError{Status: 422, Code: "agent_plugin_invalid_snapshot"}
				}
				if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET live_commit=$2 WHERE id=$1`, id, in.Commit); err != nil {
					return err
				}
				diff["commit"] = in.Commit
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO admin_audit_logs(operator_id,action,target_type,target_id,diff) VALUES ($1,$2,'harness_plugin',$3,$4)`, auth.UserFromContext(ctx).ID, "agent_plugin."+action, id, diff)
		return err
	})
	pluginReply(w, r, status, result, err)
}

func createPlugin(ctx context.Context, tx pgx.Tx, w http.ResponseWriter, r *http.Request, diff map[string]any) (string, error) {
	var in struct {
		pluginSyncSettings
		Name       string `json:"name"`
		Repository string `json:"repository_url"`
		Branch     string `json:"branch"`
	}
	if err := pluginPayload(w, r, &in); err != nil {
		return "", err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || strings.ContainsRune(in.Name, 0) || !gitrepo.ValidPluginBranch(in.Branch) || !agentplugin.ValidURL(in.Repository) {
		return "", errPluginInput
	}
	if err := checkPluginSource(ctx, tx, in.Repository); err != nil {
		return "", err
	}
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO harness_plugins(name,repository_url,branch) VALUES($1,$2,$3) RETURNING id::text`, in.Name, in.Repository, in.Branch).Scan(&id)
	if pgxutil.IsUniqueViolation(err) {
		return "", &agui.InputError{Status: 409, Code: "agent_plugin_exists"}
	}
	if err != nil {
		return "", err
	}

	diff["name"], diff["repository_url"], diff["branch"] = in.Name, in.Repository, in.Branch
	return id, applyPluginSettings(ctx, tx, id, in.pluginSyncSettings, diff)
}

type connectorUpdate struct {
	Name    string  `json:"name"`
	URL     string  `json:"url"`
	Enabled *bool   `json:"enabled"`
	Policy  string  `json:"policy"`
	Bearer  *string `json:"bearer_token"`
}

func updatePlugin(ctx context.Context, tx pgx.Tx, id string, src *string, platform bool, w http.ResponseWriter, r *http.Request, diff map[string]any) error {
	var in struct {
		pluginSyncSettings
		Repository  *string           `json:"repository_url"`
		Branch      *string           `json:"branch"`
		Enabled     *bool             `json:"enabled"`
		AvailableTo string            `json:"available_to"`
		Connectors  []connectorUpdate `json:"connectors"`
	}
	if src == nil {
		// An explicit null decodes like an omitted field, so look at the keys.
		if err := refuseGitKeys(w, r); err != nil {
			return err
		}
	}
	if pluginPayload(w, r, &in) != nil || in.AvailableTo != "" && in.AvailableTo != "admins" && in.AvailableTo != "all" || len(in.Connectors) > 16 {
		return errPluginInput
	}
	// An uploaded plugin stays one: it has no source, credential or sync settings.
	if src == nil && (in.Repository != nil || in.Branch != nil || in.Credential != nil || in.SyncSchedule != nil || in.AutoActivate != nil) {
		return errPluginInput
	}
	if platform && len(in.Connectors) > 0 {
		return errPluginInput // only its switch and audience are the admin's
	}
	if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET enabled=COALESCE($2,enabled),available_to=COALESCE(NULLIF($3,''),available_to) WHERE id=$1`, id, in.Enabled, in.AvailableTo); err != nil {
		return err
	}
	if in.Branch != nil && !gitrepo.ValidPluginBranch(*in.Branch) {
		return errPluginInput
	}
	if in.Repository != nil && *in.Repository != *src {
		if (in.Credential != nil && in.Credential.Token != nil && *in.Credential.Token != "") || !agentplugin.ValidURL(*in.Repository) {
			return errPluginInput
		}
		if err := checkPluginSource(ctx, tx, *in.Repository); err != nil {
			return err
		}
		// A new source starts with fresh activation, connector and webhook trust.
		if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET repository_url=$2,branch=COALESCE($3,branch),credential='',webhook_secret='',webhook_version=gen_random_uuid(),live_commit=NULL,newest_commit=NULL WHERE id=$1`, id, *in.Repository, in.Branch); err != nil {
			return pluginUpdateError(err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM harness_plugin_connectors WHERE plugin_id=$1`, id); err != nil {
			return err
		}
		diff["repository_url"] = *in.Repository
		diff["credential_updated"] = true
	}
	if in.Branch != nil {
		if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET webhook_version=CASE WHEN branch<>$2 THEN gen_random_uuid() ELSE webhook_version END,branch=$2 WHERE id=$1`, id, *in.Branch); err != nil {
			return pluginUpdateError(err)
		}
		diff["branch"] = *in.Branch
	}
	if err := applyPluginSettings(ctx, tx, id, in.pluginSyncSettings, diff); err != nil {
		return err
	}
	seen := map[[2]string]bool{}
	for _, c := range in.Connectors {
		key := [2]string{c.Name, c.URL}
		if seen[key] || c.Enabled == nil || c.Policy != "always_allow" && c.Policy != "always_ask" {
			return errPluginInput
		}
		seen[key] = true
		var secret *string
		if c.Bearer != nil {
			if len(*c.Bearer) > 4096 || strings.ContainsAny(*c.Bearer, "\r\n\x00") {
				return errPluginInput
			}
			v, err := authhandler.EncryptProviderSecret(*c.Bearer)
			if err != nil {
				return &agui.InputError{Status: 503, Code: "agent_plugin_secret_unavailable"}
			}
			secret = &v
		}
		tag, err := tx.Exec(ctx, `INSERT INTO harness_plugin_connectors(plugin_id,name,url,enabled,policy,secret)
   SELECT $1,$2,$3,$4,$5,COALESCE($6::text,'') WHERE EXISTS(
   SELECT 1 FROM harness_plugin_snapshots s JOIN harness_plugins p ON p.id=s.plugin_id
   WHERE p.id=$1 AND s.commit IN(p.live_commit,p.newest_commit) AND s.content->'connectors'->$2->>'url'=$3)
   ON CONFLICT(plugin_id,name,url) DO UPDATE SET enabled=EXCLUDED.enabled,policy=EXCLUDED.policy,secret=COALESCE($6,harness_plugin_connectors.secret),
   definition_id=CASE WHEN (harness_plugin_connectors.enabled,harness_plugin_connectors.policy,harness_plugin_connectors.secret)
      IS DISTINCT FROM (EXCLUDED.enabled,EXCLUDED.policy,COALESCE($6,harness_plugin_connectors.secret))
      THEN EXCLUDED.definition_id ELSE harness_plugin_connectors.definition_id END`, id, c.Name, c.URL, *c.Enabled, c.Policy, secret)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errPluginInput
		}
	}
	if in.Enabled != nil {
		diff["enabled"] = *in.Enabled
	}
	if in.AvailableTo != "" {
		diff["available_to"] = in.AvailableTo
	}
	changes := make([]map[string]any, 0, len(in.Connectors))
	for _, c := range in.Connectors {
		changes = append(changes, map[string]any{"name": c.Name, "url": c.URL, "policy": c.Policy, "enabled": *c.Enabled, "credential_updated": c.Bearer != nil})
	}
	diff["connectors"] = changes
	return nil
}
