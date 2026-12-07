//go:build integration

package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
)

func TestPluginLifecycleAndChat(t *testing.T) {
	ctx := t.Context()
	t.Setenv("AUTH_PROVIDER_SECRET_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	var calls atomic.Int32
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer demo-token", r.Header.Get("Authorization"))
		var req struct {
			ID     uint64
			Method string
			Params struct{ Arguments map[string]any }
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		var result any = map[string]any{}
		switch req.Method {
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "lookup", "description": "Lookup deadline", "inputSchema": map[string]string{"type": "object"}}}}
		case "tools/call":
			calls.Add(1)
			require.Empty(t, req.Params.Arguments)
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": "Friday"}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(endpoint.Close)
	var root agentFakeClient
	provider := &asyncAgentProvider{stream: root.StreamChatCompletion}

	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.pluginHTTP = endpoint.Client()
	})
	h := NewAgentChatHandler(AgentChatDeps{Store: f.messages, SiteConfig: f.settings})
	commit := strings.Repeat("a", 40)
	first := commit
	h.d.pluginFetch = func(context.Context, string, string) (string, map[string]string, error) {
		return commit, map[string]string{"plugin.json": `{"name":"study","description":"Study deadlines"}`, "agents/study.md": "---\nname: study\ndescription: Help with study questions\nmax_steps: 2\n---\nCalculate carefully.", "skills/deadlines/SKILL.md": "---\nname: deadlines\ndescription: Find deadlines\n---\nUse the semester calendar.", "skills/deadlines/calendar.txt": "March", ".mcp.json": fmt.Sprintf(`{"mcpServers":{"wiki":{"type":"http","url":%q}}}`, endpoint.URL)}, nil
	}
	var mw auth.Middleware
	mux := http.NewServeMux()
	for _, pattern := range []string{"GET /admin", "POST /admin", "GET /admin/{id}", "DELETE /admin/{id}", "PUT /admin/{id}", "POST /admin/{id}/sync", "POST /admin/{id}/activate"} {
		mux.Handle(pattern, mw.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h.AdminPlugins)))
	}
	mux.HandleFunc("/user/{agentId}", h.UserPlugins)
	call := func(method, path, role, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		return w.Body.String()
	}
	source := "https://git.example/" + uuid.NewString()
	var old string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT value FROM site_configs WHERE key='agent_plugin_allowed_sources'`).Scan(&old))
	policy := func(v string) {
		t.Helper()
		_, err := f.pool.Exec(ctx, `UPDATE site_configs SET value=$1 WHERE key='agent_plugin_allowed_sources'`, v)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		_, _ = f.pool.Exec(context.Background(), `UPDATE site_configs SET value=$1 WHERE key='agent_plugin_allowed_sources'`, old)
	})
	allow := fmt.Sprintf("[%q]", source)
	policy(allow)
	create := fmt.Sprintf(`{"name":"Studies","branch":"main","repository_url":%q}`, source+"/test")
	call("POST", "/admin", "user", create, 403)
	call("POST", "/admin", "admin", strings.Replace(create, source, "https://other.example", 1), 403)
	var created struct{ ID string }
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/admin", "admin", create, 201)), &created))
	id := created.ID
	path := "/admin/" + id
	t.Cleanup(func() { _, _ = f.pool.Exec(context.Background(), `DELETE FROM harness_plugins WHERE id=$1`, id) })
	call("POST", path+"/sync", "admin", "", 200)
	detail := call("GET", path, "admin", "", 200)
	require.Contains(t, detail, `"draft":{`)
	require.Contains(t, detail, "calendar.txt")
	activate := func(sha string, status int) {
		t.Helper()
		call("POST", path+"/activate", "admin", fmt.Sprintf(`{"commit":%q}`, sha), status)
	}
	policy("[]")
	activate(first, 403)
	policy(allow)
	activate(first, 204)
	commit = strings.Repeat("b", 40)
	call("POST", path+"/sync", "admin", "", 200)
	activate(commit, 204)
	activate(first, 204)
	save := fmt.Sprintf(`{"enabled":true,"available_to":"admins","connectors":[{"name":"wiki","url":%q,"enabled":true,"policy":"always_ask","bearer_token":"demo-token"}]}`, endpoint.URL)
	call("PUT", path, "admin", save, 204)
	require.JSONEq(t, "[]", call("GET", "/user/atlas", "user", "", 200))
	call("PUT", path, "admin", strings.Replace(save, "admins", "all", 1), 204)
	detail = call("GET", path, "admin", "", 200)
	require.NotContains(t, detail, "demo-token")
	require.Contains(t, detail, `"has_secret":true`)
	var encrypted string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT secret FROM harness_plugin_connectors WHERE plugin_id=$1`, id).Scan(&encrypted))
	require.True(t, strings.HasPrefix(encrypted, "enc:"))
	for _, on := range []bool{false, true} {
		call("PUT", "/user/atlas", "user", fmt.Sprintf(`{"id":%q,"enabled":%t}`, id, on), 204)
		live, err := f.messages.livePlugins(ctx, f.userID)
		require.NoError(t, err)
		require.Equal(t, on, len(live) == 1)
	}
	toolTurn := func(name, callID, args string) []ai.StreamChunk {
		return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Name: name, ID: callID, Arguments: args}}}, {FinishReason: "tool_calls", Done: true}}
	}
	child := pluginToolID("delegate", "study", id, "study")
	remote := pluginToolID("mcp", "lookup", id, first, "wiki", endpoint.URL, "always_ask", "lookup", `{"type":"object"}`)
	root.turns = [][]ai.StreamChunk{
		toolTurn("load_skill", "read", `{"name":"deadlines","resource":"calendar.txt"}`),
		toolTurn(child, "delegate", `{"request":"When?"}`),
		toolTurn("load_skill", "nested-skill", `{"name":"deadlines"}`),
		agentTextTurn("child answer"),
		toolTurn(remote, "lookup1", "{}"),
		toolTurn(remote, "lookup2", "{}"),
		agentTextTurn("Friday"),
		toolTurn(child, "again", `{"request":"Again?"}`),
		agentTextTurn("Finished"),
		toolTurn(pluginToolID("mcp", "lookup", id, first, "wiki", endpoint.URL, "always_allow", "lookup", `{"type":"object"}`), "lookup3", "{}"),
		agentTextTurn("Available"),
	}
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "/deadlines help"))
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, `"reason":"tool_approval"`)
	require.Zero(t, calls.Load())
	f.chatID = resp.Header.Get("X-Chat-Id")
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry := state["interrupts"].([]any)[0].(map[string]any)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Contains(t, wire, "Friday")
	require.EqualValues(t, 2, calls.Load(), wire)
	reqs := root.requests()
	require.NotEmpty(t, reqs)
	raw, _ := json.Marshal(reqs[0].Messages)
	require.Contains(t, string(raw), "Use the semester calendar.")
	raw, _ = json.Marshal(reqs[1].Messages)
	require.Contains(t, string(raw), "March")
	raw, _ = json.Marshal(reqs[4].Messages)
	require.Contains(t, string(raw), "child answer")
	_, err := f.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	require.NoError(t, err)
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/agent-events", f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, wire)
	var protocol protocolPage
	require.NoError(t, json.Unmarshal([]byte(wire), &protocol))
	require.Equal(t, 2, protocol.Steps[id+"/study"])
	kinds := map[string]int{}
	for _, event := range protocol.Events {
		kinds[event.Type]++
		if strings.HasPrefix(event.Type, "agent.subagent_") {
			require.Equal(t, id+"/study", event.Actor)
		}
	}
	require.Equal(t, 3, kinds["agent.skill_load"])
	require.Equal(t, 1, kinds["agent.subagent_start"])
	require.Equal(t, 1, kinds["agent.subagent_end"])
	// This agent has spent both reserved steps. Atlas can still answer.
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Try again"))
	require.Contains(t, wire, "Finished")
	reqs = root.requests()
	raw, _ = json.Marshal(reqs[len(reqs)-1].Messages)
	require.Contains(t, string(raw), "step_limit_reached")
	// Updating the policy without a token preserves the encrypted bearer.
	allowConnector := strings.Replace(strings.Replace(save, "admins", "all", 1), "always_ask", "always_allow", 1)
	allowConnector = strings.Replace(allowConnector, `,"bearer_token":"demo-token"`, "", 1)
	call("PUT", path, "admin", allowConnector, 204)
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Use the connector"))
	require.Contains(t, wire, "Available")
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.EqualValues(t, 3, calls.Load())
	policy("[]")
	require.JSONEq(t, "[]", call("GET", "/user/atlas", "admin", "", 200))
	activate(first, 403)
	call("DELETE", path, "admin", "", 204)
}
