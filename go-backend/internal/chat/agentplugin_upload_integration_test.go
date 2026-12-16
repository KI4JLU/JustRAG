//go:build integration

package chat

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
)

func uploadZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		require.NoError(t, err)
		_, err = f.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func uploadBody(t *testing.T, name string, data []byte) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if name != "" {
		require.NoError(t, mw.WriteField("name", name))
	}
	part, err := mw.CreateFormFile("file", "literature-review.zip")
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	return mw.FormDataContentType(), &buf
}

// Oracle: the documented upload contract — a revision per content hash, a
// draft until activated, no allowlist, no Git settings, and refusals that
// write nothing.
func TestPluginUploadLifecycle(t *testing.T) {
	ctx := t.Context()
	var root agentFakeClient
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: root.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	h := NewAgentChatHandler(AgentChatDeps{Store: f.messages, SiteConfig: f.settings})
	var old string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT value FROM site_configs WHERE key='agent_plugin_allowed_sources'`).Scan(&old))
	_, err := f.pool.Exec(ctx, `UPDATE site_configs SET value='[]' WHERE key='agent_plugin_allowed_sources'`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `UPDATE site_configs SET value=$1 WHERE key='agent_plugin_allowed_sources'`, old)
	})
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/agent-plugins/upload", h.AdminPluginUpload)
	mux.HandleFunc("POST /api/admin/agent-plugins/{id}/upload", h.AdminPluginUpload)
	for _, pattern := range []string{"GET /api/admin/agent-plugins/{id}", "PUT /api/admin/agent-plugins/{id}", "POST /api/admin/agent-plugins/{id}/sync",
		"POST /api/admin/agent-plugins/{id}/activate", "POST /api/admin/agent-plugins/{id}/webhook-secret"} {
		mux.HandleFunc(pattern, h.AdminPlugins)
	}
	mux.HandleFunc("/user/{agentId}", h.UserPlugins)
	send := func(method, path, contentType string, body *bytes.Buffer, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, body)
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		r = r.WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: auth.RoleAdmin}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		return w.Body.String()
	}
	call := func(method, path, body string, want int) string {
		t.Helper()
		return send(method, path, "application/json", bytes.NewBufferString(body), want)
	}
	type uploaded struct{ ID, Commit, raw string }
	upload := func(path, name string, files map[string]string, want int) (out uploaded) {
		t.Helper()
		ct, body := uploadBody(t, name, uploadZip(t, files))
		out.raw = send("POST", path, ct, body, want)
		if want < 300 {
			require.NoError(t, json.Unmarshal([]byte(out.raw), &out))
		}
		return out
	}
	countPlugins := func() (n int) {
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM harness_plugins`).Scan(&n))
		return n
	}
	skill := "---\nname: literature-review\ndescription: " + strings.Repeat("Research ", 63) + "\n---\nCoordinate the research.\n"
	v1 := map[string]string{
		"literature-review/SKILL.md":                 skill,
		"literature-review/references/researcher.md": "Researcher notes",
		"literature-review/references/report.md":     "Report notes",
	}
	before := countPlugins()
	// Refusals come before any write, with the sync's error code.
	invalid := map[string]map[string]string{
		"zip slip":     {"../SKILL.md": skill},
		"no skill":     {"README.md": "x"},
		"parse failed": {"literature-review/SKILL.md": "---\nname: Bad Name\ndescription: x\n---\nBody\n"},
	}
	for name, files := range invalid {
		t.Run(name, func(t *testing.T) {
			require.Contains(t, upload("/api/admin/agent-plugins/upload", "", files, 422).raw, "agent_plugin_invalid_snapshot")
		})
	}
	call("POST", "/api/admin/agent-plugins/upload", "{}", 400)
	ct, notZip := uploadBody(t, "", []byte("plain text"))
	send("POST", "/api/admin/agent-plugins/upload", ct, notZip, 422)
	ct, huge := uploadBody(t, "", make([]byte, agentplugin.MaxArchive+1))
	require.Contains(t, send("POST", "/api/admin/agent-plugins/upload", ct, huge, 413), "agent_plugin_upload_too_large")
	// A body cut before its closing boundary is refused, even with a complete file part.
	ct, whole := uploadBody(t, "", uploadZip(t, v1))
	truncated := bytes.NewBuffer(whole.Bytes()[:bytes.LastIndex(whole.Bytes(), []byte("--"))])
	send("POST", "/api/admin/agent-plugins/upload", ct, truncated, 400)
	// Cut right after an ordinary boundary: multipart.Reader reports a clean end there.
	ct, named := uploadBody(t, "x", uploadZip(t, v1))
	namedRaw := named.Bytes()
	cut := bytes.LastIndex(namedRaw, []byte("\r\n--"))
	afterFile := bytes.NewBuffer(append(bytes.Clone(namedRaw[:cut]), []byte("\r\n--"+strings.TrimPrefix(ct, "multipart/form-data; boundary=")+"\r\n")...))
	send("POST", "/api/admin/agent-plugins/upload", ct, afterFile, 400)
	require.Equal(t, before, countPlugins())

	// A single skill in one top folder becomes a plugin named after the skill.
	first := upload("/api/admin/agent-plugins/upload", "", v1, 201)
	require.Regexp(t, `^[a-f0-9]{64}$`, first.Commit)
	require.Equal(t, agentplugin.ContentHash(map[string]string{
		"skills/literature-review/SKILL.md":                 skill,
		"skills/literature-review/references/researcher.md": "Researcher notes",
		"skills/literature-review/references/report.md":     "Report notes",
	}), first.Commit)
	id := first.ID
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, id) })
	path := "/api/admin/agent-plugins/" + id
	var detail struct {
		pluginSummary
		Draft *agentplugin.Snapshot
		Live  *agentplugin.Snapshot
	}
	read := func() {
		t.Helper()
		require.NoError(t, json.Unmarshal([]byte(call("GET", path, "", 200)), &detail))
	}
	read()
	require.Equal(t, "literature-review", detail.Name)
	require.Equal(t, "upload", detail.Source)
	require.Nil(t, detail.Repository)
	require.Nil(t, detail.Branch)
	require.Nil(t, detail.Live)
	require.Equal(t, "draft", detail.State)
	require.Equal(t, "upload", *detail.LastSyncTrigger)
	require.Len(t, detail.Draft.Skills, 1)
	require.Equal(t, map[string]string{"references/researcher.md": "Researcher notes", "references/report.md": "Report notes"}, detail.Draft.Skills[0].Files)

	// Git-only actions do not apply.
	call("POST", path+"/sync", "", 400)
	call("POST", path+"/webhook-secret", "", 400)
	call("PUT", path, `{"repository_url":"https://git.example/x","branch":"main"}`, 400)
	call("PUT", path, `{"sync_schedule":"nightly"}`, 400)
	call("PUT", path, `{"auto_activate":true}`, 400)
	call("PUT", path, `{"Repository_URL":null,"enabled":true}`, 400)
	read()
	require.False(t, detail.Enabled, "a refused update changes nothing")
	other := upload("/api/admin/agent-plugins/upload", "Second copy", v1, 201) // a separate plugin with the same content
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, other.ID) })
	require.NotEqual(t, id, other.ID)
	upload(path+"/upload", "Renamed", v1, 400) // no name on a revision

	// Activation needs no allowlist entry; the user sees the plugin once it is on.
	call("POST", path+"/activate", `{"commit":"`+first.Commit+`"}`, 204)
	call("PUT", path, `{"enabled":true}`, 204)
	require.Contains(t, call("GET", "/user/atlas", "", 200), id)
	live, err := f.messages.livePlugins(ctx, f.userID)
	require.NoError(t, err)
	var mine *livePlugin
	for i := range live {
		if live[i].ID == id {
			mine = &live[i]
		}
	}
	require.NotNil(t, mine)
	turn := &pluginTurn{store: f.messages, plugins: live, user: f.userID}
	require.NoError(t, turn.authorize(ctx, id, first.Commit, nil))

	// A second upload is a draft beside the live revision; the same content
	// again is the same revision.
	v2 := map[string]string{"literature-review/SKILL.md": strings.Replace(skill, "Coordinate", "Plan", 1)}
	second := upload(path+"/upload", "", v2, 200)
	require.NotEqual(t, first.Commit, second.Commit)
	require.Equal(t, second.Commit, upload(path+"/upload", "", v2, 200).Commit)
	read()
	require.Equal(t, first.Commit, *detail.LiveCommit)
	require.Equal(t, second.Commit, *detail.NewestCommit)
	require.NotNil(t, detail.Draft)
	require.NoError(t, turn.authorize(ctx, id, first.Commit, nil), "a draft leaves the live revision in place")
	call("POST", path+"/activate", `{"commit":"`+second.Commit+`"}`, 204)
	require.ErrorIs(t, turn.authorize(ctx, id, first.Commit, nil), errPluginRevoked)
	// Roll back to the first upload.
	call("POST", path+"/activate", `{"commit":"`+first.Commit+`"}`, 204)
	read()
	require.Equal(t, first.Commit, *detail.LiveCommit)
	call("POST", path+"/activate", `{"commit":"`+strings.Repeat("c", 64)+`"}`, 404)

	// The Atlas Agent loads the uploaded skill by slash command.
	root.turns = [][]ai.StreamChunk{agentTextTurn("Researching")}
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "/literature-review Quantum batteries"))
	require.Equal(t, 200, resp.StatusCode, wire)
	reqs := root.requests()
	raw, _ := json.Marshal(reqs[len(reqs)-1].Messages)
	require.Contains(t, string(raw), "Coordinate the research.")
	var loads int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM harness_plugin_events WHERE kind='agent.skill_load' AND details->>'plugin_id'=$1 AND details->>'commit'=$2`, id, first.Commit).Scan(&loads))
	require.Equal(t, 1, loads)

	// A Git-backed plugin changes only through its branch.
	var git string
	require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO harness_plugins(name,repository_url,branch) VALUES('git','https://git.example/'||$1::text,'main') RETURNING id::text`, uuid.NewString()).Scan(&git))
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, git) })
	upload("/api/admin/agent-plugins/"+git+"/upload", "", v2, 400)
	// The schema keeps an uploaded plugin free of Git settings.
	_, err = f.pool.Exec(ctx, `UPDATE harness_plugins SET sync_schedule='nightly' WHERE id=$1`, id)
	require.Error(t, err)
}
