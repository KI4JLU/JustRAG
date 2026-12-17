package chat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/gitrepo"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/notifications"
)

type pluginSyncResult struct{ commit, status, code string }
type pluginSyncSource struct {
	src, branch                      *string
	secret, schedule, webhookVersion string
	webhook, automatic               bool
	live                             *string
}

func changedPermissions(live, next agentplugin.Snapshot) bool {
	grants := func(s agentplugin.Snapshot) map[[2]string]bool {
		set := map[[2]string]bool{}
		for _, a := range s.Agents {
			tools := a.Tools
			if tools == nil {
				tools = agentplugin.DefaultSubagentTools
			}
			for _, tool := range tools {
				set[[2]string{a.Name, tool}] = true
			}
		}
		return set
	}
	return !maps.Equal(live.Connectors, next.Connectors) || !maps.Equal(grants(live), grants(next))
}

// Serialize all triggers with source edits, activation and webhook rotation.
func (h *AgentChatHandler) syncPlugin(ctx context.Context, id, trigger, version, operator string) (pluginSyncResult, error) {
	var result pluginSyncResult
	var failure *agui.InputError
	err := pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		var src pluginSyncSource
		err := tx.QueryRow(ctx, `SELECT repository_url,branch,credential,sync_schedule,webhook_version::text,webhook_secret<>'',auto_activate,live_commit
   FROM harness_plugins WHERE id=$1 FOR UPDATE`, id).Scan(&src.src, &src.branch, &src.secret, &src.schedule, &src.webhookVersion, &src.webhook, &src.automatic, &src.live)
		if err != nil {
			return err
		}
		if src.src == nil || src.branch == nil {
			// An uploaded plugin has nothing to fetch; only a new upload changes it.
			if trigger == "manual" {
				return errPluginInput
			}
			return nil
		}
		if trigger != "manual" {
			var enabled bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM site_configs WHERE key='agent_chat_enabled' AND lower(btrim(value)) IN ('true','1'))`).Scan(&enabled); err != nil {
				return err
			}
			if !enabled || trigger == "nightly" && src.schedule != "nightly" || trigger == "webhook" && (!src.webhook || src.webhookVersion != version) {
				return nil
			}
		}
		result, err = h.fetchSnapshot(ctx, tx, id, trigger, src)
		if err != nil {
			if !errors.As(err, &failure) {
				return err
			}
			result.status = "failed"
			result.code = failure.Code
		}
		if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET last_sync_at=clock_timestamp(),last_sync_trigger=$2,last_sync_status=$3,last_sync_error=NULLIF($4,'') WHERE id=$1`, id, trigger, result.status, result.code); err != nil {
			return err
		}
		action := "agent_plugin.sync"
		if result.status == "activated" {
			action = "agent_plugin.auto_activate"
		}
		_, err = tx.Exec(ctx, `INSERT INTO admin_audit_logs(operator_id,action,target_type,target_id,diff) VALUES(NULLIF($1,'')::uuid,$2,'harness_plugin',$3,$4)`, operator, action, id, map[string]string{"trigger": trigger, "status": result.status, "commit": result.commit, "error": result.code})
		return err
	})
	if err == nil && failure != nil {
		return result, failure
	}
	return result, err
}

func (h *AgentChatHandler) fetchSnapshot(ctx context.Context, tx pgx.Tx, id, trigger string, src pluginSyncSource) (result pluginSyncResult, err error) {
	// syncPlugin returned before this for an uploaded plugin.
	repo, branch := *src.src, *src.branch
	if err := checkPluginSource(ctx, tx, repo); err != nil {
		return result, err
	}
	var cred *gitrepo.PluginCredential
	if src.secret != "" {
		raw, err := authhandler.DecryptProviderSecret(src.secret)
		if err != nil || json.Unmarshal([]byte(raw), &cred) != nil || cred == nil || cred.Token == "" {
			return result, errPluginSecret
		}
	}
	fetch := h.d.pluginFetch
	if fetch == nil {
		fetch = gitrepo.FetchPlugin
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	commit, files, err := fetch(fetchCtx, repo, branch, cred)
	if err != nil || !gitCommit.MatchString(commit) {
		code := "agent_plugin_fetch_failed"
		if errors.Is(err, gitrepo.ErrPluginAuth) {
			code = "agent_plugin_auth_failed"
		}
		if errors.Is(err, gitrepo.ErrPluginNotFound) {
			code = "agent_plugin_repository_not_found"
		}
		return result, &agui.InputError{Status: 422, Code: code}
	}
	snap, parseErr := agentplugin.Parse(files)
	if parseErr != nil {
		result.code = "agent_plugin_invalid_snapshot"
		// The parser's reasons name at most a repository path; the admin response carries only the code.
		logctx.From(ctx).Warn("agent plugin snapshot rejected", "plugin_id", id, "commit", commit, "trigger", trigger, "error", parseErr)
		if trigger == "manual" {
			return result, &agui.InputError{Status: 422, Code: result.code}
		}
		// Only persist safe review metadata for a rejected repository.
		snap = agentplugin.Snapshot{Agents: []agentplugin.Agent{}, Skills: []agentplugin.Skill{}, Connectors: map[string]agentplugin.Connector{}, Warnings: []string{result.code}}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO harness_plugin_snapshots(plugin_id,commit,content,repository_url,validation_error)
 VALUES($1,$2,$3,$4,NULLIF($5,''))
 ON CONFLICT(plugin_id,commit) DO NOTHING`, id, commit, snap, repo, result.code)
	if err != nil {
		return result, err
	}
	if tag.RowsAffected() == 0 {
		// A fork can share a SHA with the prior source. Keep its immutable content
		// and require review even when the new source enables automatic activation.
		// A revision refused before (an older parser) that parses now takes the
		// new content: it was never activated, and it still needs review.
		var invalid *string
		if err := tx.QueryRow(ctx, `UPDATE harness_plugin_snapshots SET repository_url=$3,
 content=CASE WHEN validation_error IS NOT NULL AND $4='' THEN $5 ELSE content END,
 validation_error=CASE WHEN $4='' THEN NULL ELSE validation_error END
 WHERE plugin_id=$1 AND commit=$2 RETURNING validation_error`, id, commit, repo, result.code, snap).Scan(&invalid); err != nil {
			return result, err
		}
		if invalid != nil {
			result.code = *invalid
		}
	}
	result.commit = commit
	result.status = "draft"
	if src.live != nil && *src.live == commit {
		result.status = "unchanged"
	}
	if tag.RowsAffected() > 0 && trigger != "manual" && src.automatic && parseErr == nil {
		var live agentplugin.Snapshot
		if src.live != nil {
			if err := tx.QueryRow(ctx, `SELECT content FROM harness_plugin_snapshots WHERE plugin_id=$1 AND commit=$2`, id, *src.live).Scan(&live); err != nil {
				return result, err
			}
		}
		if !changedPermissions(live, snap) {
			result.status = "activated"
		}
	}
	_, err = tx.Exec(ctx, `UPDATE harness_plugins SET newest_commit=$2,live_commit=CASE WHEN $3 THEN $2 ELSE live_commit END WHERE id=$1`, id, commit, result.status == "activated")
	return result, err
}

// NewPluginSyncJob handles scheduled and authenticated push jobs. All expected
// source failures are committed to the catalog; only infrastructure failures retry.
func NewPluginSyncJob(store *PGStore, notify *notifications.Service) func(context.Context, *asynq.Task) error {
	h := NewAgentChatHandler(AgentChatDeps{Store: store})
	return h.pluginSyncJob(notify)
}
func (h *AgentChatHandler) pluginSyncJob(notify *notifications.Service) func(context.Context, *asynq.Task) error {
	return func(ctx context.Context, t *asynq.Task) error {
		var p jobs.PluginSyncPayload
		if json.Unmarshal(t.Payload(), &p) != nil || p.Trigger != "nightly" && p.Trigger != "webhook" {
			return asynq.SkipRetry
		}
		ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		res, err := h.syncPlugin(ctx, p.ID, p.Trigger, p.Version, "")
		var expected *agui.InputError
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil && !errors.As(err, &expected) {
			return err
		}
		if notify != nil && (res.status == "failed" || res.status == "draft") {
			h.notifyPluginAdmins(ctx, notify, p, res)
		}

		return nil
	}
}

func (h *AgentChatHandler) notifyPluginAdmins(ctx context.Context, notify *notifications.Service, p jobs.PluginSyncPayload, res pluginSyncResult) {
	rows, err := h.d.Store.pool.Query(ctx, `SELECT id::text FROM users WHERE role IN ('admin','superadmin') AND disabled_at IS NULL`)
	var ids []string
	if err == nil {
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		logctx.From(ctx).Warn("list plugin notification recipients", "error", err)
		return
	}
	message := "Ein Plugin-Entwurf wartet auf Prüfung."
	if res.status == "failed" {
		message = "Ein Plugin konnte nicht synchronisiert werden."
	}
	notify.Notify(ctx, notifications.Event{Type: notifications.TypeAnnouncement, CoalesceKey: "plugin-sync:" + p.ID, Data: map[string]any{
		"title": "Atlas Agent · Plugin-Synchronisierung", "text": message + " " + p.ID,
		"plugin_id": p.ID, "trigger": p.Trigger, "status": res.status, "error": res.code, "commit": res.commit,
	}}, ids...)
}
