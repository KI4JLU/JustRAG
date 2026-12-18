//go:build integration

package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/gitrepo"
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
	h.d.pluginFetch = func(context.Context, string, string, *gitrepo.PluginCredential) (string, map[string]string, error) {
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
	mux.HandleFunc("/skills/{agentId}", h.UserSkills)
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
	// The picker lists what a /command loads, under the same name.
	var skills []userSkill
	require.NoError(t, json.Unmarshal([]byte(call("GET", "/skills/atlas", "user", "", 200)), &skills))
	require.Contains(t, skills, userSkill{Command: "deadlines", Name: "deadlines", Description: "Find deadlines", PluginID: id, PluginName: "Studies"})
	call("GET", "/skills/unknown-agent", "user", "", 404)
	h.d.pluginHTTP = endpoint.Client()
	testPluginDispatchRevocation(t, h, f.userID, id, first, commit, allow)
	toolTurn := func(name, callID, args string) []ai.StreamChunk {
		return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, Name: name, ID: callID, Arguments: args}}}, {FinishReason: "tool_calls", Done: true}}
	}
	child := pluginToolID("delegate", "study", id, "study")
	connectorID := func(policy string) string {
		t.Helper()
		var definition string
		require.NoError(t, f.pool.QueryRow(ctx, `SELECT definition_id::text FROM harness_plugin_connectors WHERE plugin_id=$1`, id).Scan(&definition))
		return pluginToolID("mcp", "lookup", id, first, "wiki", endpoint.URL, policy, definition, "lookup", "Lookup deadline [REDACTED]", `{"type":"object"}`)
	}
	remote := connectorID("always_ask")
	root.turns = [][]ai.StreamChunk{
		toolTurn("load_skill", "read", `{"name":"deadlines","resource":"calendar.txt"}`),
		toolTurn(readToolName, "file", `{"file_path":"/skills/deadlines/SKILL.md","limit":2}`),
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
	}
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "/deadlines help"))
	require.Contains(t, wire, "Calendar ready")
	f.chatID = resp.Header.Get("X-Chat-Id")
	contextPath := "/api/chats/" + f.chatID + "/context"
	before := pluginContext(t, f, contextPath, nil)
	require.Empty(t, before.Compactions)
	require.Equal(t, 3, before.Calls)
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
	require.Len(t, reqs, 10)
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
		{1, "read", "March"}, {4, "nested-skill", "Use the semester calendar."}, {5, "delegate", "child answer"},
		{7, "lookup1", "Friday"}, {8, "lookup2", "Friday"},
	} {
		requireCappedPluginResult(t, reqs[result.request], result.call, result.prefix)
	}
	// Read sees the skill's SKILL.md at its base directory, numbered like cat -n,
	// and the skill list names that directory.
	file := slices.IndexFunc(reqs[2].Messages, func(m ai.ChatMessage) bool { return m.Role == "tool" && m.ToolCallID == "file" })
	require.GreaterOrEqual(t, file, 0)
	require.Contains(t, reqs[2].Messages[file].Content, `     1\t---\n     2\tname: deadlines\n[Lines 1–2 of `)
	require.Contains(t, string(modelInput), "base directory /skills/deadlines")
	var reads int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind='agent.skill_load' AND details->>'resource'='SKILL.md'`, f.chatID).Scan(&reads))
	require.Equal(t, 1, reads)
	finalContext := pluginContext(t, f, contextPath, nil)
	require.GreaterOrEqual(t, finalContext.Shares.Tools, 12) // both capped connector calls
	require.Contains(t, reqs[9].Messages[len(reqs[9].Messages)-1].Content, "Use the final weekday.")

	raw, _ := json.Marshal(reqs[0].Messages)
	require.Contains(t, string(raw), "Use the semester calendar.")
	// The answers keep the skills they loaded as steps; resource reads are not steps.
	var skillSteps, unnamed int
	require.NoError(t, f.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE COALESCE(step->>'query','') = '')
		FROM messages m, jsonb_array_elements(m.trajectory) step
		WHERE m.chat_id=$1 AND m.role='ai' AND step->>'stage'=$2`, f.chatID, AgentSkillLoadStage).Scan(&skillSteps, &unnamed))
	// "Calendar ready" and "Friday" each loaded "deadlines" once, the first one's sub-agent too (nested); the paused answer loaded none.
	require.Equal(t, 3, skillSteps)
	require.Zero(t, unnamed)
	// The Read call is a tool step named by its path, with its result.
	var readSteps int
	require.NoError(t, f.pool.QueryRow(ctx, `
		SELECT count(*) FROM messages m, jsonb_array_elements(m.trajectory) step
		WHERE m.chat_id=$1 AND m.role='ai' AND step->>'reason'='Read' AND step->>'tool_call_id'='file'
		  AND (step->>'decision'='agent_tool_call_result' OR (step->>'decision'='agent_tool_call' AND step->>'query'='/skills/deadlines/SKILL.md'))`, f.chatID).Scan(&readSteps))
	require.Equal(t, 2, readSteps)
	var timed int
	require.NoError(t, f.pool.QueryRow(ctx, `
		SELECT count(*) FROM messages m, jsonb_array_elements(m.trajectory) step
		WHERE m.chat_id=$1 AND step->>'stage'=$2 AND (step->>'duration_ms')::bigint > 0`, f.chatID, AgentWorkedStage).Scan(&timed))
	require.Equal(t, 3, timed) // every settled answer, the paused one included
	_, err = f.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, f.userID)
	require.NoError(t, err)
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/agent-events", f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, wire)
	require.NotContains(t, wire, "demo-token")
	var protocol protocolPage
	require.NoError(t, json.Unmarshal([]byte(wire), &protocol))
	require.Equal(t, 2, protocol.Steps[id+"/study"])
	require.Equal(t, 8, protocol.Steps["atlas"])
	var pluginEvents []string
	for _, event := range protocol.Events {
		if event.Type == contextCompactionType || strings.HasPrefix(event.Type, "agent.subagent_") || event.Type == "agent.skill_load" {
			pluginEvents = append(pluginEvents, event.Type+" "+event.Actor)
		}
	}
	actor := id + "/study"
	require.Equal(t, []string{
		"agent.skill_load atlas", "agent.skill_load atlas", "agent.skill_load atlas", "agent.subagent_start " + actor,
		"agent.skill_load " + actor, "agent.subagent_step " + actor, "agent.subagent_end " + actor, contextCompactionType + " atlas", "agent.skill_load atlas",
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
	setTurns := func(turns ...[]ai.StreamChunk) {
		root.mu.Lock()
		defer root.mu.Unlock()
		root.turns = turns
	}
	setTurns(toolTurn(connectorID("always_allow"), "lookup3", "{}"), agentTextTurn("Available"))
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Use the connector"))
	require.Contains(t, wire, "Available")
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.EqualValues(t, 3, calls.Load())
	// Agent starts the plugin's sub-agent by its name, with its own instructions and nested steps.
	setTurns(toolTurn(agentToolName, "bad-type", `{"description":"Frist","prompt":"When?","subagent_type":"nobody"}`),
		toolTurn(agentToolName, "by-name", `{"description":"Frist","prompt":"When?","subagent_type":"study"}`),
		toolTurn("load_skill", "by-name-skill", `{"name":"deadlines"}`), agentTextTurn("In March"), agentTextTurn("March it is"))
	asked := len(root.requests())
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Ask the study agent"))
	require.Contains(t, wire, "March it is")
	reqs = root.requests()[asked:]
	require.Len(t, reqs, 5)
	raw, _ = json.Marshal(reqs[1].Messages)
	require.Contains(t, string(raw), "Available: general-purpose, study.")
	require.Contains(t, reqs[2].Messages[0].Content, "Calculate carefully.")
	raw, _ = json.Marshal(reqs[4].Messages)
	require.Contains(t, string(raw), "In March")
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages m, jsonb_array_elements(m.trajectory) step
		WHERE m.chat_id=$1 AND step->>'parent_call_id'='by-name' AND step->>'stage'=$2`, resp.Header.Get("X-Chat-Id"), AgentSkillLoadStage))
	// A slash command is an instruction even when the answer prompt includes a KB floor.
	input := agentUserMsg("", "/deadlines help")
	input["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, input)
	require.Contains(t, wire, "RUN_FINISHED")
	kbView := pluginContext(t, f, "/api/chats/"+resp.Header.Get("X-Chat-Id")+"/context", nil)
	require.GreaterOrEqual(t, kbView.Shares.Instructions, 15)
	require.LessOrEqual(t, kbView.Shares.KB, 1)
	// A /command naming no available skill is not ignored silently; a path is no command.
	for _, c := range []struct {
		text string
		told bool
	}{{"/nosuch help", true}, {"/etc/hosts help", false}} {
		asked = len(root.requests())
		_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", c.text))
		require.Contains(t, wire, "RUN_FINISHED")
		raw, _ = json.Marshal(root.requests()[asked].Messages)
		require.Equal(t, c.told, strings.Contains(string(raw), "no skill of that name is available"), c.text)
	}
	// The original chat granted the old always_ask definition. Changing back
	// to always_ask requires fresh consent, even at the same endpoint and SHA.
	askConnector := strings.Replace(allowConnector, "always_allow", "always_ask", 1)
	call("PUT", path, "admin", askConnector, 204)
	updated := connectorID("always_ask")
	require.NotEqual(t, remote, updated)
	call("PUT", path, "admin", askConnector, 204)
	require.Equal(t, updated, connectorID("always_ask")) // no-op saves preserve consent
	setTurns(toolTurn(updated, "fresh-approval", "{}"), agentTextTurn("Connector changed"))
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Check the updated connector"))
	require.Contains(t, wire, `"reason":"tool_approval"`)
	state = f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry = state["interrupts"].([]any)[0].(map[string]any)
	call("PUT", path, "admin", strings.Replace(save, "admins", "all", 1), 204)
	require.NotEqual(t, updated, connectorID("always_ask"))
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "once"})
	require.Contains(t, wire, "Connector changed")
	require.EqualValues(t, 3, calls.Load())
	latest := root.requests()
	lastMessages := latest[len(latest)-1].Messages
	require.Contains(t, lastMessages[len(lastMessages)-1].Content, "availability or definition changed")
	current := connectorID("always_ask")
	setTurns(toolTurn(current, "refused-connector", "{}"), agentTextTurn("Declined"))
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Decline the connector"))
	require.Contains(t, wire, `"reason":"tool_approval"`)
	state = f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry = state["interrupts"].([]any)[0].(map[string]any)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "Declined")
	require.EqualValues(t, 3, calls.Load())
	decisions := readQuestionApprovals(t, f)
	require.Len(t, decisions, 5)
	require.Len(t, decisions[1], 2)
	requireApprovalOutcome(t, decisions[1][0], remote, "lookup1", "chat", true, false)
	requireApprovalOutcome(t, decisions[1][1], remote, "lookup2", "chat", true, true)
	require.Len(t, decisions[3], 1)
	requireApprovalOutcome(t, decisions[3][0], updated, "fresh-approval", "once", true, false)
	require.Len(t, decisions[4], 1)
	requireApprovalOutcome(t, decisions[4][0], current, "refused-connector", "once", false, false)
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

// Build the same tools as a turn, then commit changes before invoking the
// captured ADK tools. Even a connector that originally needed no consent
// must return a model-visible refusal before the network call.
func testPluginDispatchRevocation(t *testing.T, h *AgentChatHandler, user, id, first, second, allow string) {
	t.Helper()
	ctx := t.Context()
	set := func(q string, args ...any) {
		t.Helper()
		_, err := h.d.Store.pool.Exec(ctx, q, args...)
		require.NoError(t, err)
	}
	set(`UPDATE harness_plugin_connectors SET policy='always_allow' WHERE plugin_id=$1`, id)
	defer set(`UPDATE harness_plugin_connectors SET policy='always_ask' WHERE plugin_id=$1`, id)
	live, err := h.d.Store.livePlugins(ctx, user)
	require.NoError(t, err)
	turn := &pluginTurn{store: h.d.Store, user: user, plugins: live}
	def := AgentDefinitions()[0]
	props := agentChatProps{plugins: turn, agent: &def, steps: &agentSteps{}}
	catalog, err := h.addPluginTools(ctx, &props, adkbridge.NewModel(&agentFakeClient{}, "model"), nil)
	require.NoError(t, err)
	// The workspace tools do not depend on a plugin.
	catalog = slices.DeleteFunc(catalog, func(tl tool.Tool) bool { return workspaceTool(tl.Name()) })
	// Read, Glob, Grep, load_skill, the connector and the sub-agent.
	require.Len(t, catalog, 6)
	args := map[string]map[string]any{
		readToolName: {"file_path": "/skills/deadlines/SKILL.md"},
		globToolName: {"pattern": "*", "path": "/skills/deadlines"},
		grepToolName: {"pattern": "x", "path": "/skills/" + id + "/deadlines"},
	}
	// No pending confirmation: every tool first checks for a denial.
	scoped := fakeApprovalContext{StrictContextMock: agent.NewStrictContextMock(adkbridge.WithScope(ctx, adkbridge.Scope{UserID: user, AgentID: "atlas"}))}
	const sources = `UPDATE site_configs SET value=$1 WHERE key='agent_plugin_allowed_sources'`
	for _, tc := range []struct {
		name, query   string
		before, after []any
		connectorOnly bool
	}{
		{"disabled", `UPDATE harness_plugins SET enabled=$2 WHERE id=$1`, []any{id, true}, []any{id, false}, false},
		{"audience", `UPDATE harness_plugins SET available_to=$2 WHERE id=$1`, []any{id, "all"}, []any{id, "admins"}, false},
		{"user preference", `UPDATE harness_plugin_preferences SET enabled=$2 WHERE plugin_id=$1 AND user_id=$3`, []any{id, true, user}, []any{id, false, user}, false},
		{"source", sources, []any{allow}, []any{"[]"}, false},
		{"revision", `UPDATE harness_plugins SET live_commit=$2 WHERE id=$1`, []any{id, first}, []any{id, second}, false},
		{"no active revision", `UPDATE harness_plugins SET live_commit=$2 WHERE id=$1`, []any{id, first}, []any{id, nil}, false},
		{"connector disabled", `UPDATE harness_plugin_connectors SET enabled=$2 WHERE plugin_id=$1`, []any{id, true}, []any{id, false}, true},
		{"current policy", `UPDATE harness_plugin_connectors SET policy=$2 WHERE plugin_id=$1`, []any{id, "always_allow"}, []any{id, "always_ask"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(tc.query, tc.after...)
			defer set(tc.query, tc.before...)
			for _, tool := range catalog {
				if tc.connectorOnly && !strings.HasPrefix(tool.Name(), "mcp_") {
					continue
				}
				in, ok := args[tool.Name()]
				if !ok {
					in = map[string]any{"name": "deadlines"}
				}
				out, err := tool.(nestedTool).Run(&scoped, in)
				require.NoError(t, err)
				require.Equal(t, errPluginRevoked.Msg, out["error"], tool.Name())
			}
		})
	}
}

func requireApprovalOutcome(t *testing.T, d ToolApprovalDecision, tool, call, scope string, approved, automatic bool) {
	t.Helper()
	require.NotEmpty(t, d.RunID)
	require.Equal(t, automatic, d.InterruptID == "")
	require.Equal(t, ToolApprovalDecision{RunID: d.RunID, InterruptID: d.InterruptID, Tool: tool,
		ToolCallID: call, Scope: scope, Approved: approved, Automatic: automatic}, d)
}
