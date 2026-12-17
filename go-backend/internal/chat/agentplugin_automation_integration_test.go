//go:build integration

package chat

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/gitrepo"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/syncsched"
)

type pluginTestQueue struct{ tasks []*asynq.Task }

func (q *pluginTestQueue) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, t)
	return nil, nil
}
func (q *pluginTestQueue) EnqueueContext(_ context.Context, t *asynq.Task, o ...asynq.Option) (*asynq.TaskInfo, error) {
	return q.Enqueue(t, o...)
}

func pluginTestSetting(t *testing.T, f *asyncAgentFixture, key, value string) {
	t.Helper()
	var old string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT value FROM site_configs WHERE key=$1`, key).Scan(&old))
	_, err := f.pool.Exec(t.Context(), `UPDATE site_configs SET value=$2 WHERE key=$1`, key, value)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := f.pool.Exec(context.Background(), `UPDATE site_configs SET value=$2 WHERE key=$1`, key, old)
		require.NoError(t, err)
	})
}
func TestPluginAutomation(t *testing.T) {
	ctx := t.Context()
	t.Setenv("AUTH_PROVIDER_SECRET_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	f := newAsyncAgentFixture(t, &asyncAgentProvider{}, func(d *AgentChatDeps) { d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true" })
	pluginTestSetting(t, f, "agent_chat_enabled", "true")
	pluginTestSetting(t, f, agentplugin.SourcesKey, `["https://git.example/study"]`)
	_, err := f.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	require.NoError(t, err)
	notify := notifications.NewService(notifications.NewStore(f.pool), nil, nil, false)
	q := &pluginTestQueue{}
	h := NewAgentChatHandler(AgentChatDeps{Store: f.messages, SiteConfig: f.settings, PluginQueue: q})
	expectedToken := "private-fixture-token"
	commit := strings.Repeat("a", 40)
	files := map[string]string{"AGENTS.md": "hello"}
	h.d.pluginFetch = func(_ context.Context, _, _ string, c *gitrepo.PluginCredential) (string, map[string]string, error) {
		if expectedToken != "" {
			require.NotNil(t, c)
			require.Equal(t, expectedToken, c.Token)
		} else {
			require.Nil(t, c)
		}
		return commit, files, nil
	}
	mux := http.NewServeMux()
	for _, pattern := range []string{"POST /api/admin/agent-plugins", "PUT /api/admin/agent-plugins/{id}", "GET /api/admin/agent-plugins/{id}", "POST /api/admin/agent-plugins/{id}/sync", "POST /api/admin/agent-plugins/{id}/activate", "POST /api/admin/agent-plugins/{id}/webhook-secret", "DELETE /api/admin/agent-plugins/{id}/webhook-secret"} {
		mux.HandleFunc(pattern, h.AdminPlugins)
	}
	mux.HandleFunc("POST /api/webhooks/agent-plugins/{id}", h.PluginWebhook)
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: "admin"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "private-fixture-token")
		var v map[string]any
		if w.Body.Len() > 0 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v))
		}
		return v
	}
	id := call("POST", "/api/admin/agent-plugins", `{"name":"Study","repository_url":"https://git.example/study/a","branch":"main","credential":{"token":"private-fixture-token"},"sync_schedule":"nightly"}`, 201)["id"].(string)
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, id) })
	path := "/api/admin/agent-plugins/" + id
	get := func() map[string]any { return call("GET", path, "", 200) }
	require.Equal(t, true, get()["has_credential"])
	var stored string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT credential FROM harness_plugins WHERE id=$1`, id).Scan(&stored))
	require.True(t, strings.HasPrefix(stored, "enc:"))
	sweep := syncsched.New(q, f.settings, agentplugin.ScheduleStore{Pool: f.pool})
	now := time.Now()
	sweep.Tick(ctx, now)
	require.Empty(t, q.tasks)
	sweep.Tick(ctx, now.Add(25*time.Hour))
	require.Len(t, q.tasks, 1)
	run := func() {
		t.Helper()
		require.Len(t, q.tasks, 1)
		require.NoError(t, h.pluginSyncJob(notify)(ctx, q.tasks[0]))
		q.tasks = nil
	}
	run()
	require.Equal(t, "nightly", get()["last_sync_trigger"])
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM notifications WHERE user_id=$1 AND type='announcement' AND data->>'status'='draft' AND data->>'plugin_id'=$2`, f.userID, id))
	require.Nil(t, get()["live_commit"])
	call("PUT", path, `{"auto_activate":true}`, 204)
	secret := call("POST", path+"/webhook-secret", "", 200)["secret"].(string)
	push := func(plugin, forge, secret, branch string) {
		t.Helper()
		body := fmt.Sprintf(`{"ref":"refs/heads/%s"}`, branch)
		r := httptest.NewRequest("POST", "/api/webhooks/agent-plugins/"+plugin, strings.NewReader(body))
		if forge == "gitlab" {
			r.Header.Set("X-Gitlab-Event", "Push Hook")
			r.Header.Set("X-Gitlab-Token", secret)
		} else {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(body))
			r.Header.Set("X-GitHub-Event", "push")
			r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equal(t, 202, w.Code)
		require.Empty(t, w.Body.String())
	}
	for _, forge := range []string{"gitlab", "github"} {
		push(id, forge, "incorrect", "main")
		push(id, forge, secret, "other")
		push(uuid.NewString(), forge, secret, "main")
		require.Empty(t, q.tasks)
		push(id, forge, secret, "main")
		run()
	}
	commit = strings.Repeat("b", 40)
	push(id, "github", secret, "main")
	run()
	require.Equal(t, commit, get()["live_commit"])
	require.Equal(t, "activated", get()["last_sync_status"])
	live := commit
	for i, file := range []struct{ name, body string }{
		{".mcp.json", `{"mcpServers":{"wiki":{"type":"http","url":"https://mcp.example"}}}`},
		{"agents/study.md", "---\nname: study\ndescription: Help\ntools: [kb_search]\n---\nStudy"},
		{"plugin.json", "invalid"},
	} {
		commit = strings.Repeat(fmt.Sprintf("%x", i+10), 39) + "1"
		files[file.name] = file.body
		push(id, "gitlab", secret, "main")
		run()
		require.Equal(t, live, get()["live_commit"])
		require.Equal(t, commit, get()["newest_commit"])
		require.Equal(t, "draft", get()["last_sync_status"])
		delete(files, file.name)
	}
	require.Equal(t, "agent_plugin_invalid_snapshot", get()["last_sync_error"])
	call("POST", path+"/activate", fmt.Sprintf(`{"commit":%q}`, commit), 422)
	push(id, "gitlab", secret, "main")
	rotated := call("POST", path+"/webhook-secret", "", 200)["secret"].(string)
	require.NotEqual(t, secret, rotated)
	run()
	// The job queued before the rotation is stale and changes nothing.
	require.Equal(t, "agent_plugin_invalid_snapshot", get()["last_sync_error"])
	// The refused revision parses now (files fixed at the same SHA, as after a
	// parser upgrade): its error clears, but it waits for review even with
	// automatic activation on.
	call("POST", path+"/sync", "", 200)
	require.Nil(t, get()["last_sync_error"])
	require.Equal(t, live, get()["live_commit"])
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM harness_plugin_snapshots WHERE plugin_id=$1 AND commit=$2 AND validation_error IS NOT NULL`, id, commit))
	push(id, "github", secret, "main")
	require.Empty(t, q.tasks)
	push(id, "gitlab", rotated, "main")
	call("DELETE", path+"/webhook-secret", "", 204)
	run()
	require.Equal(t, false, get()["webhook_enabled"])
	call("PUT", path, `{"repository_url":"https://git.example/study/b"}`, 204)
	expectedToken = ""
	require.Equal(t, false, get()["has_credential"])
	require.Nil(t, get()["live_commit"])
	call("PUT", path, `{"credential":{"token":"replacement"}}`, 204)
	require.Equal(t, true, get()["has_credential"])
	call("PUT", path, `{"credential":{"token":""}}`, 204)
	require.Equal(t, false, get()["has_credential"])
	var audit string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT jsonb_agg(diff)::text FROM admin_audit_logs WHERE target_id=$1`, id).Scan(&audit))
	require.Contains(t, audit, "credential_updated")
	require.NotContains(t, audit, "private-fixture-token")
	require.NotContains(t, audit, secret)
	commit = strings.Repeat("f", 40)
	call("POST", path+"/sync", "", 200)
	h.d.pluginFetch = func(context.Context, string, string, *gitrepo.PluginCredential) (string, map[string]string, error) {
		return "", nil, fmt.Errorf("private-fixture-token: %w", gitrepo.ErrPluginAuth)
	}
	require.Equal(t, "agent_plugin_auth_failed", call("POST", path+"/sync", "", 422)["error"])
	require.Equal(t, "agent_plugin_auth_failed", get()["last_sync_error"])
	call("PUT", path, `{"credential":{"token":"one-more"}}`, 204)
	call("PUT", path, `{"credential":""}`, 204)
	require.Equal(t, false, get()["has_credential"])
	// The source is locked before network I/O, across both worker and API replicas.
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	h.d.pluginFetch = func(fetchCtx context.Context, _, _ string, _ *gitrepo.PluginCredential) (string, map[string]string, error) {
		close(started)
		select {
		case <-release:
		case <-fetchCtx.Done():
			return "", nil, fetchCtx.Err()
		}
		return commit, files, nil
	}
	done := make(chan error, 1)
	go func() { _, err := h.syncPlugin(ctx, id, "nightly", "", ""); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("sync returned before fetch: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("sync did not start")
	}
	_, err = f.pool.Exec(ctx, `SELECT id FROM harness_plugins WHERE id=$1 FOR UPDATE NOWAIT`, id)
	var locked *pgconn.PgError
	require.ErrorAs(t, err, &locked)
	require.Equal(t, "55P03", locked.Code)
	release <- struct{}{}
	require.NoError(t, <-done)
}
