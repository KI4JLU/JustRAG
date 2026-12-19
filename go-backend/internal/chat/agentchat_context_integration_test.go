//go:build integration

package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
)

func TestAgentContextRecall(t *testing.T) {
	const facts = "[7] handbook.pdf; use only 2024 dates"
	const summary = "Earlier constraints: " + facts
	agentID := uuid.NewString()
	route := "/api/agents/" + agentID + "/agui/chat"
	var calls int
	client := &agentFakeClient{}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, _ := LookupAgent("atlas")
			def.ID = agentID
			return def, id == agentID
		}
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["agent_compaction_model"] = "private-summary-model"
		cfg["chat_attachments_fallback_context_window"] = "4096"
		cfg["agent_compaction_threshold_percent"] = "5"
		d.summaryFor = func(_ context.Context, input, model string) (*ai.CompletionResult, error) {
			if !strings.Contains(input, facts) {
				return nil, fmt.Errorf("early facts missing from rolling summary")
			}
			calls++
			return &ai.CompletionResult{Content: summary, PromptTokens: 31, CompletionTokens: 11, FinishReason: "stop"}, nil
		}
	})
	_, err := f.pool.Exec(t.Context(), `INSERT INTO harness_agent_settings (agent_id, display_name, description, max_steps, availability)
		VALUES ($1, 'Atlas', '', 5, 'all')`, agentID)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := f.pool.Exec(context.Background(), "DELETE FROM harness_agent_settings WHERE agent_id=$1", agentID)
		require.NoError(t, err)
	})
	id := ""
	var stream string
	for i := range 5 {
		msg := "A further question"
		if i == 0 {
			msg = facts + " " + strings.Repeat("Earlier background. ", 100)
		}
		resp, wire := surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, msg))
		require.Equal(t, 200, resp.StatusCode, wire)
		if id == "" {
			id = resp.Header.Get("X-Chat-Id")
		}
		require.Contains(t, wire, "RUN_FINISHED")
		if i == 4 {
			require.Contains(t, wire, "justrag.step_limit_reached.v1")
		} else {
			require.NotContains(t, wire, "justrag.step_limit_reached.v1")
		}
		stream += wire
	}
	require.Positive(t, calls, stream)
	require.Contains(t, stream, agui.ContextStartedEvent)
	require.Contains(t, stream, agui.ContextFinishedEvent)
	reqs := client.requests()
	wire, err := json.Marshal(reqs[len(reqs)-1].Messages)
	require.NoError(t, err)
	require.Contains(t, string(wire), summary)
	require.NotContains(t, string(wire), "Earlier background.")
	path := "/api/chats/" + id + "/context"
	resp, body := surfaceRequest(t, f.server, path, f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, body)
	require.NotContains(t, body, "private-summary-model")
	// The provider's usage stays internal; the card carries only size estimates.
	require.NotContains(t, body, "TokenCount")
	require.NotContains(t, body, "usageMetadata")
	var v contextView
	require.NoError(t, json.Unmarshal([]byte(body), &v))
	require.NotEmpty(t, v.Compactions)
	require.Equal(t, summary, v.Compactions[0].Summary)
	require.Positive(t, v.Compactions[0].Counts.Messages)
	require.Positive(t, v.Compactions[0].Counts.TokensBefore)
	require.Equal(t, (utf8.RuneCountInString(summary)+3)/4, v.Compactions[0].Counts.TokensAfter)
	require.Equal(t, 100, v.Shares.Instructions+v.Shares.KB+v.Shares.Tools+v.Shares.History+v.Shares.Free)
	require.Positive(t, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND body::text LIKE '%Earlier background.%'`, id))
	require.Positive(t, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND body->'customMetadata'->>'eventType'='session.context_compaction' AND body->>'modelVersion'='private-summary-model' AND body->'usageMetadata'->>'totalTokenCount'='42'`, id))
	other := agentChatUser(t, f.pool)
	for _, suffix := range []string{"", "/compact"} {
		var input map[string]any
		if suffix != "" {
			input = map[string]any{}
		}
		resp, _ = surfaceRequest(t, f.server, path+suffix, other, input)
		require.Equal(t, 404, resp.StatusCode)
	}
	before := len(client.requests())
	resp, body = surfaceRequest(t, f.server, path+"/compact", f.userID, map[string]any{})
	require.Equal(t, 200, resp.StatusCode, body)
	require.Equal(t, before, len(client.requests()), "manual compaction generated an answer")
	require.Equal(t, 5, f.count(t, "SELECT harness_steps FROM chats WHERE id=$1", id))
	resp, body = surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, "continue"))
	require.Equal(t, 409, resp.StatusCode, body)
	require.Contains(t, body, "step_limit_reached")
	_, err = f.pool.Exec(t.Context(), `UPDATE harness_agent_settings SET availability='off' WHERE agent_id=$1`, agentID)
	require.NoError(t, err)
	resp, body = surfaceRequest(t, f.server, path, f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, body, summary)
	resp, body = surfaceRequest(t, f.server, path+"/compact", f.userID, map[string]any{})
	require.Equal(t, 404, resp.StatusCode)
	require.Contains(t, body, "thread_not_found")
}

func TestAgentContextSummaryFailure(t *testing.T) {
	const route = "/api/agents/atlas/agui/chat"
	client := &agentFakeClient{}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return nil, errors.New("api error 403: model not available")
		}
	})
	id := ""
	for range 3 {
		resp, wire := surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, "An earlier exchange"))
		require.Contains(t, wire, "RUN_FINISHED")
		if id == "" {
			id = resp.Header.Get("X-Chat-Id")
		}
	}
	resp, body := surfaceRequest(t, f.server, "/api/chats/"+id+"/context/compact", f.userID, map[string]any{})
	require.Equal(t, 502, resp.StatusCode, body)
	require.Contains(t, body, "context_summary_failed")
	require.NotContains(t, body, "403")
}

func TestAgentContextPendingApproval(t *testing.T) {
	const route = "/api/agents/atlas/agui/chat"
	client := &agentFakeClient{}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["web_search_enabled"], cfg["google_search_api_key"], cfg["google_search_cx"] = "true", "test", "test"
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(mcp.Tool{Name: "web_search", Description: "search", InputSchema: json.RawMessage(`{"type":"object"}`), Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) { return mcp.ToolResult{}, nil })})
		d.prepare = func(context.Context, ChatContextParams) (*ChatContext, error) { return &ChatContext{}, nil }
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: "Prior conversation."}, nil
		}
	})
	id := ""
	for range 3 {
		resp, wire := surfaceRequest(t, f.server, route, f.userID, agentUserMsg(id, "An earlier exchange"))
		require.Contains(t, wire, "RUN_FINISHED")
		if id == "" {
			id = resp.Header.Get("X-Chat-Id")
		}
	}
	f.chatID = id
	// The agent asks the user: the open question the compaction must not cover.
	client.mu.Lock()
	client.turns = [][]ai.StreamChunk{{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "ask-1", Name: agui.UserQuestionTool, Arguments: askPeriod}}},
		{FinishReason: "tool_calls", Done: true},
	}}
	client.mu.Unlock()
	in := agentUserMsg(id, "Which period?")
	in["forwardedProps"] = map[string]any{"kbId": f.kbID}
	_, wire := surfaceRequest(t, f.server, route, f.userID, in)
	require.Contains(t, wire, `"type":"interrupt"`)
	turns := f.snapshots(t, f.server)
	paused := turns[0]
	require.True(t, paused.ApprovalPending)
	state := paused.StateSnapshot.Snapshot.(map[string]any)
	i := state["interrupts"].([]any)[0].(map[string]any)
	resp, wire := surfaceRequest(t, f.server, "/api/chats/"+id+"/context/compact", f.userID, map[string]any{})
	require.Equal(t, 200, resp.StatusCode, wire)
	raw, err := adkbridge.NewPGSessionService(f.pool).Get(t.Context(), &session.GetRequest{AppName: agentChatApp, UserID: f.userID, SessionID: id})
	require.NoError(t, err)
	var pending *session.Event
	for e := range raw.Session.Events().All() {
		for call := range e.FunctionCalls() {
			if call.ID == i["id"] {
				pending = e
			}
		}
		if r := e.Actions.Compaction; r != nil && pending != nil {
			require.False(t, covers(r, pending), "summary covered the live approval")
		}
	}
	require.NotNil(t, pending)
	resp, wire = surfaceRequest(t, f.server, route, f.userID, map[string]any{"threadId": id, "resume": []any{map[string]any{"interruptId": i["id"], "status": "cancelled"}}})
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, `"type":"success"`)
}

func TestAgentCompactsDuringToolLoop(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{
		agentToolTurn("a", "first"), agentToolTurn("b", "second"), agentToolTurn("c", "third"), agentToolTurn("d", "fourth"), agentTextTurn("Done with the original request."),
	}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		prepare := d.prepare
		d.prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
			cc, err := prepare(ctx, p)
			if err == nil && (p.SearchQuery == "first" || p.SearchQuery == "second" || p.SearchQuery == "third") {
				cc.FinalChunks = slices.Clone(cc.FinalChunks)
				if p.SearchQuery == "first" {
					cc.FinalChunks[0].ID, cc.FinalChunks[0].FileID, cc.FinalChunks[0].FileName = "second-chunk", "f2", "schedule.pdf"
				}
				cc.FinalChunks[0].Content = strings.Repeat("tool output ", 4000)
				cc.Sources, cc.Context = buildChatSourcesAndContext(cc.FinalChunks)
			}
			return cc, err
		}
		cfg["agent_compaction_threshold_percent"] = "80"
		cfg["chat_attachments_fallback_context_window"] = "12000"
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: "Prior tool evidence."}, nil
		}
	})
	input := agentUserMsg("", "Please investigate and compare the results")
	input["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, body := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, input)
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, body, agui.ContextFinishedEvent)
	require.Contains(t, body, "Done with the original request.")
	require.Contains(t, body, "RUN_FINISHED")
	requests := client.requests()
	require.Len(t, requests, 5)
	second, _ := json.Marshal(requests[1].Messages)
	require.Contains(t, string(second), "Truncated: complete tool response was")
	last, _ := json.Marshal(requests[4].Messages)
	require.Contains(t, string(last), "Prior tool evidence.")
	require.Contains(t, string(last), "Please investigate and compare")
	path := "/api/chats/" + resp.Header.Get("X-Chat-Id") + "/context"
	resp, body = surfaceRequest(t, f.server, path, f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, body)
	var view contextView
	require.NoError(t, json.Unmarshal([]byte(body), &view))
	require.NotEmpty(t, view.Compactions)
	card := view.Compactions[len(view.Compactions)-1]
	// No first search (the agent searches when it needs to, Atlas#357): the
	// summary covers the first call, whose source is [1].
	require.Equal(t, 1, card.Counts.Files)
	require.Equal(t, 1, card.Counts.Sources)
	require.Contains(t, card.Summary, "[1] schedule.pdf")
	require.Contains(t, string(last), "[1] schedule.pdf")
	_, err := f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2", f.kbID, f.userID)
	require.NoError(t, err)
	// The chat stays open without the topic (Atlas#357); what it found there is not shown.
	resp, body = surfaceRequest(t, f.server, path, f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, body)
	require.NotContains(t, body, "mensa.pdf")
	require.NotContains(t, body, "schedule.pdf")

}

func TestManualContextBusyAndDisabled(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	client := &agentFakeClient{}
	provider := &asyncAgentProvider{stream: func(ctx context.Context, r ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return client.StreamChatCompletion(ctx, r)
	}}
	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) { d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true" })
	// Start the streamed request without draining it: the response headers
	// identify the admitted thread before its model call finishes.
	payload, _ := json.Marshal(agentUserMsg("", "Please wait"))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/agents/atlas/agui/chat", bytes.NewReader(payload))
	require.NoError(t, err)
	resp, err := f.server.Client().Do(req)
	require.NoError(t, err)
	path := "/api/chats/" + resp.Header.Get("X-Chat-Id") + "/context/compact"
	<-entered
	busy, body := surfaceRequest(t, f.server, path, f.userID, map[string]any{})
	close(release)
	require.Equal(t, 409, busy.StatusCode, body)
	require.Contains(t, body, "context_busy")
	require.Contains(t, readAsyncHTTP(t, resp), "RUN_FINISHED")
	empty, body := surfaceRequest(t, f.server, path, f.userID, map[string]any{})
	require.Equal(t, 409, empty.StatusCode, body)
	require.Contains(t, body, "context_nothing_to_compact")
	f.settings.mapReader["agent_compaction_enabled"] = "false"
	disabled, body := surfaceRequest(t, f.server, path, f.userID, map[string]any{})
	require.Equal(t, 409, disabled.StatusCode, body)
	require.Contains(t, body, "context_compaction_disabled")
}

func TestContextSnapshotLoadsOnlyUncoveredResults(t *testing.T) {
	f := newAsyncChatFixture(t)
	sc := adkbridge.Scope{UserID: f.userID, ChatID: f.chatID}
	svc := adkbridge.NewPGSessionService(f.pool)
	ctx := t.Context()
	_, err := svc.Create(ctx, &session.CreateRequest{AppName: agentChatApp, UserID: sc.UserID, SessionID: sc.ChatID})
	require.NoError(t, err)
	defer func() {
		require.NoError(t, svc.Delete(ctx, &session.DeleteRequest{AppName: agentChatApp, UserID: sc.UserID, SessionID: sc.ChatID}))
	}()
	base := time.Now().UTC().Truncate(time.Second)
	// Row 3 is an unresolved call. A covered result from a different
	// invocation shares its timestamp. Only the open call may be loaded.
	_, err = f.pool.Exec(ctx, `INSERT INTO adk_events(app_name,user_id,session_id,id,ts,body)
  SELECT $1,$2,$3,i::text,ts,jsonb_build_object('id',i::text,'timestamp',ts,'invocationId',CASE WHEN i=303 THEN 'other' ELSE 'turn' END,'author','answer',
   'content',jsonb_build_object('parts',jsonb_build_array(
    CASE WHEN i=3 THEN '{"functionCall":{"id":"pending","name":"code_exec"}}'::jsonb
    ELSE jsonb_build_object('functionResponse',jsonb_build_object('id',i::text,'name','kb_search','response',jsonb_build_object('result',repeat('x',4096)))) END)))
  FROM generate_series(1,303) i CROSS JOIN LATERAL (SELECT $4::timestamptz + (CASE WHEN i=303 THEN 3 ELSE i END) * interval '1 second' AS ts) t`, agentChatApp, sc.UserID, sc.ChatID, base)
	require.NoError(t, err)
	req := &session.GetRequest{AppName: agentChatApp, UserID: sc.UserID, SessionID: sc.ChatID}
	all, err := svc.Get(ctx, req)
	require.NoError(t, err)
	c := agentCompactor{Service: svc}
	for i := 1; i <= 3; i++ {
		through := base.Add(time.Duration(i*100) * time.Second)
		ev := &session.Event{Timestamp: through.Add(time.Millisecond), Actions: session.EventActions{Compaction: &session.EventCompaction{
			StartTimestamp: base, EndTimestamp: through, CompactedContent: genai.NewContentFromText(fmt.Sprintf("Summary %d", i), genai.RoleModel),
			ExcludedEvents: []session.EventRef{{InvocationID: "turn", Timestamp: base.Add(3 * time.Second)}},
		}}}
		require.NoError(t, c.AppendEvent(ctx, all.Session, ev))
		require.NotEmpty(t, ev.ID)
	}
	for _, format := range []string{"indexed", "legacy"} {
		t.Run(format, func(t *testing.T) {
			if format == "legacy" {
				_, err = f.pool.Exec(ctx, `UPDATE adk_sessions SET state='{}' WHERE app_name=$1 AND user_id=$2 AND id=$3`, agentChatApp, sc.UserID, sc.ChatID)
				require.NoError(t, err)
			}
			snap, err := f.messages.contextSnapshot(ctx, sc)
			require.NoError(t, err)
			var ids []string
			for _, e := range snap.events {
				ids = append(ids, e.ID)
			}
			require.ElementsMatch(t, []string{"3", "301", "302"}, ids)
			require.Len(t, snap.latest, 1)
			view := buildContextView(snap, contextSettings{window: 4096}, "", true)
			require.Len(t, view.Compactions, 3)
			require.Equal(t, "Summary 1", view.Compactions[0].Summary)
			require.Equal(t, "Summary 3", view.Compactions[2].Summary)
			require.Equal(t, 2, view.Calls)
			// Calls count, responses do not: row 3 is the thread's one call.
			require.Equal(t, []contextTool{{Name: "code_exec", Count: 1}}, view.ToolUse)
		})
	}
}

type contextWindowProvider struct {
	chatTestConfigStore
	window int
}

func (p *contextWindowProvider) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "other", ContextWindow: 5000}, {Name: "model", IsDefault: true, ContextWindow: p.window}}, nil
}

// The ring and the trigger share one window, and the ring falls back to its
// estimate once a compaction has outdated the reported count.
func TestContextRingUsesModelWindow(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		stored, window, reported, used int
	}{
		{"model window", 229_376, 229_376, 84_014, 37},
		{"no stored window", 0, 32_768, 16_384, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turn := func(tokens int) []ai.StreamChunk {
				return []ai.StreamChunk{{Content: "An answer"}, {FinishReason: "stop", Usage: &ai.ChatUsage{PromptTokens: tokens, CompletionTokens: 5, TotalTokens: tokens + 5}, Done: true}}
			}
			// Four turns reach past ADK's retained tail, so a trigger on a
			// smaller window would compact. The last count is the one shown.
			older := tc.window * 3 / 4
			client := &agentFakeClient{turns: [][]ai.StreamChunk{turn(older), turn(older), turn(older), turn(tc.reported)}}
			var h AgentChatHandler
			f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
				d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
				d.AI = ai.NewConfigResolver(&contextWindowProvider{window: tc.stored})
				d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
					return &ai.CompletionResult{Content: "Prior conversation.", PromptTokens: 200_000, CompletionTokens: 5}, nil
				}
				h.d = *d
			})
			id := ""
			for range 4 {
				resp, wire := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg(id, "A question"))
				require.Contains(t, wire, "RUN_FINISHED")
				require.NotContains(t, wire, agui.ContextStartedEvent)
				if id == "" {
					id = resp.Header.Get("X-Chat-Id")
				}
			}
			compaction, err := h.contextSettings(t.Context(), "model")
			require.NoError(t, err)
			require.Equal(t, tc.window, compaction.window)
			require.Equal(t, compaction, h.contextViewSettings(t.Context()))
			var view contextView
			path := "/api/chats/" + id + "/context"
			resp, body := surfaceRequest(t, f.server, path, f.userID, nil)
			require.Equal(t, 200, resp.StatusCode, body)
			require.NoError(t, json.Unmarshal([]byte(body), &view))
			require.Equal(t, tc.used, view.Used)
			resp, body = surfaceRequest(t, f.server, path+"/compact", f.userID, map[string]any{})
			require.Equal(t, 200, resp.StatusCode, body)
			require.NoError(t, json.Unmarshal([]byte(body), &view))
			require.Len(t, view.Compactions, 1)
			require.Less(t, view.Used, 20)
		})
	}
}

// A manual compaction outdates the reported count for ADK's trigger too: the
// next turn must not summarize again because the replaced prompt was too large.
func TestManualCompactionSettlesTrigger(t *testing.T) {
	const window = 100_000
	turn := func(tokens int) []ai.StreamChunk {
		return []ai.StreamChunk{{Content: "An answer"}, {FinishReason: "stop", Usage: &ai.ChatUsage{PromptTokens: tokens}, Done: true}}
	}
	client := &agentFakeClient{turns: [][]ai.StreamChunk{turn(1000), turn(1000), turn(90_000), turn(1000)}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.AI = ai.NewConfigResolver(&contextWindowProvider{window: window})
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: "Prior conversation."}, nil
		}
	})
	id := ""
	send := func() string {
		in := agentUserMsg(id, "A question")
		// The retrieval events push the next turn past ADK's retained tail.
		in["forwardedProps"] = map[string]any{"kbId": f.kbID}
		resp, wire := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, in)
		require.Contains(t, wire, "RUN_FINISHED")
		if id == "" {
			id = resp.Header.Get("X-Chat-Id")
		}
		return wire
	}
	for range 3 {
		require.NotContains(t, send(), agui.ContextStartedEvent)
	}
	resp, body := surfaceRequest(t, f.server, "/api/chats/"+id+"/context/compact", f.userID, map[string]any{})
	require.Equal(t, 200, resp.StatusCode, body)
	require.NotContains(t, send(), agui.ContextStartedEvent)
	// The stored counts stay for the admin protocol.
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND body->'usageMetadata'->>'promptTokenCount'='90000'`, id))
}

type offlineContextProvider struct {
	chatTestConfigStore
	err     error
	lookups atomic.Int32
}

func (p *offlineContextProvider) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	p.lookups.Add(1)
	return nil, p.err
}

func TestStoredContextWithoutActiveProvider(t *testing.T) {
	t.Run("none active", func(t *testing.T) { testStoredContextOffline(t, nil) })
	t.Run("config unreadable", func(t *testing.T) { testStoredContextOffline(t, errors.New("provider rows unreadable")) })
}

func testStoredContextOffline(t *testing.T, resolveErr error) {
	provider := &offlineContextProvider{err: resolveErr}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["chat_attachments_fallback_context_window"] = "4096"
		d.AI = ai.NewConfigResolver(provider)
	})
	ctx := t.Context()
	_, err := f.pool.Exec(ctx, "UPDATE chats SET harness_agent_id='atlas' WHERE id=$1", f.chatID)
	require.NoError(t, err)
	svc := adkbridge.NewPGSessionService(f.pool)
	created, err := svc.Create(ctx, &session.CreateRequest{AppName: agentChatApp, UserID: f.userID, SessionID: f.chatID, State: map[string]any{contextPrefixKey: [2]int{4096, 0}}})
	require.NoError(t, err)
	defer func() {
		require.NoError(t, svc.Delete(ctx, &session.DeleteRequest{AppName: agentChatApp, UserID: f.userID, SessionID: f.chatID}))
	}()
	now := time.Now()
	ev := &session.Event{ID: uuid.NewString(), Timestamp: now, Actions: session.EventActions{Compaction: &session.EventCompaction{
		StartTimestamp: now, EndTimestamp: now, CompactedContent: genai.NewContentFromText("A stored summary.", genai.RoleModel),
	}}}
	require.NoError(t, svc.AppendEvent(ctx, created.Session, ev))
	path := "/api/chats/" + f.chatID + "/context"
	resp, body := surfaceRequest(t, f.server, path, f.userID, nil)
	require.Equal(t, 200, resp.StatusCode, body)
	var view contextView
	require.NoError(t, json.Unmarshal([]byte(body), &view))
	require.Len(t, view.Compactions, 1)
	require.Equal(t, "A stored summary.", view.Compactions[0].Summary)
	require.Equal(t, 25, view.Shares.Instructions)
	lookups := provider.lookups.Load()
	require.Positive(t, lookups)
	resp, _ = surfaceRequest(t, f.server, path+"/compact", f.userID, map[string]any{})
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	require.Equal(t, lookups+1, provider.lookups.Load())
}
