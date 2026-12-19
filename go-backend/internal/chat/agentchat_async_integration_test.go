//go:build integration

package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/usage"
)

func newFlagOffAgentChatFixture(t *testing.T, opts ...func(*AgentChatDeps)) *agentChatFixture {
	opts = append(opts, func(d *AgentChatDeps) {
		d.TurnRunner = chatturn.NewRunner(t.Context(), nil, nil, d.SiteConfig)
	})
	return newAgentChatFixture(t, true, opts...)
}

type asyncAgentProvider struct {
	agentFakeClient
	stream func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error)
}

func (p *asyncAgentProvider) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	return p.stream(ctx, req)
}

type asyncAgentSettings struct {
	mapReader
	enabled atomic.Bool
}

func (s *asyncAgentSettings) GetSiteConfigValue(ctx context.Context, key string) (*string, error) {
	if key == "chat_async_turns_enabled" {
		value := strconv.FormatBool(s.enabled.Load())
		return &value, nil
	}
	return s.mapReader.GetSiteConfigValue(ctx, key)
}

type asyncAgentFixture struct {
	asyncChatFixture
	server   *httptest.Server
	runner   *chatturn.Runner
	library  *fakeLibrary
	builds   atomic.Int32
	settings *asyncAgentSettings

	changesMu sync.Mutex
	changes   []chatturn.StateChange
	// seenPending: for each read-type notification, whether the history a
	// listener re-reads at that moment still shows an open question.
	seenPending []bool
}

// historyReads lists the read-type history notifications (no turn id) the
// store sent for the fixture's chat.
func (f *asyncAgentFixture) historyReads() []bool {
	f.changesMu.Lock()
	defer f.changesMu.Unlock()
	return append([]bool(nil), f.seenPending...)
}

func newAsyncAgentFixture(t *testing.T, model *asyncAgentProvider, opts ...func(*AgentChatDeps)) *asyncAgentFixture {
	t.Helper()
	f := &asyncAgentFixture{asyncChatFixture: newAsyncChatFixture(t), library: &fakeLibrary{}}
	settings := &asyncAgentSettings{mapReader: mapReader{
		"chat_agent_chat_enabled":           "true",
		"chat_turn_max_concurrent_per_user": "1", "chat_turn_max_runtime_agent_seconds": "67",
	}}
	settings.enabled.Store(true)
	f.settings = settings
	kb := kbaccess.NewStore(f.pool)
	store := chatturn.NewStore(f.pool, f.messages, chatturn.StateChangeFunc(func(ctx context.Context, change chatturn.StateChange) {
		var pending, read bool
		if change.TurnID == "" && change.ChatID == f.chatID {
			// What a notification listener sees when it re-reads the chat.
			event, err := chatturn.ReadHistoryEvent(ctx, f.pool, change.UserID, change.ChatID)
			read = err == nil
			pending = read && event.Turn != nil && event.Turn.ApprovalPending
		}
		f.changesMu.Lock()
		defer f.changesMu.Unlock()
		f.changes = append(f.changes, change)
		if read {
			f.seenPending = append(f.seenPending, pending)
		}
	}))
	f.runner = chatturn.NewRunner(t.Context(), store, f.relay, settings)
	replayRunner := chatturn.NewRunner(t.Context(), store, f.relay, settings)
	post := chatturn.NewHandler(store, f.relay, f.runner, kb, nil, StripCitationMarkers)
	replay := chatturn.NewHandler(store, f.relay, replayRunner, kb, nil, StripCitationMarkers)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, f.runner.Shutdown(ctx))
	})
	deps := AgentChatDeps{
		Store: f.messages, SiteConfig: settings, Auth: agentChatTestAuth(f.pool, f.redis),
		Sessions: adkbridge.NewPGSessionService(f.pool), Runs: adkbridge.NewRunStore(f.pool, time.Hour),
		Library: f.library,
		modelFor: func(context.Context, string) (*adkbridge.Model, error) {
			f.builds.Add(1)
			return adkbridge.NewModel(model, "model"), nil
		},
		prepare: func(context.Context, ChatContextParams) (*ChatContext, error) {
			sources, text := buildChatSourcesAndContext(agentChunk)
			return &ChatContext{SystemPrompt: "SYSTEM", Sources: sources, Context: text, FinalChunks: agentChunk}, nil
		},
		TurnRunner: f.runner, TurnReader: post,
	}
	for _, opt := range opts {
		opt(&deps)
	}
	h := NewAgentChatHandler(deps)
	mux := http.NewServeMux()
	mux.Handle("POST /api/kb/{id}/agui/chat", kbaccess.NewMiddleware(kb).RequireKBUse()(h))
	mux.HandleFunc("GET /api/chats/{id}/context", h.GetAgentContext)
	mux.HandleFunc("PUT /api/chats/{id}/topics/{kbId}", h.ChatTopics)
	mux.HandleFunc("DELETE /api/chats/{id}/topics/{kbId}", h.ChatTopics)
	mux.HandleFunc("POST /api/chats/{id}/context/compact", h.CompactAgentContext)
	mux.Handle("GET /api/chats/{id}/agent-events", deps.Auth.RequireRole(auth.RoleAdmin)(http.HandlerFunc(h.AgentEvents)))
	mux.HandleFunc("GET /api/agents", h.ListAgents)
	mux.HandleFunc("GET /api/agents/{agentId}/chats", h.ListAgentChats)
	mux.HandleFunc("POST /api/agents/{agentId}/agui/chat", h.SendAgent)
	transcript := NewHandler(f.messages, nil, nil, WithAgentHistory(f.messages), WithSiteConfigReader(deps.SiteConfig), WithKBAccess(kb), WithChatAttachments(f.messages, nil, nil, nil))
	mux.HandleFunc("GET /api/chats", transcript.ListAllChats)
	mux.HandleFunc("POST /api/chats/{id}/branch", transcript.BranchChat)
	mux.HandleFunc("GET /api/chats/{id}", transcript.GetChat)
	mux.HandleFunc("GET /api/chats/{id}/messages", transcript.GetMessages)
	mux.HandleFunc("GET /api/chats/{id}/tool-calls/{callId}/code", transcript.GetAgentToolCode)
	mux.HandleFunc("GET /api/chats/{id}/turns", replay.List)
	mux.HandleFunc("GET /api/chats/{id}/turns/{turnId}/stream", replay.Stream)
	mux.HandleFunc("POST /api/chats/{id}/turns/{turnId}/cancel", post.Cancel)
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := r.Header.Get("X-Test-User")
		if user == "" {
			user = f.userID
		}
		claims, err := agentChatTestClaims(r.Context(), f.pool, user)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mux.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), claims)))
	}))
	f.server.Client().Timeout = 12 * time.Second
	t.Cleanup(f.server.Close)
	return f
}

func (f *asyncAgentFixture) sendAgent(t *testing.T, body map[string]any, key string) *http.Response {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.server.URL+"/api/kb/"+f.kbID+"/agui/chat",
		strings.NewReader(string(payload)))
	require.NoError(t, err)
	req.Header.Set("Idempotency-Key", strconv.Quote(key))
	resp, err := f.server.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (f *asyncAgentFixture) replay(t *testing.T, turnID, cursor string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.streamURL(f.server, turnID), nil)
	require.NoError(t, err)
	req.Header.Set("Last-Event-ID", cursor)
	resp, err := f.server.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (f *asyncAgentFixture) cancel(t *testing.T, turnID string) string {
	t.Helper()
	resp, err := f.server.Client().Post(f.server.URL+"/api/chats/"+f.chatID+"/turns/"+turnID+"/cancel", "", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	return readAsyncHTTP(t, resp)
}

// requireHistoryApproval checks the sidebar's view of the chat: the latest
// turn's open approval, read the way history rows and live events read it.
func (f *asyncAgentFixture) requireHistoryApproval(t *testing.T, want bool) {
	t.Helper()
	event, err := chatturn.ReadHistoryEvent(t.Context(), f.pool, f.userID, f.chatID)
	require.NoError(t, err)
	require.NotNil(t, event.Turn)
	require.Equal(t, want, event.Turn.ApprovalPending)
	if want {
		// Reading the chat does not clear it; only answering the approval does.
		_, err = f.pool.Exec(t.Context(), `INSERT INTO chat_read_state (chat_id, user_id, read_revision)
			VALUES ($1, $2, $3) ON CONFLICT (chat_id, user_id) DO UPDATE SET read_revision = EXCLUDED.read_revision`,
			f.chatID, f.userID, event.Turn.Revision)
		require.NoError(t, err)
		read, err := chatturn.ReadHistoryEvent(t.Context(), f.pool, f.userID, f.chatID)
		require.NoError(t, err)
		require.False(t, read.Unread)
		require.True(t, read.Turn.ApprovalPending)
	}
}

func (f *asyncAgentFixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), query, args...).Scan(&n))
	return n
}

func agentReadThrough(t *testing.T, r *bufio.Scanner, marker string) string {
	t.Helper()
	var cursor string
	for r.Scan() {
		line := r.Text()
		if strings.HasPrefix(line, "id: ") {
			cursor = strings.TrimPrefix(line, "id: ")
		}
		if strings.Contains(line, marker) {
			require.NotEmpty(t, cursor)
			return cursor
		}
	}
	require.NoError(t, r.Err())
	t.Fatalf("stream closed before %q", marker)
	return ""
}

func blockedAgentAnswer(release <-chan struct{}) func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	return func(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		chunks := make(chan ai.StreamChunk, 3)
		chunks <- ai.StreamChunk{Content: "First half. "}
		safego.GoCtx(ctx, func() {
			defer close(chunks)
			select {
			case <-ctx.Done():
			case <-release:
				chunks <- ai.StreamChunk{Content: "Second half [1]."}
				chunks <- ai.StreamChunk{FinishReason: "stop", Done: true}
			}
		})
		return chunks, nil
	}
}

func TestAsyncAgentDisconnectReplayAndFinalSave(t *testing.T) {
	t.Parallel()
	// A second attachment tails from the first text cursor while work continues.
	release := make(chan struct{})
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: blockedAgentAnswer(release)})
	input := agentUserMsg("", "Ask the agent")
	first := f.sendAgent(t, input, "start")
	require.Equal(t, http.StatusOK, first.StatusCode)
	turnID := first.Header.Get("X-Chat-Turn-Id")
	f.chatID = first.Header.Get("X-Chat-Id")
	cursor := agentReadThrough(t, bufio.NewScanner(first.Body), `"delta":"First half. "`)
	require.NoError(t, first.Body.Close())
	resp := f.replay(t, turnID, cursor)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Eventually(t, func() bool {
		turns := f.snapshots(t, f.server)
		return len(turns) == 1 && turns[0].Content == "First half. " && turns[0].Status == chatturn.Running
	}, 5*time.Second, 100*time.Millisecond)
	turn := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Agent, turn.Kind)
	require.Equal(t, 67*time.Second, turn.DeadlineAt.Sub(turn.StartedAt))
	require.Equal(t, "STATE_SNAPSHOT", string(turn.StateSnapshot.Type()))
	require.Equal(t, turnID, turn.ID)
	busy := f.sendAgent(t, agentUserMsg(f.chatID, "Another question"), "busy")
	require.Equal(t, http.StatusConflict, busy.StatusCode)
	require.Contains(t, readAsyncHTTP(t, busy), turnID)
	stopQueuedTurn(t, f.pool, f.sendAgent(t, agentUserMsg("", "Another chat"), "full"))
	require.EqualValues(t, 1, f.builds.Load())
	close(release)
	wire := readAsyncHTTP(t, resp)
	require.NotContains(t, wire, `"delta":"First half. "`)
	require.Contains(t, wire, `"delta":"Second half [1]."`)
	require.Contains(t, wire, `"type":"RUN_FINISHED"`)
	require.Contains(t, wire, turn.AnswerMessageID)
	require.NotContains(t, wire, "[DONE]")
	finalID := agentReadThrough(t, bufio.NewScanner(strings.NewReader(wire)), `"type":"RUN_FINISHED"`)
	require.Empty(t, readAsyncHTTP(t, f.replay(t, turnID, finalID)))
	saved := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Finished, saved.Status)
	require.Equal(t, "First half. Second half [1].", saved.Content)
	// Like the synchronous path, the detached answer stores its model and duration.
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages WHERE id = $1
		AND answer_diagnostics->>'model' <> '' AND (answer_diagnostics->>'durationMs')::bigint > 0`, turn.AnswerMessageID))
	require.Contains(t, f.cancel(t, turnID), `"status":"finished"`)
	retry := f.sendAgent(t, input, "start")
	require.Equal(t, turnID, retry.Header.Get("X-Chat-Turn-Id"))
	require.Contains(t, readAsyncHTTP(t, retry), `"type":"RUN_FINISHED"`)
	require.EqualValues(t, 1, f.builds.Load())
	// The queued and stopped turn was admitted, so it counts as well.
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM usage_events WHERE user_id = $1", f.userID))
	require.NoError(t, f.redis.FlushAll(t.Context()).Err())
	require.Contains(t, readAsyncHTTP(t, f.replay(t, turnID, "0")), "event: gap")
	require.Equal(t, saved.Content, f.snapshots(t, f.server)[0].Content)
	f.runner.BeginDrain()
	refused := f.sendAgent(t, agentUserMsg("", "During drain"), "draining")
	require.Equal(t, http.StatusServiceUnavailable, refused.StatusCode)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM chat_turns WHERE user_id = $1", f.userID))
}

func TestAsyncAgentCancelWinsAndStoppedTextEntersHistory(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	requests := make(chan ai.ChatRequest, 2)
	var calls atomic.Int32
	provider := &asyncAgentProvider{stream: func(ctx context.Context, r ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		requests <- r
		if calls.Add(1) == 1 {
			return blockedAgentAnswer(release)(ctx, r)
		}
		ch := make(chan ai.StreamChunk, 1)
		ch <- ai.StreamChunk{Content: "Follow-up.", FinishReason: "stop", Done: true}
		close(ch)
		return ch, nil
	}}
	f := newAsyncAgentFixture(t, provider)
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Question that stays"), "stop")
	agentReadThrough(t, bufio.NewScanner(resp.Body), `"delta":"First half. "`)
	require.NoError(t, resp.Body.Close())
	turnID := resp.Header.Get("X-Chat-Turn-Id")
	require.Contains(t, f.cancel(t, turnID), "cancelRequestedAt")
	close(release)
	wire := readAsyncHTTP(t, f.replay(t, turnID, "0"))
	require.Contains(t, wire, `"code":"stopped"`)
	require.NotContains(t, wire, "RUN_FINISHED")
	stopped := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Stopped, stopped.Status)
	require.Contains(t, stopped.Content, "First half.")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM agent_runs WHERE chat_turn_id = $1 AND status = 'cancelled'", stopped.ID))
	next := f.sendAgent(t, agentUserMsg(f.chatID, "Another question"), "next")
	require.Contains(t, readAsyncHTTP(t, next), "RUN_FINISHED")
	<-requests
	req := <-requests
	text := fmt.Sprint(req.Messages)
	require.Contains(t, text, "Question that stays")
	require.Contains(t, text, "[Previous answer was stopped and is incomplete.]")
}

func TestAsyncAgentPauseAndResumeNewTurn(t *testing.T) {
	t.Parallel()
	f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
		d.prepare = func(context.Context, ChatContextParams) (*ChatContext, error) { return &ChatContext{}, nil }
	})
	first := f.sendAgent(t, agentUserMsg(f.chatID, "How high is the budget?"), "pause")
	require.Contains(t, readAsyncHTTP(t, first), `"type":"interrupt"`)
	paused := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Finished, paused.Status)
	require.True(t, paused.ApprovalPending)
	f.requireHistoryApproval(t, true)
	state := paused.StateSnapshot.Snapshot.(map[string]any)
	intr := state["interrupts"].([]any)[0].(map[string]any)
	blocked := f.sendAgent(t, agentUserMsg(f.chatID, "Skip approval"), "skip")
	require.Equal(t, http.StatusConflict, blocked.StatusCode)
	require.Contains(t, readAsyncHTTP(t, blocked), "thread_has_open_interrupt")
	body := map[string]any{"threadId": f.chatID, "resume": []any{map[string]any{
		"interruptId": intr["id"], "status": "resolved",
		"payload": map[string]any{"actionId": "library", "args": map[string]any{"userFileIds": []string{"f1"}}},
	}}}
	resumed := f.sendAgent(t, body, "approve")
	wire := readAsyncHTTP(t, resumed)
	require.Contains(t, wire, `"type":"success"`)
	require.Contains(t, wire, `"parentRunId":"`+state["runId"].(string)+`"`)
	turns := f.snapshots(t, f.server)
	require.Len(t, turns, 2)
	require.Equal(t, paused.QuestionMessageID, turns[0].QuestionMessageID)
	require.NotEqual(t, paused.ID, turns[0].ID)
	require.Equal(t, agentTextsDE.libraryAdded, turns[0].Content)
	require.False(t, turns[1].ApprovalPending)
	f.requireHistoryApproval(t, false)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM usage_events WHERE user_id = $1", f.userID))
	retry := f.sendAgent(t, body, "approve")
	require.Equal(t, resumed.Header.Get("X-Chat-Turn-Id"), retry.Header.Get("X-Chat-Turn-Id"))
	require.Contains(t, readAsyncHTTP(t, retry), `"type":"success"`)
	require.Len(t, f.library.calls, 1)
	chats, err := f.messages.GetChats(t.Context(), f.kbID, f.userID)
	require.NoError(t, err)
	for _, chat := range chats {
		require.False(t, chat.HasBranches, "the paused run's empty answer is no branch")
	}
}

func TestAsyncAgentHonoursTurnBudget(t *testing.T) {
	t.Parallel()
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: blockedAgentAnswer(make(chan struct{}))})
	f.settings.mapReader["chat_turn_budget_seconds"] = "1"
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Question over the time budget"), "budget")
	require.Contains(t, readAsyncHTTP(t, resp), `"type":"RUN_ERROR"`)
	turn := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Failed, turn.Status)
	require.Equal(t, chatturn.Timeout, turn.Reason)
	require.Equal(t, "First half. ", turn.Content)
}

func TestAsyncAgentStopsOnRevokedAccessWithoutAttachment(t *testing.T) {
	t.Parallel()
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: blockedAgentAnswer(make(chan struct{}))})
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Question in a private KB"), "revoke")
	agentReadThrough(t, bufio.NewScanner(resp.Body), `"delta":"First half. "`)
	require.NoError(t, resp.Body.Close())
	turnID := resp.Header.Get("X-Chat-Turn-Id")
	_, err := f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM chat_turns WHERE id = $1 AND status = 'stopped'", turnID) == 1
	}, 6*time.Second, 100*time.Millisecond)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM messages m JOIN chat_turns t ON m.id = t.answer_message_id WHERE t.id = $1 AND m.content = 'First half. '", turnID))
	forbidden := f.replay(t, turnID, "0")
	require.Equal(t, http.StatusForbidden, forbidden.StatusCode)
}

func TestAsyncAgentCancelsInFlightTool(t *testing.T) {
	t.Parallel()
	toolStarted := make(chan struct{})
	requests := make(chan ai.ChatRequest, 2)
	var modelCalls atomic.Int32
	provider := &asyncAgentProvider{stream: func(_ context.Context, r ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		requests <- r
		ch := make(chan ai.StreamChunk, 2)
		if modelCalls.Add(1) == 1 {
			ch <- ai.StreamChunk{Content: "Before the tool. "}
			ch <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{
				{ID: "test-tool", Name: "kb_search", Type: "function", Arguments: `{"query":"wait here"}`},
			}}
		} else {
			ch <- ai.StreamChunk{Content: "Next answer.", FinishReason: "stop", Done: true}
		}
		close(ch)
		return ch, nil
	}}
	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
		prepare := d.prepare
		d.prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
			if p.SearchQuery == "wait here" {
				close(toolStarted)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return prepare(ctx, p)
		}
	})
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Question before a cancelled tool"), "tool")
	cursor := agentReadThrough(t, bufio.NewScanner(resp.Body), `"type":"TOOL_CALL_END"`)
	require.NoError(t, resp.Body.Close())
	select {
	case <-toolStarted:
	case <-time.After(4 * time.Second):
		t.Fatal("tool did not start")
	}
	id := resp.Header.Get("X-Chat-Turn-Id")
	f.cancel(t, id)
	wire := readAsyncHTTP(t, f.replay(t, id, cursor))
	require.Contains(t, wire, `"type":"TOOL_CALL_RESULT"`)
	require.Contains(t, wire, `"toolCallId":"test-tool"`)
	require.Contains(t, wire, `{\"error\":\"cancelled\"}`)
	require.Contains(t, wire, `"code":"stopped"`)
	turn := f.snapshots(t, f.server)[0]
	require.Equal(t, []any{"test-tool"}, turn.StateSnapshot.Snapshot.(map[string]any)["cancelledToolCallIds"])
	// No text came after the call: the last message stays the answer.
	require.Equal(t, "Before the tool. ", turn.Content)

	followup := f.sendAgent(t, agentUserMsg(f.chatID, "Next question"), "after-tool")
	require.Contains(t, readAsyncHTTP(t, followup), "RUN_FINISHED")
	<-requests
	req := <-requests
	require.NotContains(t, fmt.Sprint(req.Messages), "test-tool")
	require.Contains(t, fmt.Sprint(req.Messages), "Question before a cancelled tool")
	require.Contains(t, fmt.Sprint(req.Messages), "Before the tool.")
}

func TestAsyncAgentFailureKeepsQuestionAndExcludesPartial(t *testing.T) {
	t.Parallel()
	requests := make(chan ai.ChatRequest, 2)
	var calls atomic.Int32
	provider := &asyncAgentProvider{stream: func(_ context.Context, r ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		requests <- r
		ch := make(chan ai.StreamChunk, 2)
		if calls.Add(1) == 1 {
			ch <- ai.StreamChunk{Content: "Hidden from the next model prompt."}
			ch <- ai.StreamChunk{Done: true, Err: fmt.Errorf("private provider error")}
		} else {
			ch <- ai.StreamChunk{Content: "Next answer.", FinishReason: "stop", Done: true}
		}
		close(ch)
		return ch, nil
	}}
	f := newAsyncAgentFixture(t, provider)
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Saved question"), "failure")
	wire := readAsyncHTTP(t, resp)
	require.Contains(t, wire, `"type":"RUN_ERROR"`)
	require.NotContains(t, wire, "private provider error")
	turn := f.snapshots(t, f.server)[0]
	require.Equal(t, chatturn.Failed, turn.Status)
	require.Equal(t, "Hidden from the next model prompt.", turn.Content)
	next := f.sendAgent(t, agentUserMsg(f.chatID, "Next question"), "after-failure")
	require.Contains(t, readAsyncHTTP(t, next), "RUN_FINISHED")
	<-requests
	req := <-requests
	require.Contains(t, fmt.Sprint(req.Messages), "Saved question")
	require.NotContains(t, fmt.Sprint(req.Messages), turn.Content)
}

func TestAsyncAgentSavesWithoutAnAttachment(t *testing.T) {
	release := make(chan struct{})
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: blockedAgentAnswer(release)})
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Finish after I leave"), "detached")
	agentReadThrough(t, bufio.NewScanner(resp.Body), `"delta":"First half. "`)
	require.NoError(t, resp.Body.Close())
	close(release)
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM chat_turns t JOIN messages m ON m.id = t.answer_message_id
			WHERE t.chat_id = $1 AND t.status = 'finished' AND m.content = 'First half. Second half [1].'`, f.chatID) == 1
	}, 5*time.Second, 100*time.Millisecond)
}

func TestAsyncAgentExpiredPauseIsClosed(t *testing.T) {
	t.Parallel()
	f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
		d.prepare = func(context.Context, ChatContextParams) (*ChatContext, error) { return &ChatContext{}, nil }
	})
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Question awaiting approval"), "pause")
	require.Contains(t, readAsyncHTTP(t, resp), `"type":"interrupt"`)
	paused := f.snapshots(t, f.server)[0]
	state := paused.StateSnapshot.Snapshot.(map[string]any)
	intr := state["interrupts"].([]any)[0].(map[string]any)
	_, err := f.pool.Exec(t.Context(), "UPDATE agent_runs SET expires_at = now() - interval '1 second' WHERE chat_turn_id = $1", paused.ID)
	require.NoError(t, err)
	require.False(t, f.snapshots(t, f.server)[0].ApprovalPending)
	f.requireHistoryApproval(t, false)
	body := map[string]any{"threadId": f.chatID, "resume": []any{map[string]any{"interruptId": intr["id"], "status": "cancelled"}}}
	expired := f.sendAgent(t, body, "expired")
	require.Equal(t, http.StatusConflict, expired.StatusCode)
	require.Contains(t, readAsyncHTTP(t, expired), "interrupt_expired")
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM chat_turns WHERE chat_id = $1", f.chatID))
	retired := f.sendAgent(t, body, "expired")
	require.Equal(t, http.StatusNotFound, retired.StatusCode)
	require.Contains(t, readAsyncHTTP(t, retired), "no_open_interrupt")
}

func TestAsyncAgentRechecksAccessBeforeFinalSave(t *testing.T) {
	release := make(chan struct{})
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: blockedAgentAnswer(release)})
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Require a final access check"), "recheck")
	agentReadThrough(t, bufio.NewScanner(resp.Body), `"delta":"First half. "`)
	require.NoError(t, resp.Body.Close())
	_, err := f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
	require.NoError(t, err)
	close(release)
	require.Eventually(t, func() bool {
		return f.count(t, "SELECT count(*) FROM chat_turns WHERE chat_id = $1 AND status = 'stopped'", f.chatID) == 1
	}, 5*time.Second, 100*time.Millisecond)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM agent_runs WHERE user_id = $1 AND status = 'completed'", f.userID))
}

func TestAsyncAgentRestrictedReplayAndSnapshot(t *testing.T) {
	t.Parallel()
	provider := &asyncAgentProvider{stream: func(_ context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		ch := make(chan ai.StreamChunk, 3)
		ch <- ai.StreamChunk{Content: "Cited answer ["}
		ch <- ai.StreamChunk{Content: "1]."}
		ch <- ai.StreamChunk{FinishReason: "stop", Done: true}
		close(ch)
		return ch, nil
	}}
	f := newAsyncAgentFixture(t, provider)
	_, err := f.pool.Exec(t.Context(), "UPDATE knowledge_bases SET viewer_see_citations = false WHERE id = $1", f.kbID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), "UPDATE kb_members SET role = 'view' WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
	require.NoError(t, err)
	resp := f.sendAgent(t, agentUserMsg(f.chatID, "Check citation projection"), "citations")
	wire := readAsyncHTTP(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.NotContains(t, wire, "mensa.pdf")
	require.NotContains(t, wire, "[1]")
	require.Contains(t, wire, "RUN_FINISHED")
	turn := f.snapshots(t, f.server)[0]
	require.Equal(t, "Cited answer.", turn.Content)
	_, err = f.pool.Exec(t.Context(), "UPDATE knowledge_bases SET viewer_see_citations = true WHERE id = $1", f.kbID)
	require.NoError(t, err)
	require.Contains(t, readAsyncHTTP(t, f.replay(t, turn.ID, "0")), "mensa.pdf")
	require.Equal(t, "Cited answer [1].", f.snapshots(t, f.server)[0].Content)
}

func noAgentEvidence(context.Context, ChatContextParams) (*ChatContext, error) {
	return &ChatContext{}, nil
}

func agentApprovalFromWire(t *testing.T, thread, wire string) map[string]any {
	t.Helper()
	for _, line := range strings.Split(wire, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event struct {
			Outcome struct {
				Interrupts []struct{ ID string } `json:"interrupts"`
			} `json:"outcome"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event))
		if len(event.Outcome.Interrupts) == 1 {
			return map[string]any{"threadId": thread, "resume": []any{map[string]any{
				"interruptId": event.Outcome.Interrupts[0].ID, "status": "resolved",
				"payload": map[string]any{"actionId": "library", "args": map[string]any{"userFileIds": []string{"f1"}}},
			}}}
		}
	}
	t.Fatalf("no approval interrupt in %s", wire)
	return nil
}

func TestAgentApprovalAcrossAsyncFlagTransitions(t *testing.T) {
	t.Parallel()
	// Either stream can resume the same approval, charge the original question
	// once, and save the confirmation directly under that question.
	for _, pauseAsync := range []bool{false, true} {
		t.Run(fmt.Sprintf("pauseAsync=%t", pauseAsync), func(t *testing.T) {
			f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
				d.prepare = noAgentEvidence
				d.Usage = usage.NewRecorder(d.Store.pool)
			})
			f.settings.enabled.Store(pauseAsync)
			pause := f.sendAgent(t, agentUserMsg(f.chatID, "A question that needs approval"), "pause")
			require.Equal(t, pauseAsync, pause.Header.Get("X-Chat-Turn-Id") != "")
			approval := agentApprovalFromWire(t, f.chatID, readAsyncHTTP(t, pause))
			f.settings.enabled.Store(!pauseAsync)
			if pauseAsync {
				f.requireHistoryApproval(t, true)
			}
			before := len(f.historyReads())
			resume := f.sendAgent(t, approval, "resume")
			require.Equal(t, !pauseAsync, resume.Header.Get("X-Chat-Turn-Id") != "")
			require.Contains(t, readAsyncHTTP(t, resume), `"type":"success"`)
			if pauseAsync {
				// The legacy claim closed the async pause: open history views
				// hear about it after the claim committed, so their re-read
				// no longer shows the open question.
				seen := f.historyReads()[before:]
				require.NotEmpty(t, seen)
				require.False(t, seen[0])
				f.requireHistoryApproval(t, false)
			}
			require.Len(t, f.library.calls, 1)
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM usage_events WHERE user_id = $1", f.userID))
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages a JOIN messages q ON q.id = a.parent_message_id
				WHERE a.chat_id = $1 AND a.content = $2 AND q.role = 'user' AND q.content = $3`,
				f.chatID, agentTextsDE.libraryAdded, "A question that needs approval"))
		})
	}
}

func TestAgentApprovalRechecksWriteAccessAtDispatch(t *testing.T) {
	t.Parallel()
	// Downgrade the role or revoke addSources after the HTTP role has been
	// captured. Detached runner view checks still pass and the resume finishes
	// with a refusal and zero library writes.
	for _, detached := range []bool{false, true} {
		for _, revokeRole := range []bool{true, false} {
			t.Run(fmt.Sprintf("detached=%t/revokeRole=%t", detached, revokeRole), func(t *testing.T) {
				var f *asyncAgentFixture
				var builds atomic.Int32
				f = newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
					d.prepare = noAgentEvidence
					build := d.modelFor
					d.modelFor = func(ctx context.Context, kbID string) (*adkbridge.Model, error) {
						if builds.Add(1) == 2 {
							var err error
							if revokeRole {
								_, err = f.pool.Exec(ctx, "UPDATE kb_members SET role = 'view' WHERE kb_id = $1 AND user_id = $2", kbID, f.userID)
							} else {
								_, err = f.pool.Exec(ctx, "UPDATE knowledge_bases SET editor_add_sources = false WHERE id = $1", kbID)
							}
							if err != nil {
								return nil, err
							}
						}
						return build(ctx, kbID)
					}
				})
				_, err := f.pool.Exec(t.Context(), "UPDATE kb_members SET role = 'edit' WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "UPDATE knowledge_bases SET editor_see_sources = true, editor_add_sources = true WHERE id = $1", f.kbID)
				require.NoError(t, err)
				f.settings.enabled.Store(detached)
				approval := agentApprovalFromWire(t, f.chatID, readAsyncHTTP(t,
					f.sendAgent(t, agentUserMsg(f.chatID, "Check the live permissions"), "pause")))
				wire := readAsyncHTTP(t, f.sendAgent(t, approval, "resume"))
				require.Contains(t, wire, `"type":"success"`)
				require.Contains(t, wire, agentTextsDE.actRefused)
				require.Empty(t, f.library.calls)
				require.Equal(t, 2, f.count(t, "SELECT count(*) FROM agent_runs WHERE user_id = $1 AND status = 'completed'", f.userID))
				if detached {
					require.Equal(t, chatturn.Finished, f.snapshots(t, f.server)[0].Status)
				}
			})
		}
	}
}

func TestAgentApprovalRevalidatesSessionAtWriteDispatch(t *testing.T) {
	t.Parallel()
	// Oracle: a model built after authentication demotes or disables the
	// account before ADK sees the approval. Even with view access and
	// without a stream authorization poll, no library write may dispatch.
	for _, detached := range []bool{false, true} {
		for _, change := range []struct {
			name, sql string
		}{
			{"demoted", "UPDATE users SET role = 'user' WHERE id = $1"},
			{"disabled", "UPDATE users SET disabled_at = now() WHERE id = $1"},
			{"session revoked", "UPDATE users SET session_version = session_version + 1 WHERE id = $1"},
		} {
			t.Run(fmt.Sprintf("detached=%t/%s", detached, change.name), func(t *testing.T) {
				var f *asyncAgentFixture
				var builds atomic.Int32
				f = newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
					d.prepare = noAgentEvidence
					build := d.modelFor
					d.modelFor = func(ctx context.Context, kbID string) (*adkbridge.Model, error) {
						if builds.Add(1) == 2 {
							if _, err := f.pool.Exec(ctx, change.sql, f.userID); err != nil {
								return nil, err
							}
						}
						return build(ctx, kbID)
					}
				})
				_, err := f.pool.Exec(t.Context(), "UPDATE users SET role = 'superadmin' WHERE id = $1", f.userID)
				require.NoError(t, err)
				_, err = f.pool.Exec(t.Context(), "UPDATE kb_members SET role = 'view' WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
				require.NoError(t, err)
				f.settings.enabled.Store(detached)
				approval := agentApprovalFromWire(t, f.chatID, readAsyncHTTP(t,
					f.sendAgent(t, agentUserMsg(f.chatID, "Check the live session"), "pause")))
				wire := readAsyncHTTP(t, f.sendAgent(t, approval, "resume"))
				require.Contains(t, wire, agentTextsDE.actRefused)
				require.Empty(t, f.library.calls)
			})
		}
	}
}

func TestAgentDetachedResumeFindsInlineQuestionAcrossTabs(t *testing.T) {
	t.Parallel()
	// Oracle: the run's persisted question wins even if a different tab
	// stored identical text first. An old pause needs a unique match to
	// the invocation input. Ambiguity leaves the pause open and makes no write.
	for _, tc := range []struct {
		name, otherQuestion string
		legacy, ambiguous   bool
	}{
		{name: "persisted link", otherQuestion: "Question for the paused run"},
		{name: "legacy unique", otherQuestion: "Question from the other tab", legacy: true},
		{name: "legacy ambiguous", otherQuestion: "Question for the paused run", legacy: true, ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) { d.prepare = noAgentEvidence })
			f.settings.enabled.Store(false)
			const question = "Question for the paused run"
			pause := agentUserMsg(f.chatID, question)
			approval := agentApprovalFromWire(t, f.chatID, readAsyncHTTP(t, f.sendAgent(t, pause, "pause")))
			runID := pause["runId"]
			var questionID, linkedID string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT id::text FROM messages WHERE chat_id = $1 AND content = $2`,
				f.chatID, question).Scan(&questionID))
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT question_message_id::text FROM agent_runs WHERE id = $1",
				runID).Scan(&linkedID))
			require.Equal(t, questionID, linkedID)
			if tc.legacy {
				_, err := f.pool.Exec(t.Context(), "UPDATE agent_runs SET question_message_id = NULL WHERE id = $1", runID)
				require.NoError(t, err)
			}
			// Reproduce the committed ordering where another tab inserted a
			// message between the run's start and its question hook.
			_, err := f.pool.Exec(t.Context(), `INSERT INTO messages (chat_id, role, content, created_at)
				SELECT $1, 'user', $2, created_at FROM agent_runs WHERE id = $3`, f.chatID, tc.otherQuestion, runID)
			require.NoError(t, err)
			f.settings.enabled.Store(true)
			resume := f.sendAgent(t, approval, "resume")
			wire := readAsyncHTTP(t, resume)
			if tc.ambiguous {
				require.Equal(t, http.StatusConflict, resume.StatusCode)
				require.JSONEq(t, `{"error":"paused_question_unresolved"}`, wire)
				require.Empty(t, f.library.calls)
				require.Equal(t, 1, f.count(t, "SELECT count(*) FROM agent_runs WHERE id = $1 AND status = 'interrupted'", runID))
				require.Zero(t, f.count(t, "SELECT count(*) FROM chat_turns WHERE chat_id = $1", f.chatID))
				return
			}
			require.Equal(t, http.StatusOK, resume.StatusCode)
			require.Contains(t, wire, agentTextsDE.libraryAdded)
			require.Len(t, f.library.calls, 1)
			require.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages
				WHERE chat_id = $1 AND parent_message_id = $2 AND content = $3`, f.chatID, questionID, agentTextsDE.libraryAdded))
		})
	}
}

func TestAsyncAgentResumeSettlesBeforeFirstFrame(t *testing.T) {
	t.Parallel()
	// An executor can fail before emitting anything. The synthetic RUN_STARTED
	// must still name the parent recorded in the admission transaction.
	var builds atomic.Int32
	f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
		d.prepare = noAgentEvidence
		build := d.modelFor
		d.modelFor = func(ctx context.Context, kbID string) (*adkbridge.Model, error) {
			if builds.Add(1) == 2 {
				return nil, fmt.Errorf("model unavailable before stream starts")
			}
			return build(ctx, kbID)
		}
	})
	pause := f.sendAgent(t, agentUserMsg(f.chatID, "Pause before the failing resume"), "pause")
	approval := agentApprovalFromWire(t, f.chatID, readAsyncHTTP(t, pause))
	parent := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)["runId"]
	resume := f.sendAgent(t, approval, "resume")
	wire := readAsyncHTTP(t, resume)
	require.Contains(t, wire, `"type":"RUN_STARTED"`)
	require.Contains(t, wire, fmt.Sprintf(`"parentRunId":"%s"`, parent))
	require.Contains(t, wire, `"type":"RUN_ERROR"`)
	settled := f.snapshots(t, f.server)[0]
	require.Zero(t, settled.Cursor)
	require.Equal(t, chatturn.Failed, settled.Status)
	require.Equal(t, parent, settled.StateSnapshot.Snapshot.(map[string]any)["parentRunId"])
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM chat_turns WHERE id = $1 AND agent_state->>'parentRunId' = $2", settled.ID, parent))
}

func TestAsyncAgentKeepsBoundedCommittedHistory(t *testing.T) {
	t.Parallel()
	// The production answer request sees the latest prior question and answer
	// capped at 200 runes each. The current question is kept intact, and
	// old raw tool events are never decoded, even in a long thread.
	const rounds = 5
	requests := make(chan ai.ChatRequest, rounds+1)
	answer := strings.Repeat("Ü", 230) + " answer tail"
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: func(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		requests <- req
		out := make(chan ai.StreamChunk, 1)
		out <- ai.StreamChunk{Content: answer, FinishReason: "stop", Done: true}
		close(out)
		return out, nil
	}})
	f.settings.mapReader["chat_answer_history_messages"] = "2"
	f.settings.mapReader["chat_answer_history_max_chars"] = "200"
	for i := range rounds {
		q := fmt.Sprintf("Question %d %s question tail", i, strings.Repeat("ä", 230))
		require.Contains(t, readAsyncHTTP(t, f.sendAgent(t, agentUserMsg(f.chatID, q), fmt.Sprint(i))), "RUN_FINISHED")
		<-requests
	}
	// These historical tool events have valid JSONB but undecodable ADK
	// timestamps. A full history load fails before the model is invoked.
	_, err := f.pool.Exec(t.Context(), `INSERT INTO adk_events (app_name, user_id, session_id, id, ts, body)
		SELECT $1, $2, $3, gen_random_uuid()::text, now() - interval '1 hour',
			jsonb_build_object('timestamp', 'old timestamp encoding', 'invocationId', 'old-tool', 'content',
				jsonb_build_object('parts', jsonb_build_array(jsonb_build_object('functionResponse',
					jsonb_build_object('response', jsonb_build_object('payload', repeat('x', 65536)))))))
		FROM generate_series(1, 32)`, agentChatApp, f.userID, f.chatID)
	require.NoError(t, err)
	current := "Current " + strings.Repeat("ö", 230) + " question tail"
	require.Contains(t, readAsyncHTTP(t, f.sendAgent(t, agentUserMsg(f.chatID, current), "final")), "RUN_FINISHED")
	var prior []string
	var sawCurrent bool
	for _, msg := range (<-requests).Messages {
		sawCurrent = sawCurrent || strings.Contains(msg.Content, current)
		if strings.HasPrefix(msg.Content, "Question ") || strings.HasPrefix(msg.Content, "Ü") {
			prior = append(prior, msg.Content)
		}
	}
	require.True(t, sawCurrent)
	require.Len(t, prior, 2)
	require.True(t, strings.HasPrefix(prior[0], "Question 4 "))
	require.Equal(t, 200, utf8.RuneCountInString(prior[0]))
	require.Equal(t, strings.Repeat("Ü", 200), prior[1])
}

func TestAsyncAgentReasoningSnapshotAfterEviction(t *testing.T) {
	t.Parallel()
	// After losing the reasoning start frames, the durable snapshot supplies
	// the active step and message ID for the first retained reasoning delta.
	release := make(chan struct{})
	provider := &asyncAgentProvider{stream: func(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		chunks := make(chan ai.StreamChunk, 3)
		chunks <- ai.StreamChunk{ReasoningContent: "First thought. "}
		safego.GoCtx(ctx, func() {
			defer close(chunks)
			select {
			case <-ctx.Done():
			case <-release:
				chunks <- ai.StreamChunk{ReasoningContent: "Second thought. "}
				chunks <- ai.StreamChunk{Content: "Answer.", FinishReason: "stop", Done: true}
			}
		})
		return chunks, nil
	}}
	f := newAsyncAgentFixture(t, provider)
	input := agentUserMsg(f.chatID, "Think through the question")
	input["forwardedProps"] = map[string]string{"reasoning": "low"}
	first := f.sendAgent(t, input, "reason")
	id := first.Header.Get("X-Chat-Turn-Id")
	cursor := agentReadThrough(t, bufio.NewScanner(first.Body), `"delta":"First thought. "`)
	require.NoError(t, first.Body.Close())
	var checkpoint chatturn.Snapshot
	require.Eventually(t, func() bool {
		checkpoint = f.snapshots(t, f.server)[0]
		return checkpoint.Status == chatturn.Running && cursor == strconv.FormatInt(checkpoint.Cursor, 10)
	}, 5*time.Second, 100*time.Millisecond)
	require.NoError(t, f.redis.FlushAll(t.Context()).Err())
	require.Contains(t, readAsyncHTTP(t, f.replay(t, id, "0")), "event: gap")
	snapshot := f.snapshots(t, f.server)[0]
	state := snapshot.StateSnapshot.Snapshot.(map[string]any)
	require.Equal(t, true, state["reasoningOpen"])
	require.Contains(t, fmt.Sprint(state["step"]), "answer")
	reasoningID, _ := state["reasoningId"].(string)
	require.NotEmpty(t, reasoningID)
	close(release)
	wire := readAsyncHTTP(t, f.replay(t, id, strconv.FormatInt(snapshot.Cursor, 10)))
	require.NotContains(t, wire, `"type":"REASONING_MESSAGE_START"`)
	require.Contains(t, wire, fmt.Sprintf(`"messageId":"%s","delta":"Second thought. "`, reasoningID))
	require.Contains(t, wire, `"type":"RUN_FINISHED"`)
}

// The oracle is the rule of agui.InterimTextEvent: text before a tool call is
// a step of the stored answer, whose content is the text after the last call;
// without any, the last message stays the content and is no step. A reader
// without citations gets the moved text's held-back tail before the event.
func TestAsyncAgentInterimTextBecomesAStep(t *testing.T) {
	t.Parallel()
	for _, final := range []string{"The answer.", ""} {
		t.Run("final="+final, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			provider := &asyncAgentProvider{stream: func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error) {
				ch := make(chan ai.StreamChunk, 2)
				if calls.Add(1) == 1 {
					ch <- ai.StreamChunk{Content: "I look first."}
					ch <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{
						{ID: "c1", Name: "kb_search", Type: "function", Arguments: `{"query":"budget"}`}}}
				} else {
					ch <- ai.StreamChunk{Content: final, FinishReason: "stop", Done: true}
				}
				close(ch)
				return ch, nil
			}}
			f := newAsyncAgentFixture(t, provider)
			resp := f.sendAgent(t, agentUserMsg(f.chatID, "Budget?"), "note")
			wire := readAsyncHTTP(t, resp)
			require.Contains(t, wire, `"name":"justrag.interim_text.v1"`)
			require.Less(t, strings.Index(wire, "interim_text"), strings.Index(wire, "TOOL_CALL_START"))

			var content string
			var steps []TrajectoryEvent
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT content, trajectory FROM messages WHERE chat_id=$1 AND role='ai'`, f.chatID).Scan(&content, &steps))
			i := lastNote(steps)
			if final == "" {
				require.Equal(t, "I look first.", content)
				require.Equal(t, -1, i)
				return
			}
			require.Equal(t, final, content)
			require.Equal(t, TrajectoryEvent{Stage: AgentNoteStage, Text: "I look first.", ToolCallID: "c1"}, steps[i])
			require.Equal(t, final, f.snapshots(t, f.server)[0].Content)
		})
	}
}

// Oracle: a model that goes silent is asked once more and the turn goes on; one
// that stays silent, or falls silent in the middle of its answer, ends the turn
// as timed out, long before its deadline, and the text so far stays.
func TestAsyncAgentSilentModel(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		silent  int32
		text    string
		calls   int32
		status  string
		content string
	}{
		"recovers":      {1, "", 2, "finished", "The answer."},
		"stays silent":  {9, "", 2, "timeout", ""},
		"after a start": {9, "Half an ", 1, "timeout", "Half an "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			provider := &asyncAgentProvider{stream: func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error) {
				ch := make(chan ai.StreamChunk, 1)
				if calls.Add(1) > tc.silent {
					ch <- ai.StreamChunk{Content: "The answer.", FinishReason: "stop", Done: true}
					close(ch)
				} else if tc.text != "" {
					ch <- ai.StreamChunk{Content: tc.text}
				}
				return ch, nil
			}}
			provider.stream = untilDone(provider.stream)
			f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
				d.modelFor = func(context.Context, string) (*adkbridge.Model, error) {
					return adkbridge.NewModel(provider, "model", adkbridge.WithSilence(300*time.Millisecond)), nil
				}
			})
			start := time.Now()
			readAsyncHTTP(t, f.sendAgent(t, agentUserMsg(f.chatID, "Budget?"), "silent"))
			require.Less(t, time.Since(start), 20*time.Second)
			var status, content string
			require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT COALESCE(t.reason,t.status), m.content FROM chat_turns t JOIN messages m ON m.id=t.answer_message_id WHERE t.chat_id=$1`, f.chatID).Scan(&status, &content))
			require.Equal(t, tc.status, status)
			require.Equal(t, tc.content, content)
			require.Equal(t, tc.calls, calls.Load())
		})
	}
}

// untilDone ends a stream that is left open once its call is cancelled, as the
// provider client does.
func untilDone(open func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error)) func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	return func(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		in, err := open(ctx, req)
		out := make(chan ai.StreamChunk)
		go func() {
			defer close(out)
			for {
				select {
				case c, ok := <-in:
					if !ok {
						return
					}
					select {
					case out <- c:
					case <-ctx.Done():
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()
		return out, err
	}
}

// Oracle: a model that only ever repeats one tool call ends the turn as
// finished, and the user reads, live and after a reload, that it had to stop.
func TestAsyncAgentLoopEndsWithAText(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	provider := &asyncAgentProvider{stream: func(context.Context, ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		ch := make(chan ai.StreamChunk, 1)
		ch <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{
			{ID: fmt.Sprint("c", calls.Add(1)), Name: "kb_search", Type: "function", Arguments: `{"query":"budget"}`}}}
		close(ch)
		return ch, nil
	}}
	f := newAsyncAgentFixture(t, provider)
	wire := readAsyncHTTP(t, f.sendAgent(t, agentUserMsg(f.chatID, "Budget?"), "loop"))
	require.Less(t, calls.Load(), int32(12))
	require.Contains(t, wire, "Ich musste hier aufhören")
	var status, content string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT t.status, m.content FROM chat_turns t JOIN messages m ON m.id=t.answer_message_id WHERE t.chat_id=$1`, f.chatID).Scan(&status, &content))
	require.Equal(t, "finished", status)
	require.Equal(t, agentTextsDE.noAnswer, content)
}
