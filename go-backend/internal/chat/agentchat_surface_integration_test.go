//go:build integration

package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/stretchr/testify/require"
)

func surfaceRequest(t *testing.T, server *httptest.Server, path, user string, input map[string]any) (*http.Response, string) {
	t.Helper()
	method := http.MethodGet
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		require.NoError(t, err)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Test-User", user)
	resp, err := server.Client().Do(req)
	require.NoError(t, err)
	return resp, readAsyncHTTP(t, resp)
}

func TestIndependentAgentThread(t *testing.T) {
	// Exercise the HTTP surface, the real admission transaction and the owner's
	// reloaded transcript. Only retrieval and the model are scripted.
	var searches atomic.Int32
	client := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Hello!"), agentTextTurn("From the topic [1].")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.SiteConfig.(*asyncAgentSettings).enabled.Store(false)
		modelFor := d.modelFor
		d.modelFor = func(ctx context.Context, kbID string) (*adkbridge.Model, error) {
			if kbID != "" {
				return nil, errors.New("attached topic selected the agent model")
			}
			return modelFor(ctx, kbID)
		}
		def, _ := LookupAgent("atlas")
		prepare := d.prepare
		d.prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
			if p.KbSystemPrompt != agentInstruction(&def) {
				return nil, errors.New("attached topic replaced the agent instructions")
			}
			if searches.Add(1) > 1 {
				return &ChatContext{}, nil
			}
			return prepare(ctx, p)
		}
		d.condense = func(_ context.Context, _ string, _ *string, q, _, _ string) (string, error) { return q, nil }
	})
	const route = "/api/agents/atlas/agui/chat"
	const list = "/api/agents/atlas/chats"
	other := agentChatUser(t, f.pool)
	first, wire := surfaceRequest(t, f.server, route, f.userID, agentUserMsg("", "Hi"))
	require.Equal(t, 200, first.StatusCode, wire)
	id := first.Header.Get("X-Chat-Id")
	require.NotEmpty(t, id)
	require.NotEmpty(t, first.Header.Get("X-Chat-Turn-Id"))
	require.Contains(t, wire, "Hello!")
	require.Contains(t, wire, "RUN_FINISHED")
	require.Empty(t, withoutTodoWrite(client.requests()[0].Tools))
	require.Zero(t, searches.Load())
	_, history := surfaceRequest(t, f.server, list, f.userID, nil)
	require.Contains(t, history, id)
	require.Contains(t, history, `"agentId":"atlas"`)
	shared, err := f.messages.GetAllChats(t.Context(), f.userID, "user", 10)
	require.NoError(t, err)
	for _, r := range shared {
		require.NotEqual(t, id, r.ID)
	}
	resp, wire := surfaceRequest(t, f.server, list, other, nil)
	require.Equal(t, 200, resp.StatusCode)
	require.JSONEq(t, "[]", wire)
	for _, suffix := range []string{"messages", "turns"} {
		resp, _ = surfaceRequest(t, f.server, "/api/chats/"+id+"/"+suffix, other, nil)
		require.Equal(t, 404, resp.StatusCode)
	}
	resume := map[string]any{"threadId": id, "resume": []any{map[string]any{"interruptId": "unknown", "status": "resolved"}}}
	resp, wire = surfaceRequest(t, f.server, route, other, resume)
	require.Equal(t, 404, resp.StatusCode, wire)
	require.Contains(t, wire, "thread_not_found")
	usage := func(column string) int {
		return f.count(t, "SELECT COALESCE(sum("+column+"),0)::int FROM kb_usage_daily WHERE kb_id=$1", f.kbID)
	}
	chatsBefore, questionsBefore := usage("chats"), usage("user_messages")
	question := agentUserMsg("", "What's in the topic?")
	question["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, wire = surfaceRequest(t, f.server, route, other, question)
	require.Equal(t, 403, resp.StatusCode, wire)
	require.Zero(t, f.count(t, "SELECT count(*) FROM chats WHERE user_id=$1", other))
	question["threadId"] = id
	resp, wire = surfaceRequest(t, f.server, route, f.userID, question)
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "From the topic [1]")
	require.Contains(t, wire, "justrag.sources.v1")
	// The chat counts for its topic from the moment the topic is attached.
	require.Equal(t, usage("chats"), chatsBefore+1)
	require.Equal(t, usage("user_messages"), questionsBefore+1)
	_, wire = surfaceRequest(t, f.server, "/api/chats/"+id+"/messages", f.userID, nil)
	require.Contains(t, wire, "mensa.pdf")
	require.Contains(t, wire, "From the topic [1]")
	question["forwardedProps"] = map[string]any{"kbId": uuid.NewString()}
	resp, wire = surfaceRequest(t, f.server, route, f.userID, question)
	require.Equal(t, 409, resp.StatusCode, wire)
	require.Contains(t, wire, "thread_kb_mismatch")
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM chat_turns WHERE chat_id=$1", id))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM usage_events WHERE user_id=$1", f.userID))
	// Omission inherits the topic. No evidence must abstain, including for an
	// owner for whom the KB chat normally offers write actions.
	question["forwardedProps"] = map[string]any{"language": "en"}
	resp, wire = surfaceRequest(t, f.server, route, f.userID, question)
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "I found nothing")
	require.NotContains(t, wire, "pick_library_file")
	require.EqualValues(t, 2, searches.Load())
	require.Equal(t, usage("chats"), chatsBefore+1)
	turnID := resp.Header.Get("X-Chat-Turn-Id")
	_, err = f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE user_id=$1 AND kb_id=$2", f.userID, f.kbID)
	require.NoError(t, err)
	resp, wire = surfaceRequest(t, f.server, route, f.userID, question)
	require.Equal(t, 403, resp.StatusCode, wire)
	for _, suffix := range []string{"", "/context", "/messages", "/turns", "/turns?turnId=" + turnID, "/turns/" + turnID + "/stream"} {
		resp, wire = surfaceRequest(t, f.server, "/api/chats/"+id+suffix, f.userID, nil)
		require.Equal(t, http.StatusForbidden, resp.StatusCode, suffix)
		require.NotContains(t, wire, "From the topic")
	}
	resp, wire = surfaceRequest(t, f.server, list, f.userID, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.JSONEq(t, "[]", wire)
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+id+"/context/compact", f.userID, map[string]any{})
	require.Equal(t, http.StatusForbidden, resp.StatusCode, wire)
	require.Contains(t, wire, "forbidden")
	_, err = chatturn.ReadHistoryEvent(t.Context(), f.pool, f.userID, id)
	require.ErrorIs(t, err, chatturn.ErrNotFound)
}

func TestIndependentAgentResume(t *testing.T) {
	// Only the owner can consume a real, stored interrupt; resumption keeps
	// the original question and the resource without a second usage charge.
	f := newAsyncAgentFixture(t, nil, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["web_search_enabled"], cfg["google_search_api_key"], cfg["google_search_cx"] = "true", "test", "test"
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(mcp.Tool{Name: "web_search", Description: "search", InputSchema: json.RawMessage(`{"type":"object"}`),
			Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) { return mcp.ToolResult{}, nil })})
		d.prepare = func(context.Context, ChatContextParams) (*ChatContext, error) { return &ChatContext{}, nil }
	})
	const route = "/api/agents/atlas/agui/chat"
	input := agentUserMsg("", "Search the topic")
	input["forwardedProps"] = map[string]any{"kbId": f.kbID}
	first, wire := surfaceRequest(t, f.server, route, f.userID, input)
	require.Equal(t, 200, first.StatusCode, wire)
	require.Contains(t, wire, `"type":"interrupt"`)
	require.NotContains(t, wire, "library_add_to_kb")
	f.chatID = first.Header.Get("X-Chat-Id")
	paused := f.snapshots(t, f.server)[0]
	require.True(t, paused.ApprovalPending)
	state := paused.StateSnapshot.Snapshot.(map[string]any)
	interrupt := state["interrupts"].([]any)[0].(map[string]any)
	resume := map[string]any{"threadId": f.chatID, "resume": []any{map[string]any{"interruptId": interrupt["id"], "status": "cancelled"}}}
	denied, wire := surfaceRequest(t, f.server, route, agentChatUser(t, f.pool), resume)
	require.Equal(t, 404, denied.StatusCode, wire)
	resumed, wire := surfaceRequest(t, f.server, route, f.userID, resume)
	require.Equal(t, 200, resumed.StatusCode, wire)
	require.Contains(t, wire, `"parentRunId":"`+state["runId"].(string)+`"`)
	require.Contains(t, wire, `"type":"success"`)
	turns := f.snapshots(t, f.server)
	require.Len(t, turns, 2)
	require.Equal(t, turns[0].QuestionMessageID, paused.QuestionMessageID)
	require.False(t, turns[1].ApprovalPending)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM usage_events WHERE user_id=$1", f.userID))
}

func TestIndependentAgentRevocationDuringRetrieval(t *testing.T) {
	for _, first := range []bool{true, false} {
		name := "follow-up search"
		if first {
			name = "initial search"
		}
		t.Run(name, func(t *testing.T) {
			var searches, models atomic.Int32
			provider := &asyncAgentProvider{}
			f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
				d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
				prepare := d.prepare
				d.prepare = func(ctx context.Context, p ChatContextParams) (*ChatContext, error) {
					searches.Add(1)
					return prepare(ctx, p)
				}
				build := d.modelFor
				d.modelFor = func(ctx context.Context, modelKB string) (*adkbridge.Model, error) {
					kbID := kbaccess.AccessFromContext(ctx).KB.ID
					userID := auth.UserFromContext(ctx).ID
					revoke := func(ctx context.Context) error {
						_, err := d.Store.pool.Exec(ctx, "DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2", kbID, userID)
						return err
					}
					if first {
						if err := revoke(ctx); err != nil {
							return nil, err
						}
					}
					provider.stream = func(ctx context.Context, _ ai.ChatRequest) (<-chan ai.StreamChunk, error) {
						if err := ctx.Err(); err != nil {
							return nil, err
						}
						if models.Add(1) != 1 {
							return nil, errors.New("unexpected model round trip")
						}
						if err := revoke(ctx); err != nil {
							return nil, err
						}
						ch := make(chan ai.StreamChunk, 1)
						ch <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{
							{ID: "fresh", Name: "kb_search", Type: "function", Arguments: `{"query":"fresh chunks"}`},
						}}
						close(ch)
						return ch, nil
					}
					return build(ctx, modelKB)
				}
			})
			question := agentUserMsg("", "Search for a source")
			question["forwardedProps"] = map[string]any{"kbId": f.kbID}
			resp, _ := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, question)
			// Revocation can also close the HTTP attachment. The durable state
			// distinguishes an intentional access stop from a generic tool error.
			var turnID string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id::text FROM chat_turns WHERE user_id=$1", f.userID).Scan(&turnID))
			require.Eventually(t, func() bool {
				return f.count(t, "SELECT count(*) FROM chat_turns WHERE id=$1 AND status='stopped'", turnID) == 1
			}, 5*time.Second, 25*time.Millisecond, "HTTP %d", resp.StatusCode)
			want := int32(1)
			if first {
				want = 0
			}
			require.Equal(t, want, searches.Load())
			require.Equal(t, want, models.Load())
		})
	}
}

// A topic taken offline is read-only for a reader who joined it themselves
// (kbaccess.StagedReadOnly): the chat stays readable and deletable, nothing is
// sent into it, and a running turn no longer searches the topic. Explicit
// members and system admins go on, and so does the reader once it is released.
func TestIndependentAgentOfflineTopic(t *testing.T) {
	var mu sync.Mutex
	var prompts []string // the answer model's system prompt, one per call
	var found string     // what its last tool call returned
	var sent string      // everything its last request carried
	var search func()    // runs before the model calls kb_search; nil = it answers
	provider := &asyncAgentProvider{stream: func(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, req.Messages[0].Content)
		var all strings.Builder
		for _, m := range req.Messages {
			all.WriteString(m.Content + "\n")
		}
		sent = all.String()
		out := make(chan ai.StreamChunk, 1)
		if last := req.Messages[len(req.Messages)-1]; last.Role == "tool" {
			found = last.Content
		} else if search != nil {
			search()
			out <- ai.StreamChunk{FinishReason: "tool_calls", Done: true, ToolCallDeltas: []ai.ToolCallDelta{{ID: "call-1", Name: "kb_search", Arguments: `{"query":"more"}`}}}
			close(out)
			return out, nil
		}
		out <- ai.StreamChunk{Content: "An answer."}
		close(out)
		return out, nil
	}}
	lastPrompt := func() string {
		mu.Lock()
		defer mu.Unlock()
		require.NotEmpty(t, prompts)
		return prompts[len(prompts)-1]
	}
	f := newAsyncAgentFixture(t, provider, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: `{"summary":"Summary."}`}, nil
		}
	})
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	const route = "/api/agents/atlas/agui/chat"
	reader := agentChatUser(t, f.pool)
	exec("UPDATE knowledge_bases SET visibility='public', is_published=true WHERE id=$1", f.kbID)
	exec("INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES ($1, $2, 'view', true)", f.kbID, reader)
	question := agentUserMsg("", "What's in the topic?")
	question["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, wire := surfaceRequest(t, f.server, route, reader, question)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	id := resp.Header.Get("X-Chat-Id")
	require.NotContains(t, lastPrompt(), topicUpdatedInstruction)
	next := agentUserMsg(id, "And now?")
	mayUse := func(want bool) {
		t.Helper()
		ok, err := f.messages.canSearchAgentKB(t.Context(), reader, f.kbID)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	mayUse(true)

	exec("UPDATE knowledge_bases SET is_published=false WHERE id=$1", f.kbID)
	mayUse(false)
	// The chat stays usable without the topic: no search, and the agent is told.
	for name, body := range map[string]map[string]any{"follow-up": next, "new chat": question} {
		resp, wire = surfaceRequest(t, f.server, route, reader, body)
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s: %s", name, wire)
		require.Contains(t, wire, "An answer.", name)
		require.Contains(t, lastPrompt(), topicWithdrawnInstruction, name)
		require.False(t, strings.HasPrefix(lastPrompt(), "SYSTEM"), "%s: the floor retrieval's prompt", name)
	}
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+id+"/branch", reader, map[string]any{})
	require.Equal(t, http.StatusCreated, resp.StatusCode, wire)
	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+id+"/context/compact", reader, map[string]any{})
	require.NotContains(t, wire, kbaccess.NotPublishedReadOnlyCode)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)

	// Withdrawn while the agent works: its next search says so, the turn goes on.
	exec("UPDATE knowledge_bases SET is_published=true WHERE id=$1", f.kbID)
	mu.Lock()
	search = func() { exec("UPDATE knowledge_bases SET is_published=false WHERE id=$1", f.kbID) }
	mu.Unlock()
	resp, wire = surfaceRequest(t, f.server, route, reader, question)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "An answer.")
	mu.Lock()
	require.Contains(t, found, agentTopicWithdrawnText)
	// What the floor found before goes too: the prompt and the request.
	require.NotContains(t, sent, agentChunk[0].Content)
	search = nil
	mu.Unlock()
	require.Contains(t, lastPrompt(), topicWithdrawnInstruction)
	require.False(t, strings.HasPrefix(lastPrompt(), "SYSTEM"), "the floor retrieval's prompt")

	// A system admin, then an explicit member: both use it while it is offline.
	exec("UPDATE users SET role='admin' WHERE id=$1", reader)
	mayUse(true)
	exec("UPDATE users SET role='user' WHERE id=$1", reader)
	exec("UPDATE kb_members SET joined_public=false WHERE kb_id=$1 AND user_id=$2", f.kbID, reader)
	mayUse(true)
	exec("UPDATE kb_members SET joined_public=true WHERE kb_id=$1 AND user_id=$2", f.kbID, reader)

	exec("UPDATE knowledge_bases SET is_published=true WHERE id=$1", f.kbID)
	resp, wire = surfaceRequest(t, f.server, route, reader, next)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, lastPrompt(), topicUpdatedInstruction, "the history has an answer from before the release")
	resp, wire = surfaceRequest(t, f.server, route, reader, question)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.NotContains(t, lastPrompt(), topicUpdatedInstruction, "a chat begun after the release has nothing outdated")

	// Left (kbaccess.RequiresJoin): the chat goes on, the topic is neither
	// searched nor cited, and the agent is told to recommend joining it.
	exec("DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2", f.kbID, reader)
	mayUse(false)
	resp, wire = surfaceRequest(t, f.server, route, reader, next)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "An answer.")
	require.Contains(t, lastPrompt(), topicNotJoinedInstruction)
	require.False(t, strings.HasPrefix(lastPrompt(), "SYSTEM"), "the floor retrieval's prompt")
	require.NotContains(t, wire, agentChunk[0].Content)
}
