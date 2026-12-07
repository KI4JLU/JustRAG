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
	padding := strings.Repeat("x", 12<<10)
	var calls atomic.Int32
	var badSchema atomic.Bool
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
			result = map[string]any{"tools": []any{map[string]any{"name": "lookup", "description": "Lookup deadline Bearer demo-token", "inputSchema": map[string]string{"type": "object"}}}}
			if badSchema.Load() {
				result = map[string]any{"tools": []any{map[string]any{"name": "lookup", "inputSchema": []string{"string"}}}}
			}
		case "tools/call":
			calls.Add(1)
			require.Empty(t, req.Params.Arguments)
			result = map[string]any{"content": []any{map[string]string{"type": "text", "text": "Friday " + r.Header.Get("Authorization") + padding}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(endpoint.Close)
	var root agentFakeClient
	provider := &asyncAgentProvider{stream: root.StreamChatCompletion}

	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.pluginHTTP = endpoint.Client()
		prepare := d.prepare
		d.prepare = func(ctx context.Context, params ChatContextParams) (*ChatContext, error) {
			cc, err := prepare(ctx, params)
			if err == nil {
				cc.SystemPrompt += "\n\nCONTEXT:\n" + cc.Context
			}
			return cc, err
		}
		d.summaryFor = func(_ context.Context, transcript, _ string) (*ai.CompletionResult, error) {
			if !strings.Contains(transcript, "deadlines") {
				return nil, fmt.Errorf("missing skill from compacted conversation")
			}
			return &ai.CompletionResult{Content: "Reload the deadlines skill for the calendar.", PromptTokens: 25}, nil
		}
	})
	h := NewAgentChatHandler(AgentChatDeps{Store: f.messages, SiteConfig: f.settings})
	commit := strings.Repeat("a", 40)
	first := commit
	h.d.pluginFetch = func(context.Context, string, string) (string, map[string]string, error) {
		return commit, map[string]string{
			"plugin.json":                   `{"name":"study","description":"Study deadlines"}`,
			"AGENTS.md":                     "Shared study instructions.\n" + strings.Repeat("a", 8<<10),
			"agents/study.md":               "---\nname: study\ndescription: Help with study questions\nmax_steps: 2\n---\nCalculate carefully.",
			"skills/deadlines/SKILL.md":     "---\nname: deadlines\ndescription: Find deadlines\n---\nUse the semester calendar." + padding + "Use the final weekday.",
			"skills/deadlines/calendar.txt": "March" + padding,
			".mcp.json":                     fmt.Sprintf(`{"mcpServers":{"wiki":{"type":"http","url":%q}}}`, endpoint.URL),
		}, nil
	}
	var mw auth.Middleware
	mux := http.NewServeMux()
	for _, pattern := range []string{"GET /api/admin/agent-plugins", "POST /api/admin/agent-plugins", "GET /api/admin/agent-plugins/{id}", "DELETE /api/admin/agent-plugins/{id}", "PUT /api/admin/agent-plugins/{id}", "POST /api/admin/agent-plugins/{id}/sync", "POST /api/admin/agent-plugins/{id}/activate"} {
		mux.Handle(pattern, mw.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h.AdminPlugins)))
	}
	mux.HandleFunc("/api/admin/agent-plugins/{id}/{action}", h.AdminPlugins)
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
	call("POST", "/api/admin/agent-plugins", "user", create, 403)
	call("POST", "/api/admin/agent-plugins", "admin", strings.Replace(create, source, "https://other.example", 1), 403)
	var created struct{ ID string }
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/api/admin/agent-plugins", "admin", create, 201)), &created))
	id := created.ID
	path := "/api/admin/agent-plugins/" + id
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
	// A GET pattern also accepts HEAD, including requests carrying a valid write body.
	call("HEAD", "/api/admin/agent-plugins", "admin", create, 200)
	call("HEAD", path, "admin", fmt.Sprintf(`{"commit":%q}`, commit), 200)
	call("POST", path+"/unknown", "admin", fmt.Sprintf(`{"commit":%q}`, commit), 405)
	call("PUT", path+"/sync", "admin", "", 405)
	call("PATCH", "/user/atlas", "user", "", 405)
	require.Contains(t, call("GET", path, "admin", "", 200), fmt.Sprintf(`"live_commit":%q`, first))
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
		agentTextTurn("child answer" + padding),
		agentTextTurn("Calendar ready"),
		toolTurn(remote, "lookup1", "{}"),
		toolTurn(remote, "lookup2", "{}"),
		toolTurn("load_skill", "reload", `{"name":"deadlines","page":13}`),
		agentTextTurn("Friday"),
		toolTurn(child, "again", `{"request":"Again?"}`),
		agentTextTurn("Finished"),
		toolTurn(pluginToolID("mcp", "lookup", id, first, "wiki", endpoint.URL, "always_allow", "lookup", `{"type":"object"}`), "lookup3", "{}"),
		agentTextTurn("Available"),
	}
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "/deadlines help"))
	require.Contains(t, wire, "Calendar ready")
	f.chatID = resp.Header.Get("X-Chat-Id")
	contextPath := "/api/chats/" + f.chatID + "/context"
	before := pluginContext(t, f, contextPath, nil)
	require.Empty(t, before.Compactions)
	require.Equal(t, 2, before.Calls)
	require.InDelta(t, 12.5, before.Shares.Tools, 1)          // two capped 8 KiB responses in the default window
	require.GreaterOrEqual(t, before.Shares.Instructions, 15) // shared 8 KiB instructions and slash-loaded 12 KiB skill
	require.Zero(t, before.Shares.KB)
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Check the connector"))
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, `"reason":"tool_approval"`)
	require.Zero(t, calls.Load())
	require.Equal(t, f.chatID, resp.Header.Get("X-Chat-Id"))
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry := state["interrupts"].([]any)[0].(map[string]any)
	after := pluginContext(t, f, contextPath+"/compact", map[string]any{})
	require.Len(t, after.Compactions, 1)
	require.Zero(t, calls.Load())
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Contains(t, wire, "Friday")
	require.EqualValues(t, 2, calls.Load(), wire)
	reqs := root.requests()
	require.Len(t, reqs, 9)
	modelInput, err := json.Marshal(reqs)
	require.NoError(t, err)
	require.NotContains(t, string(modelInput), "demo-token")
	require.Contains(t, string(modelInput), "Lookup deadline [REDACTED]")
	require.Contains(t, string(modelInput), "Friday [REDACTED]")
	require.NotContains(t, wire, "demo-token")
	for _, result := range []struct {
		request      int
		call, prefix string
	}{
		{1, "read", "March"}, {3, "nested-skill", "Use the semester calendar."}, {4, "delegate", "child answer"},
		{6, "lookup1", "Friday"}, {7, "lookup2", "Friday"},
	} {
		requireCappedPluginResult(t, reqs[result.request], result.call, result.prefix)
	}
	finalContext := pluginContext(t, f, contextPath, nil)
	require.GreaterOrEqual(t, finalContext.Shares.Tools, 12) // both capped connector calls
	require.Contains(t, reqs[8].Messages[len(reqs[8].Messages)-1].Content, "Use the final weekday.")

	raw, _ := json.Marshal(reqs[0].Messages)
	require.Contains(t, string(raw), "Use the semester calendar.")
	_, err = f.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	require.NoError(t, err)
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/agent-events", f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, wire)
	require.NotContains(t, wire, "demo-token")
	var protocol protocolPage
	require.NoError(t, json.Unmarshal([]byte(wire), &protocol))
	require.Equal(t, 2, protocol.Steps[id+"/study"])
	require.Equal(t, 7, protocol.Steps["atlas"])
	var pluginEvents []string
	for _, event := range protocol.Events {
		if event.Type == contextCompactionType || strings.HasPrefix(event.Type, "agent.subagent_") || event.Type == "agent.skill_load" {
			pluginEvents = append(pluginEvents, event.Type+" "+event.Actor)
		}
	}
	actor := id + "/study"
	require.Equal(t, []string{
		"agent.skill_load atlas", "agent.skill_load atlas", "agent.subagent_start " + actor,
		"agent.skill_load " + actor, "agent.subagent_end " + actor, contextCompactionType + " atlas", "agent.skill_load atlas",
	}, pluginEvents)
	// This agent has spent both reserved steps. Atlas can still answer.
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Try again"))
	require.Contains(t, wire, "Finished")
	reqs = root.requests()
	raw, _ = json.Marshal(reqs[len(reqs)-1].Messages)
	require.Contains(t, string(raw), "step_limit_reached")
	require.Contains(t, string(raw), "Reload the deadlines skill for the calendar.")
	// Updating the policy without a token preserves the encrypted bearer.
	allowConnector := strings.Replace(strings.Replace(save, "admins", "all", 1), "always_ask", "always_allow", 1)
	allowConnector = strings.Replace(allowConnector, `,"bearer_token":"demo-token"`, "", 1)
	call("PUT", path, "admin", allowConnector, 204)
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Use the connector"))
	require.Contains(t, wire, "Available")
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.EqualValues(t, 3, calls.Load())
	// A slash command is an instruction even when the answer prompt includes a KB floor.
	input := agentUserMsg("", "/deadlines help")
	input["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, input)
	require.Contains(t, wire, "RUN_FINISHED")
	kbView := pluginContext(t, f, "/api/chats/"+resp.Header.Get("X-Chat-Id")+"/context", nil)
	require.GreaterOrEqual(t, kbView.Shares.Instructions, 15)
	require.LessOrEqual(t, kbView.Shares.KB, 1)
	badSchema.Store(true)
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Help without the connector"))
	require.Contains(t, wire, "RUN_FINISHED")
	_, protocolWire := surfaceRequest(t, f.server, "/api/chats/"+resp.Header.Get("X-Chat-Id")+"/agent-events", f.userID, nil)
	require.Contains(t, protocolWire, "agent.connector_warning")
	require.Contains(t, protocolWire, "invalid_input_schema")
	policy("[]")
	require.JSONEq(t, "[]", call("GET", "/user/atlas", "admin", "", 200))
	activate(first, 403)
	call("DELETE", path, "admin", "", 204)
}

func pluginContext(t *testing.T, f *asyncAgentFixture, path string, input map[string]any) contextView {
	t.Helper()
	resp, body := surfaceRequest(t, f.server, path, f.userID, input)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var view contextView
	require.NoError(t, json.Unmarshal([]byte(body), &view))
	return view
}

func requireCappedPluginResult(t *testing.T, req ai.ChatRequest, call, prefix string) {
	t.Helper()
	for _, msg := range req.Messages {
		if msg.Role == "tool" && msg.ToolCallID == call {
			require.Contains(t, msg.Content, prefix)
			require.Contains(t, msg.Content, "Truncated: complete tool response")
			require.LessOrEqual(t, len(msg.Content), 8<<10)
			return
		}
	}
	t.Fatalf("tool result %q missing from model request", call)
}
