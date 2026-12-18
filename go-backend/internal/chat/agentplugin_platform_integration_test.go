//go:build integration

package chat

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/auth"
)

// Oracle: a shipped plugin is on for everyone after the first start, an
// update replaces its content and keeps every switch, admins can only switch
// it, and it goes when it no longer ships.
func TestPlatformPluginLifecycle(t *testing.T) {
	ctx := t.Context()
	f := workspaceFixture(t, &agentFakeClient{})
	store := f.messages
	t.Cleanup(func() {
		// Not t.Context(): it is cancelled before cleanups run.
		_, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE platform_key LIKE 'test-%'`)
	})
	release := func(body string) []agentplugin.PlatformPlugin {
		files := map[string]string{"plugin.json": `{"name":"Test Skill","description":"d"}`, "skills/test/SKILL.md": "---\nname: test\ndescription: d\n---\n" + body}
		snap, err := agentplugin.Parse(files)
		require.NoError(t, err)
		return []agentplugin.PlatformPlugin{{Key: "test-a", Commit: agentplugin.ContentHash(files), Snapshot: snap}}
	}
	live := func() []livePlugin {
		t.Helper()
		plugins, err := store.livePlugins(ctx, f.userID)
		require.NoError(t, err)
		return plugins
	}
	require.NoError(t, store.InstallPlatformPlugins(ctx, release("one")))
	require.NoError(t, store.InstallPlatformPlugins(ctx, release("one")), "every start installs again")
	got := live()
	require.Len(t, got, 1)
	require.Equal(t, "one", got[0].Content.Skills[0].Body)
	id := got[0].ID

	h := NewAgentChatHandler(AgentChatDeps{Store: store, SiteConfig: f.settings})
	mux := http.NewServeMux()
	for _, p := range []string{"GET /api/admin/agent-plugins/{id}", "PUT /api/admin/agent-plugins/{id}", "DELETE /api/admin/agent-plugins/{id}",
		"POST /api/admin/agent-plugins/{id}/sync", "POST /api/admin/agent-plugins/{id}/activate", "POST /api/admin/agent-plugins/{id}/webhook-secret"} {
		mux.HandleFunc(p, h.AdminPlugins)
	}
	mux.HandleFunc("POST /api/admin/agent-plugins/{id}/upload", h.AdminPluginUpload)
	call := func(method, path, contentType, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/agent-plugins/"+id+path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: auth.RoleAdmin})))
		require.Equal(t, want, w.Code, w.Body.String())
		return w.Body.String()
	}
	const js = "application/json"
	require.Contains(t, call("GET", "", js, "", 200), `"source":"platform"`)
	call("DELETE", "", js, "", 400)
	call("POST", "/sync", js, "", 400)
	call("POST", "/webhook-secret", js, "", 400)
	call("POST", "/activate", js, `{"commit":"`+got[0].Commit+`"}`, 400)
	contentType, zip := uploadBody(t, "", uploadZip(t, map[string]string{"SKILL.md": "---\nname: test\ndescription: d\n---\nmine"}))
	call("POST", "/upload", contentType, zip.String(), 400)
	call("PUT", "", js, `{"repository_url":"https://example.org/x"}`, 400)
	call("PUT", "", js, `{"connectors":[{"name":"a","url":"https://example.org/x","enabled":true,"policy":"always_ask"}]}`, 400)

	// The admin's and the user's switches outlive the next release.
	call("PUT", "", js, `{"enabled":false,"available_to":"admins"}`, 204)
	require.NoError(t, store.InstallPlatformPlugins(ctx, release("two")))
	require.Empty(t, live())
	call("PUT", "", js, `{"enabled":true,"available_to":"all"}`, 204)
	got = live()
	require.Equal(t, id, got[0].ID)
	require.Equal(t, "two", got[0].Content.Skills[0].Body)
	skills := httptest.NewRecorder()
	list := httptest.NewRequest("GET", "/api/agents/atlas/skills", nil).WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: auth.RoleUser}))
	list.SetPathValue("agentId", "atlas")
	h.UserSkills(skills, list)
	require.Equal(t, 200, skills.Code, skills.Body.String())
	require.Contains(t, skills.Body.String(), `{"command":"test","name":"test","description":"d","plugin_id":"`+id+`","plugin_name":"Test Skill","platform":true}`)
	_, err := f.pool.Exec(ctx, `INSERT INTO harness_plugin_preferences(user_id,plugin_id,enabled) VALUES($1,$2,false)`, f.userID, id)
	require.NoError(t, err)
	require.NoError(t, store.InstallPlatformPlugins(ctx, release("three")))
	require.Empty(t, live())

	// Gone from this release, back with the next as the same plugin.
	require.NoError(t, store.InstallPlatformPlugins(ctx, nil))
	_, err = f.pool.Exec(ctx, `UPDATE harness_plugin_preferences SET enabled=true WHERE plugin_id=$1`, id)
	require.NoError(t, err)
	require.Empty(t, live())
	r := httptest.NewRequest("GET", "/api/admin/agent-plugins", nil)
	r.Pattern = "GET /api/admin/agent-plugins"
	w := httptest.NewRecorder()
	h.AdminPlugins(w, r.WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: auth.RoleAdmin})))
	require.NotContains(t, w.Body.String(), id)
	require.NoError(t, store.InstallPlatformPlugins(ctx, release("four")))
	require.Equal(t, id, live()[0].ID)
}
