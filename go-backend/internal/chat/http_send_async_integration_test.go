//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatattach"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/redisclient"
	"github.com/justrag/go-backend/internal/users"
	"github.com/justrag/go-backend/internal/vector"
)

type asyncChatFixture struct {
	pool         *pgxpool.Pool
	messages     *PGStore
	chatID, kbID string
	userID       string
	chunkID      string
	relay        *chatturn.Relay
	redis        *redis.Client
	redisServer  *miniredis.Miniredis
	authMW       *auth.Middleware
	bearer       string
}

func newAsyncChatFixture(t *testing.T) asyncChatFixture {
	t.Helper()
	pool := conflictTestPool(t)
	chatID := seedChat(t, pool, "async-"+uuid.NewString())
	messages := NewStore(pool)
	row, err := messages.GetChatByID(t.Context(), chatID)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner')`, row.KbID, row.UserID)
	require.NoError(t, err)
	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { require.NoError(t, redisClient.Close()) })
	return asyncChatFixture{
		pool: pool, messages: messages, chatID: chatID, kbID: row.KbID, userID: row.UserID,
		chunkID: uuid.NewString(), relay: chatturn.NewRelay(redisClient), redis: redisClient, redisServer: redisServer,
	}
}

func (f asyncChatFixture) searcher() vector.Searcher {
	source := vector.SearchChunk{ID: f.chunkID, FileID: f.kbID, FileName: "async.md", Content: "Test context", Grade: ai.GradeRelevant}
	return wiringSearcher{byQuery: map[string][]vector.SearchChunk{"hello": {source}, "Section A": {source}}}
}

func (f asyncChatFixture) server(t *testing.T, model *ai.ConfigResolver, searcher vector.Searcher, values map[string]*string, opts ...HandlerOption) *httptest.Server {
	t.Helper()
	reader := &fakeSiteConfigReader{values: values}
	kb := kbaccess.NewStore(f.pool)
	store := chatturn.NewStore(f.pool, f.messages, nil)
	traceID := trace.TraceID(uuid.New())
	base := trace.ContextWithSpanContext(t.Context(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: trace.SpanID{1},
	}))
	runner := chatturn.NewRunner(base, store, f.relay, reader)
	replayRunner := chatturn.NewRunner(base, store, f.relay, reader)
	postReader := chatturn.NewHandler(store, f.relay, runner, kb, f.authMW, StripCitationMarkers)
	replayReader := chatturn.NewHandler(store, f.relay, replayRunner, kb, f.authMW, StripCitationMarkers)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		require.NoError(t, runner.Shutdown(ctx))
	})
	opts = append(opts, WithSiteConfigReader(reader), WithKBAccess(kb), WithAsyncTurns(runner, postReader, f.messages))
	h := NewHandler(f.messages, model, searcher, opts...)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/kb/{id}/chat", h.SendMessage)
	mux.HandleFunc("GET /api/chats/{id}/messages", h.GetMessages)
	mux.HandleFunc("GET /api/chats/{id}/turns", replayReader.List)
	mux.HandleFunc("GET /api/chats/{id}/turns/{turnId}/stream", replayReader.Stream)
	mux.HandleFunc("POST /api/chats/{id}/turns/{turnId}/cancel", postReader.Cancel)
	var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if f.authMW == nil {
			ctx = auth.WithUser(ctx, &auth.Claims{ID: f.userID, Role: "user"})
		}
		if r.Header.Get(kbaccess.PreviewRoleHeader) != "" {
			r = withKBAccess(r.WithContext(ctx), f.kbID, kbaccess.RoleOwner, kbaccess.SourcePermissions{})
			access := kbaccess.AccessFromContext(r.Context()).WithPreview(kbaccess.RoleView)
			ctx = kbaccess.WithAccess(ctx, access)
		}
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
	if f.authMW != nil {
		handler = f.authMW.Authenticate(handler)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	srv.Client().Timeout = 12 * time.Second
	return srv
}

func (f asyncChatFixture) send(t *testing.T, srv *httptest.Server, body sendMessageRequest, key string, preview bool) *http.Response {
	t.Helper()
	return f.sendWithQuery(t, srv, body, key, preview, "")
}

func (f asyncChatFixture) sendWithQuery(t *testing.T, srv *httptest.Server, body sendMessageRequest, key string, preview bool, query string) *http.Response {
	t.Helper()
	payload, err := json.Marshal(body)
	require.NoError(t, err)
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/api/kb/"+f.kbID+"/chat?stream=true"+query, strings.NewReader(string(payload)))
	require.NoError(t, err)
	if f.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+f.bearer)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", strconv.Quote(key))
	}
	if preview {
		r.Header.Set(kbaccess.PreviewRoleHeader, kbaccess.RoleView)
	}
	resp, err := srv.Client().Do(r)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func readAsyncHTTP(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(body)
}

// stopQueuedTurn checks that an over-limit send was admitted as a queued
// turn, stops it before it can start, and waits for the stopped settlement.
func stopQueuedTurn(t *testing.T, pool *pgxpool.Pool, resp *http.Response) {
	t.Helper()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	turnID := resp.Header.Get("X-Chat-Turn-Id")
	var queued bool
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT queued FROM chat_turns WHERE id = $1`, turnID).Scan(&queued))
	require.True(t, queued)
	require.Equal(t, "true", resp.Header.Get("X-Chat-Turn-Queued"))
	_, err := pool.Exec(t.Context(), `UPDATE chat_turns SET cancel_requested_at = clock_timestamp() WHERE id = $1`, turnID)
	require.NoError(t, err)
	wire := readAsyncHTTP(t, resp)
	if strings.Contains(wire, "event: admitted") {
		// The chat wire announces the queue and never a start that did not happen.
		require.Contains(t, wire, "event: queued\ndata: {\"queued\":true}")
		require.NotContains(t, wire, `{"queued":false}`)
	} else {
		// AG-UI clients reject any event before RUN_STARTED.
		require.NotContains(t, wire, "event: queued")
	}
	var status string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT status FROM chat_turns WHERE id = $1`, turnID).Scan(&status))
	require.Equal(t, "stopped", status)
}

func (f asyncChatFixture) snapshots(t *testing.T, srv *httptest.Server) []chatturn.Snapshot {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + "/api/chats/" + f.chatID + "/turns")
	require.NoError(t, err)
	raw := readAsyncHTTP(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, raw)
	var snapshots []chatturn.Snapshot
	require.NoError(t, json.Unmarshal([]byte(raw), &snapshots))
	return snapshots
}

func (f asyncChatFixture) streamURL(srv *httptest.Server, id string) string {
	return srv.URL + "/api/chats/" + f.chatID + "/turns/" + id + "/stream"
}

func asyncSettings() map[string]*string {
	return map[string]*string{
		"chat_async_turns_enabled":          strPtr("true"),
		"chat_sse_early_open_enabled":       strPtr("true"),
		"chat_turn_max_concurrent_per_user": strPtr("1"),
		"citation_validation_enabled":       strPtr("false"),
		"factcheck_in_chat":                 strPtr("false"),
	}
}

func modelToken(w http.ResponseWriter, content, reasoning string) {
	frame, _ := json.Marshal(map[string]any{"choices": []any{
		map[string]any{"index": 0, "delta": map[string]string{"content": content, "reasoning_content": reasoning}},
	}})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", frame)
	w.(http.Flusher).Flush()
}

func modelReply(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
		map[string]any{"message": map[string]string{"content": content}},
	}})
}

func TestAsyncKBChatDisconnectRetryAndResume(t *testing.T) {
	t.Parallel()
	// Two HTTP readers share Redis and PostgreSQL. The test pauses both
	// generation and follow-ups to observe the two durable commits.
	f := newAsyncChatFixture(t)
	releaseAnswer, releasePost := make(chan struct{}), make(chan struct{})
	postStarted := make(chan struct{}, 1)
	var generations atomic.Int32
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			select {
			case postStarted <- struct{}{}:
			default:
			}
			select {
			case <-releasePost:
				modelReply(w, `["Can you explain more?"]`)
			case <-r.Context().Done():
			}
			return
		}
		generations.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Starting ", "Thought")
		select {
		case <-releaseAnswer:
			modelToken(w, "done [1].", "")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		case <-r.Context().Done():
		}
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	body := sendMessageRequest{Message: "hello", ChatID: f.chatID, ReasoningEnabled: true}
	first := f.send(t, srv, body, "first", false)
	require.Equal(t, http.StatusOK, first.StatusCode)
	id := first.Header.Get("X-Chat-Turn-Id")
	require.NoError(t, uuid.Validate(id))
	require.NoError(t, first.Body.Close())

	retry := f.send(t, srv, body, "first", false)
	require.Equal(t, id, retry.Header.Get("X-Chat-Turn-Id"))
	require.NoError(t, retry.Body.Close())
	busy := f.send(t, srv, body, "second", false)
	require.Equal(t, http.StatusConflict, busy.StatusCode)
	require.JSONEq(t, `{"error":"a turn is already running in this chat","code":"chat_turn_busy","runningTurnId":"`+id+`"}`, readAsyncHTTP(t, busy))
	// Over the user's limit the send queues instead of being refused.
	stopQueuedTurn(t, f.pool, f.send(t, srv, sendMessageRequest{Message: "new chat"}, "third", false))
	var chats, usageCount int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM chats WHERE user_id = $1), (SELECT count(*) FROM usage_events WHERE user_id = $1)`,
		f.userID).Scan(&chats, &usageCount))
	require.Equal(t, 2, chats)
	require.Equal(t, 2, usageCount)
	invalid := f.send(t, srv, sendMessageRequest{
		Message: "hello", ChatID: f.chatID, RegenerateOfMessageID: uuid.NewString(),
	}, "invalid", false)
	require.Equal(t, http.StatusBadRequest, invalid.StatusCode)
	require.Contains(t, readAsyncHTTP(t, invalid), "cannot regenerate")

	require.Eventually(t, func() bool {
		rows := f.snapshots(t, srv)
		return len(rows) == 1 && rows[0].Status == chatturn.Running && rows[0].Content == "Starting " && rows[0].Cursor > 0
	}, 5*time.Second, 75*time.Millisecond)
	close(releaseAnswer)
	select {
	case <-postStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("post-response model never started")
	}

	committed := f.snapshots(t, srv)[0]
	require.Equal(t, chatturn.Finished, committed.Status)
	require.True(t, committed.PostResponsePending)
	require.Equal(t, "Starting done [1].", committed.Content)
	require.Equal(t, chatturn.RAG, committed.Kind)
	require.Equal(t, 300*time.Second, committed.DeadlineAt.Sub(committed.StartedAt))
	dbRows, err := f.messages.GetChatMessages(t.Context(), f.chatID)
	require.NoError(t, err)
	require.Len(t, dbRows, 2)
	require.Equal(t, committed.AnswerMessageID, dbRows[1].ID)
	require.Equal(t, "Thought", *dbRows[1].Reasoning)
	require.NotNil(t, dbRows[1].TraceID)
	require.NotEmpty(t, dbRows[1].Trajectory)
	require.Len(t, dbRows[1].DecodedSources(), 1)
	var position int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT position FROM message_chunks WHERE message_id = $1 AND chunk_id = $2`,
		committed.AnswerMessageID, f.chunkID).Scan(&position))
	require.Equal(t, 1, position)

	reattach, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.streamURL(srv, id), nil)
	require.NoError(t, err)
	reattach.Header.Set("Last-Event-ID", strconv.FormatInt(committed.Cursor, 10))
	resumed, err := srv.Client().Do(reattach)
	require.NoError(t, err)
	close(releasePost)
	frames := readAsyncHTTP(t, resumed)
	require.Contains(t, frames, `"aiMessageId":"`+committed.AnswerMessageID+`"`)
	require.Contains(t, frames, `"followUpQuestions":["Can you explain more?"]`)
	require.NotContains(t, frames, "Starting")
	require.Contains(t, frames, "event: terminal")
	require.True(t, strings.HasSuffix(frames, "data: [DONE]\n\n"))
	retryFinished := f.send(t, srv, body, "first", false)
	require.Equal(t, id, retryFinished.Header.Get("X-Chat-Turn-Id"))
	require.Contains(t, readAsyncHTTP(t, retryFinished), "Can you explain more?")
	require.EqualValues(t, 1, generations.Load())
	final := f.snapshots(t, srv)[0]
	require.False(t, final.PostResponsePending)
	require.Greater(t, final.Cursor, committed.Cursor)
}

func TestAsyncKBChatCancelAndRegenerate(t *testing.T) {
	t.Parallel()
	f := newAsyncChatFixture(t)
	answerSent := make(chan struct{}, 1)
	var calls atomic.Int32
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			modelReply(w, "[]")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			modelToken(w, "This answer stopped.", "")
			answerSent <- struct{}{}
			<-r.Context().Done()
			return
		}
		modelToken(w, "The regenerated answer.", "")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	send := f.send(t, srv, sendMessageRequest{Message: "hello", ChatID: f.chatID}, "stop", false)
	id := send.Header.Get("X-Chat-Turn-Id")
	select {
	case <-answerSent:
	case <-time.After(5 * time.Second):
		t.Fatal("provider never wrote partial text")
	}
	require.Eventually(t, func() bool {
		return f.snapshots(t, srv)[0].Content == "This answer stopped."
	}, 5*time.Second, 75*time.Millisecond)
	cancelURL := strings.TrimSuffix(f.streamURL(srv, id), "stream") + "cancel"
	cancelled, err := srv.Client().Post(cancelURL, "application/json", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, cancelled.StatusCode)
	require.Contains(t, readAsyncHTTP(t, cancelled), "cancelRequestedAt")
	stoppedWire := readAsyncHTTP(t, send)
	require.Contains(t, stoppedWire, `"status":"stopped"`)
	require.NotContains(t, stoppedWire, `"aiMessageId"`)
	stopped := f.snapshots(t, srv)[0]
	require.Equal(t, chatturn.Stopped, stopped.Status)

	regenerate := f.send(t, srv, sendMessageRequest{
		Message: "the stored question wins", ChatID: f.chatID, RegenerateOfMessageID: stopped.AnswerMessageID,
	}, "regen", false)
	require.Contains(t, readAsyncHTTP(t, regenerate), "The regenerated answer.")
	turns := f.snapshots(t, srv)
	require.Len(t, turns, 2)
	require.Equal(t, stopped.QuestionMessageID, turns[0].QuestionMessageID)
	require.NotEqual(t, stopped.AnswerMessageID, turns[0].AnswerMessageID)
	require.Equal(t, chatturn.Finished, turns[0].Status)
	resp, err := srv.Client().Get(srv.URL + "/api/chats/" + f.chatID + "/messages")
	require.NoError(t, err)
	var rows []MessageRow
	require.NoError(t, json.Unmarshal([]byte(readAsyncHTTP(t, resp)), &rows))
	require.Len(t, rows, 3)
	require.Equal(t, "hello", rows[0].Content)
	require.Equal(t, "stopped", *rows[1].TurnStatus)
	require.Equal(t, "finished", *rows[2].TurnStatus)
	require.Equal(t, stoppedHistoryMarker+"This answer stopped.", answerHistoryFromMessages(rows[:2], 4, 500)[1].Content)

	// A failed answer is retried in place: the new one replaces it.
	_, err = f.pool.Exec(t.Context(), `WITH t AS (UPDATE chat_turns SET status='failed', reason='error' WHERE answer_message_id=$1)
		UPDATE messages SET turn_status='failed' WHERE id=$1`, rows[2].ID)
	require.NoError(t, err)
	retry := f.send(t, srv, sendMessageRequest{Message: "x", ChatID: f.chatID, RegenerateOfMessageID: rows[2].ID}, "retry", false)
	require.Contains(t, readAsyncHTTP(t, retry), "The regenerated answer.")
	resp, err = srv.Client().Get(srv.URL + "/api/chats/" + f.chatID + "/messages")
	require.NoError(t, err)
	var after []MessageRow
	require.NoError(t, json.Unmarshal([]byte(readAsyncHTTP(t, resp)), &after))
	require.Len(t, after, 3)
	require.Equal(t, rows[1].ID, after[1].ID)
	require.NotEqual(t, rows[2].ID, after[2].ID)
	require.Equal(t, "finished", *after[2].TurnStatus)
}

func TestAsyncKBChatExecutionScenarios(t *testing.T) {
	t.Parallel()
	// Oracle: every detached dispatch reaches its expected stage, settles
	// with the correct budget, and sends the terminal controls.
	for _, tc := range []struct {
		name, marker string
		kind         chatturn.Kind
	}{
		{name: "standard", marker: `"reasoning":"Thought"`, kind: chatturn.RAG},
		{name: "buffered", marker: `"reasoning":"Thought"`, kind: chatturn.RAG},
		{name: "transform", marker: `"decision":"transform_followup"`, kind: chatturn.RAG},
		{name: "fallback", marker: `"decision":"fallthrough"`, kind: chatturn.Agent},
		{name: "comparison", marker: `"comparisonFindings"`, kind: chatturn.Agent},
		{name: "abstention", marker: `"decision":"insufficient_context"`, kind: chatturn.RAG},
		{name: "guard", marker: `"stage":"answer_degenerate_guard"`, kind: chatturn.RAG},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAsyncChatFixture(t)
			settings := asyncSettings()
			request := sendMessageRequest{Message: "hello", Language: "en", ReasoningEnabled: true}
			var opts []HandlerOption
			switch tc.name {
			case "buffered":
				settings["chat_sse_early_open_enabled"] = strPtr("false")
			case "transform":
				previous, err := f.messages.AddMessage(t.Context(), AddMessageParams{
					ChatID: f.chatID, Role: "ai", Content: "A previous answer about dates.",
				})
				require.NoError(t, err)
				request = sendMessageRequest{ChatID: f.chatID, ParentMessageID: previous.ID, Message: "Can you make that a table?", Language: "en"}
			case "fallback":
				settings["chat_orchestrator_policy"] = strPtr(forceSupervisorPolicy)
				settings["chat_compare_enabled"] = strPtr("true")
				// Comparison dispatch wins, but its attachment has expired.
				// The standard executor must still answer the question.
				request.AttachmentID, request.ComparisonModes = uuid.NewString(), []string{"contradiction"}
				opts = append(opts, WithAttachmentStore(chatattach.NewInMemoryStore(time.Hour)))
			case "comparison":
				settings["chat_compare_enabled"] = strPtr("true")
				attachments := chatattach.NewInMemoryStore(time.Hour)
				id, err := attachments.Put(t.Context(), chatattach.Attachment{
					UserID: f.userID, KbID: f.kbID, Sections: []string{"Section A"},
				})
				require.NoError(t, err)
				request.AttachmentID, request.ComparisonModes = id, []string{"contradiction"}
				opts = append(opts, WithAttachmentStore(attachments))
			case "abstention":
				settings["chat_sufficient_context_enabled"] = strPtr("true")
			case "guard":
				settings["chat_answer_degenerate_run_limit"] = strPtr("50")
			}
			model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Stream   bool
					Messages []struct{ Role, Content string }
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if !req.Stream {
					content := `{"findings":[]}`
					if tc.name == "abstention" {
						content = `{"sufficient":false}`
					}
					modelReply(w, content)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.name == "abstention" && strings.Contains(req.Messages[0].Content, prompts.ChatAbstainNotice("en")) {
					modelToken(w, "Insufficient information.", "Thought")
				} else {
					modelToken(w, "Cited answer [1]. ", "Thought")
				}
				if tc.name == "guard" {
					modelToken(w, strings.Repeat("_", 60), "")
				}
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			})
			newServer := f.server(t, model, f.searcher(), settings, opts...)
			detached := f.send(t, newServer, request, "", false)
			id := detached.Header.Get("X-Chat-Turn-Id")
			require.NoError(t, uuid.Validate(id))
			detachedWire := readAsyncHTTP(t, detached)
			require.Contains(t, detachedWire, tc.marker)
			require.Contains(t, detachedWire, `"id":"`+id+`","status":"running"`)
			require.Less(t, strings.Index(detachedWire, `"turn":`), strings.Index(detachedWire, `"content":`))
			require.Contains(t, detachedWire, `"status":"finished"`)
			require.True(t, strings.HasSuffix(detachedWire, "data: [DONE]\n\n"))
			var kind chatturn.Kind
			var seconds float64
			require.NoError(t, f.pool.QueryRow(t.Context(),
				`SELECT kind, EXTRACT(EPOCH FROM deadline_at - started_at)::float8 FROM chat_turns WHERE id = $1`, id).Scan(&kind, &seconds))
			require.Equal(t, tc.kind, kind)
			if kind == chatturn.Agent {
				require.Equal(t, 1200.0, seconds)
			} else {
				require.Equal(t, 300.0, seconds)
			}
		})
	}
}

func TestAsyncKBChatPreviewProjection(t *testing.T) {
	t.Parallel()
	f := newAsyncChatFixture(t)
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			modelReply(w, "[]")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Visible [", "Reason [")
		modelToken(w, "1].", "1].")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	post := f.send(t, srv, sendMessageRequest{Message: "hello", ReasoningEnabled: true}, "preview", true)
	id := post.Header.Get("X-Chat-Turn-Id")
	require.NoError(t, uuid.Validate(id))
	postWire := readAsyncHTTP(t, post)
	require.NotContains(t, postWire, "async.md")
	require.NotContains(t, postWire, "[1]")
	require.Contains(t, postWire, `"sources":[]`)
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT chat_id::text FROM chat_turns WHERE id = $1`, id).Scan(&f.chatID))
	replay, err := srv.Client().Get(f.streamURL(srv, id))
	require.NoError(t, err)
	// The stored preview role still applies when the GET has no header.
	opening, replayed, found := strings.Cut(postWire, "\n\nid: 1\n")
	require.True(t, found)
	require.Contains(t, opening, "event: admitted")
	require.Equal(t, "id: 1\n"+replayed, readAsyncHTTP(t, replay))
	require.Equal(t, StripCitationMarkers("Visible [1]."), f.snapshots(t, srv)[0].Content)
}

func TestAsyncKBChatFailedTextIsVisibleAndExcluded(t *testing.T) {
	f := newAsyncChatFixture(t)
	model := multipassTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Partial failed text.", "")
		panic(http.ErrAbortHandler)
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	post := f.send(t, srv, sendMessageRequest{Message: "hello", ChatID: f.chatID}, "fail", false)
	require.Contains(t, readAsyncHTTP(t, post), `"status":"failed"`)
	resp, err := srv.Client().Get(srv.URL + "/api/chats/" + f.chatID + "/messages")
	require.NoError(t, err)
	var rows []MessageRow
	require.NoError(t, json.Unmarshal([]byte(readAsyncHTTP(t, resp)), &rows))
	require.Len(t, rows, 2)
	require.Equal(t, "failed", *rows[1].TurnStatus)
	require.Equal(t, "error", *rows[1].TurnReason)
	require.Equal(t, "Partial failed text.", rows[1].Content)
	history := answerHistoryFromMessages(rows, 1, 500)
	require.Len(t, history, 1)
	require.Equal(t, "hello", history[0].Content)
}

func TestAsyncKBRevocationClosesStreamStopsTurnAndRedactsHistory(t *testing.T) {
	t.Parallel()
	// Turn routes require current view access. The owner's message history
	// uses development's read-time redaction and retains the stopped answer.
	f := newAsyncChatFixture(t)
	const partial = "Partial answer from the topic [1]."
	providerStopped := make(chan struct{}, 1)
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, partial, "")
		<-r.Context().Done()
		providerStopped <- struct{}{}
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	resp := f.send(t, srv, sendMessageRequest{ChatID: f.chatID, Message: "hello"}, "", false)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	id := resp.Header.Get("X-Chat-Turn-Id")
	require.NotEmpty(t, id)
	historyURL := srv.URL + "/api/chats/" + f.chatID + "/messages"
	require.Eventually(t, func() bool {
		history, err := srv.Client().Get(historyURL)
		if err != nil {
			return false
		}
		wire := readAsyncHTTP(t, history)
		return history.StatusCode == http.StatusOK && strings.Contains(wire, partial)
	}, 5*time.Second, 20*time.Millisecond)

	_, err := f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
	require.NoError(t, err)
	require.NotContains(t, readAsyncHTTP(t, resp), "[DONE]")
	replay, err := srv.Client().Get(f.streamURL(srv, id))
	require.NoError(t, err)
	wire := readAsyncHTTP(t, replay)
	require.Equal(t, http.StatusForbidden, replay.StatusCode, wire)
	require.NotContains(t, wire, partial)

	select {
	case <-providerStopped:
	case <-time.After(5 * time.Second):
		t.Fatal("provider request did not stop after access was revoked")
	}
	require.Eventually(t, func() bool {
		var status chatturn.Status
		var cancelled bool
		err := f.pool.QueryRow(t.Context(), `SELECT status, cancel_requested_at IS NOT NULL
			FROM chat_turns WHERE id = $1`, id).Scan(&status, &cancelled)
		return err == nil && status == chatturn.Stopped && cancelled
	}, 5*time.Second, 20*time.Millisecond)

	stored, err := f.messages.GetChatMessages(t.Context(), f.chatID)
	require.NoError(t, err)
	require.Len(t, stored, 2)
	require.Equal(t, partial, stored[1].Content)
	RedactMessagesForReader(stored)
	history, err := srv.Client().Get(historyURL)
	require.NoError(t, err)
	wire = readAsyncHTTP(t, history)
	require.Equal(t, http.StatusOK, history.StatusCode, wire)
	var rows []MessageRow
	require.NoError(t, json.Unmarshal([]byte(wire), &rows))
	require.Len(t, rows, 2)
	require.Equal(t, "hello", rows[0].Content)
	require.Equal(t, "Partial answer from the topic.", rows[1].Content)
	require.Equal(t, stored[1].Content, rows[1].Content)
	require.NotNil(t, rows[1].TurnStatus)
	require.Equal(t, string(chatturn.Stopped), *rows[1].TurnStatus)
	require.Nil(t, rows[1].TurnReason)
}

func TestAsyncGuardReplayMatchesCheckpoint(t *testing.T) {
	t.Parallel()
	// Oracle: the split run streams a prefix of underscores before the
	// guard trips. Applying the numbered replacement must reconstruct the
	// snapshot byte for byte, for both source visibility projections.
	for _, preview := range []bool{false, true} {
		t.Run(fmt.Sprintf("preview=%t", preview), func(t *testing.T) {
			f := newAsyncChatFixture(t)
			settings := asyncSettings()
			settings["chat_answer_degenerate_run_limit"] = strPtr("50")
			model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				var req parityModelRequest
				if json.NewDecoder(r.Body).Decode(&req) != nil || !req.Stream {
					modelReply(w, "[]")
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				modelToken(w, "Answer [1]. ", "")
				modelToken(w, strings.Repeat("_", 27), "")
				modelToken(w, strings.Repeat("_", 31), "")
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			})
			srv := f.server(t, model, f.searcher(), settings)
			chatID := f.chatID
			if preview {
				chatID = ""
			}
			resp := f.send(t, srv, sendMessageRequest{ChatID: chatID, Message: "hello", Language: "en"}, "", preview)
			wire := readAsyncHTTP(t, resp)
			var answer, replayChat string
			replacements := 0
			for _, line := range strings.Split(wire, "\n") {
				if !strings.HasPrefix(line, "data: {") {
					continue
				}
				var frame struct {
					ChatID, Content string
					ReplaceText     *string
				}
				require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame))
				if frame.ChatID != "" {
					replayChat = frame.ChatID
				}
				if frame.ReplaceText != nil {
					require.Contains(t, answer, strings.Repeat("_", 27))
					answer = *frame.ReplaceText
					replacements++
				}
				answer += frame.Content
			}
			require.Equal(t, 1, replacements, wire)
			require.NotEmpty(t, replayChat)
			f.chatID = replayChat
			snapshot := f.snapshots(t, srv)[0]
			require.Equal(t, snapshot.Content, answer)
			require.NotContains(t, answer, "___")
			require.Equal(t, !preview, strings.Contains(answer, "[1]"))
		})
	}
}

func TestAsyncKBStreamClosesOnSystemRoleDemotion(t *testing.T) {
	t.Parallel()
	// Oracle: a warm stream authenticated as superadmin loses its session
	// at the permission poll after demotion, even without a Redis cutoff.
	f := newAsyncChatFixture(t)
	_, err := f.pool.Exec(t.Context(), "DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2", f.kbID, f.userID)
	require.NoError(t, err)
	var generation int64
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"UPDATE users SET role = 'superadmin' WHERE id = $1 RETURNING session_version", f.userID).Scan(&generation))
	cache := &redisclient.Client{Client: f.redis}
	blacklist := auth.NewBlacklist(cache.NewBlacklistAdapter(), false)
	blacklist.SetSessionVersions(auth.NewSessionVersions(users.NewStore(f.pool)))
	const secret = "async-test-secret-for-signed-session-token"
	f.authMW = auth.NewMiddleware(secret, blacklist)
	f.bearer, err = jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id": f.userID, "role": auth.RoleSuperAdmin, "jti": uuid.NewString(),
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		auth.ClaimSessionVersion: generation,
	}).SignedString([]byte(secret))
	require.NoError(t, err)

	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Started as superadmin. ", "")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	srv.Client().Timeout = 6 * time.Second
	resp := f.send(t, srv, sendMessageRequest{ChatID: f.chatID, Message: "hello"}, "", false)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_, err = adminusers.NewStore(f.pool).UpdateRole(t.Context(), f.userID, auth.RoleUser, f.userID, func(*adminusers.UserListRow) error { return nil })
	require.NoError(t, err)
	require.NotContains(t, readAsyncHTTP(t, resp), "[DONE]")
}

type fixedRouterCandidates []prompts.KBRouterCandidate

func (c fixedRouterCandidates) ListKBRouterCandidates(context.Context, string) ([]prompts.KBRouterCandidate, error) {
	return c, nil
}

func TestAsyncKBRetryAndCapsSkipPaidRouter(t *testing.T) {
	t.Parallel()
	// Oracle: exactly one paid classification for the admitted new chat.
	// An authorized retry returns its IDs, and both busy/full rejections
	// happen without another call even though auto-routing was requested.
	f := newAsyncChatFixture(t)
	settings := asyncSettings()
	settings["chat_kb_router_enabled"] = strPtr("true")
	var routerCalls atomic.Int32
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req parityModelRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			modelToken(w, "Generating", "")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if req.Messages[0].Content == prompts.KBRouterSystemPrompt() {
			routerCalls.Add(1)
			modelReply(w, "{\"matches\":[]}")
			return
		}
		modelReply(w, "[]")
	})
	srv := f.server(t, model, f.searcher(), settings, WithKBRouterCandidates(fixedRouterCandidates{{ID: f.kbID, Name: "A topic"}}))
	send := func(chatID, key string) *http.Response {
		return f.sendWithQuery(t, srv, sendMessageRequest{ChatID: chatID, Message: "hello"}, key, false, "&route=auto")
	}
	first := send("", "admit")
	require.Equal(t, http.StatusOK, first.StatusCode)
	id := first.Header.Get("X-Chat-Turn-Id")
	require.NoError(t, first.Body.Close())
	require.EqualValues(t, 1, routerCalls.Load())

	retry := send("", "admit")
	require.Equal(t, id, retry.Header.Get("X-Chat-Turn-Id"))
	require.NoError(t, retry.Body.Close())
	// Over the limit sends queue, each routed once; a full queue refuses
	// the next send before routing.
	for i := range chatturn.MaxQueuedPerUser {
		queued := send("", fmt.Sprintf("queued-%d", i))
		require.Equal(t, http.StatusOK, queued.StatusCode)
		require.NoError(t, queued.Body.Close())
	}
	routed := 1 + chatturn.MaxQueuedPerUser
	require.EqualValues(t, routed, routerCalls.Load())
	rejected := send("", "at-cap")
	require.Equal(t, http.StatusTooManyRequests, rejected.StatusCode, readAsyncHTTP(t, rejected))
	require.EqualValues(t, routed, routerCalls.Load())
	// Get the admitted chat from Postgres here so the paid-router oracle
	// is independent of the attachment's identity headers.
	var chatID string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT chat_id::text FROM chat_turns WHERE id = $1", id).Scan(&chatID))
	busy := send(chatID, "busy")
	require.Equal(t, http.StatusConflict, busy.StatusCode, readAsyncHTTP(t, busy))
	require.EqualValues(t, routed, routerCalls.Load())
}

func TestAsyncRefinementMetadataCommitsWithText(t *testing.T) {
	t.Parallel()
	// Oracle: a failed text write rolls back the post cursor, projection,
	// verification and late trajectory together. A successful write moves
	// all of them to the revised answer.
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%t", fail), func(t *testing.T) {
			f := newAsyncChatFixture(t)
			settings := asyncSettings()
			settings["chat_factuality_verifier_enabled"] = strPtr("true")
			settings["chat_factuality_verifier_always_run"] = strPtr("true")
			settings["chat_factuality_gate_enabled"] = strPtr("true")
			const original, revised = "Original unsupported claim [1].", "Corrected factual answer [1]."
			secondVerifier, release := make(chan struct{}), make(chan struct{})
			model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
				var req parityModelRequest
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if req.Stream {
					w.Header().Set("Content-Type", "text/event-stream")
					modelToken(w, original, "")
					_, _ = io.WriteString(w, "data: [DONE]\n\n")
					return
				}
				switch req.Messages[0].Content {
				case prompts.FactualityVerifierSystemPrompt("en"):
					if strings.Contains(req.Messages[1].Content, revised) {
						close(secondVerifier)
						select {
						case <-release:
							modelReply(w, "{\"flagged_claims\":[]}")
						case <-r.Context().Done():
						}
					} else {
						modelReply(w, "{\"flagged_claims\":[{\"claim_text\":\"Original unsupported claim\",\"reason\":\"unsupported\",\"cited_n\":1}]}")
					}
				case prompts.FactualityRefineSystemPrompt("en", prompts.RefineModeSurgical),
					prompts.FactualityRefineSystemPrompt("en", prompts.RefineModeHolistic):
					modelReply(w, revised)
				default:
					modelReply(w, "[]")
				}
			})
			srv := f.server(t, model, f.searcher(), settings)
			resp := f.send(t, srv, sendMessageRequest{ChatID: f.chatID, Message: "hello", Language: "en"}, "", false)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			select {
			case <-secondVerifier:
			case <-time.After(5 * time.Second):
				t.Fatal("refinement did not reach the second verifier")
			}
			before := f.snapshots(t, srv)[0]
			require.Equal(t, original, before.Content)
			require.True(t, before.PostResponsePending)

			if fail {
				// The sequence observes an attempted write even when its
				// transaction aborts, so this test can identify the exact
				// injected failure without waiting for the post window.
				suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
				seq, fn, trigger := "refine_seq_"+suffix, "refine_fn_"+suffix, "refine_trigger_"+suffix
				_, err := f.pool.Exec(t.Context(), fmt.Sprintf("CREATE SEQUENCE %s", seq))
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := f.pool.Exec(context.Background(), fmt.Sprintf("DROP SEQUENCE %s", seq))
					require.NoError(t, err)
				})
				_, err = f.pool.Exec(t.Context(), fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql
					AS $$ BEGIN PERFORM nextval('%s'); RAISE EXCEPTION 'injected post-response write failure'; END; $$`, fn, seq))
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := f.pool.Exec(context.Background(), fmt.Sprintf("DROP FUNCTION %s() CASCADE", fn))
					require.NoError(t, err)
				})
				_, err = f.pool.Exec(t.Context(), fmt.Sprintf(`CREATE TRIGGER %s BEFORE UPDATE OF content ON messages
					FOR EACH ROW WHEN (NEW.id = '%s' AND NEW.content = '%s') EXECUTE FUNCTION %s()`,
					trigger, before.AnswerMessageID, revised, fn))
				require.NoError(t, err)
				close(release)
				require.Eventually(t, func() bool {
					var attempted bool
					err := f.pool.QueryRow(t.Context(), "SELECT is_called FROM "+seq).Scan(&attempted)
					return err == nil && attempted
				}, 5*time.Second, 20*time.Millisecond)
			} else {
				close(release)
				require.Contains(t, readAsyncHTTP(t, resp), revised)
			}

			after := f.snapshots(t, srv)[0]
			rows, err := f.messages.GetChatMessages(t.Context(), f.chatID)
			require.NoError(t, err)
			require.Len(t, rows, 2)
			answer := rows[1]
			var projected string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT checkpoint_projected_content FROM chat_turns WHERE id = $1", after.ID).Scan(&projected))
			if fail {
				require.Equal(t, before.Cursor, after.Cursor)
				require.Equal(t, original, after.Content)
				require.Equal(t, StripCitationMarkers(original), projected)
				require.Nil(t, answer.Verification)
				for _, step := range answer.Trajectory {
					require.NotEqual(t, "refine_complete", step.Stage)
				}
				return
			}
			require.Greater(t, after.Cursor, before.Cursor)
			require.Equal(t, revised, after.Content)
			require.Equal(t, StripCitationMarkers(revised), projected)
			require.NotNil(t, answer.Verification)
			require.NotNil(t, answer.Verification.Refine)
			require.Equal(t, "refine_complete", answer.Trajectory[len(answer.Trajectory)-1].Stage)
		})
	}
}

func TestAsyncNewChatCanRecoverWhenFirstRelayBatchIsMissing(t *testing.T) {
	t.Parallel()
	// Oracle: a new POST immediately identifies the committed chat and turn
	// despite a failed Redis read. Those IDs reach a Postgres snapshot.
	f := newAsyncChatFixture(t)
	f.redisServer.SetError("ERR scripted relay outage")
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Answer", "")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	srv := f.server(t, model, f.searcher(), asyncSettings())
	resp := f.send(t, srv, sendMessageRequest{Message: "hello"}, "", false)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	wire := readAsyncHTTP(t, resp)
	f.chatID = resp.Header.Get("X-Chat-Id")
	turnID := resp.Header.Get("X-Chat-Turn-Id")
	require.NoError(t, uuid.Validate(f.chatID))
	require.NoError(t, uuid.Validate(turnID))
	require.Contains(t, wire, "event: admitted\n")
	require.Contains(t, wire, "event: gap\n")
	require.Less(t, strings.Index(wire, "event: admitted"), strings.Index(wire, "event: gap"))
	rows := f.snapshots(t, srv)
	require.Len(t, rows, 1)
	require.Equal(t, turnID, rows[0].ID)
	require.Contains(t, wire, "\"questionMessageId\":\""+rows[0].QuestionMessageID+"\"")
}

func TestAsyncRetrySurvivesWebSearchBeingDisabled(t *testing.T) {
	t.Parallel()
	// Oracle: disabling web search rejects a new key, but the original key
	// reattaches to the admitted turn without another answer call.
	f := newAsyncChatFixture(t)
	var answerCalls atomic.Int32
	model := multipassTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Stream bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			modelReply(w, "[]")
			return
		}
		answerCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		modelToken(w, "Initial answer.", "")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	})
	settings := asyncSettings()
	maps.Copy(settings, webSearchConfig(true, true, ""))
	dispatcher := &MCPDispatcher{Registry: newWebSearchFixtureRegistry(&invocationCounter{calls: make(map[string]int)})}
	first := f.server(t, model, f.searcher(), settings, WithToolDispatcher(dispatcher))
	webSearch := true
	body := sendMessageRequest{ChatID: f.chatID, Message: "hello", WebSearch: &webSearch}
	resp := f.send(t, first, body, "web-search-retry", false)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	id := resp.Header.Get("X-Chat-Turn-Id")
	require.NoError(t, uuid.Validate(id))
	require.Contains(t, readAsyncHTTP(t, resp), "[DONE]")

	disabled := f.server(t, model, f.searcher(), asyncSettings())
	retry := f.send(t, disabled, body, "web-search-retry", false)
	retryWire := readAsyncHTTP(t, retry)
	require.Equal(t, http.StatusOK, retry.StatusCode, retryWire)
	require.Contains(t, retryWire, "event: admitted")
	require.Equal(t, id, retry.Header.Get("X-Chat-Turn-Id"))
	newSend := f.send(t, disabled, body, "new-web-search", false)
	require.Equal(t, http.StatusUnprocessableEntity, newSend.StatusCode)
	require.Contains(t, readAsyncHTTP(t, newSend), msgWebSearchUnavailable)
	require.EqualValues(t, 1, answerCalls.Load())
}

func TestAsyncRestrictedReplayMatchesStoredProjection(t *testing.T) {
	t.Parallel()
	// Oracle: a metadata frame flushes the trailing space before the
	// citation arrives. Reconstructing the numbered frames must produce
	// exactly the saved restricted text at the same cursor.
	f := newAsyncChatFixture(t)
	ctx := t.Context()
	_, err := f.pool.Exec(ctx, "UPDATE chats SET preview_role = 'view' WHERE id = $1", f.chatID)
	require.NoError(t, err)
	store := chatturn.NewStore(f.pool, f.messages, nil)
	runner := chatturn.NewRunner(ctx, store, f.relay, &fakeSiteConfigReader{values: asyncSettings()})
	reader := chatturn.NewHandler(store, f.relay, runner, kbaccess.NewStore(f.pool), nil, StripCitationMarkers)
	in := chatturn.Admission{
		UserID: f.userID, ChatID: f.chatID, ClientRequestID: "projection", Kind: chatturn.RAG,
		InsertQuestion: func(ctx context.Context, tx pgx.Tx, chatID string) (string, error) {
			row, err := f.messages.AddMessageTx(ctx, tx, AddMessageParams{ChatID: chatID, Role: "user", Content: "hello"})
			if err != nil {
				return "", err
			}
			return row.ID, nil
		},
	}
	turn, _, err := runner.Start(ctx, in, func(ctx context.Context, turn chatturn.Snapshot, sink *chatturn.Sink) error {
		stream := &chatStream{async: &asyncChatStream{
			sink: sink, turn: turn, filter: NewCitationFilter(), messages: f.messages,
		}}
		stream.emit(ctx, map[string]string{"content": "Answer "})
		stream.emit(ctx, map[string]string{"stage": "metadata"})
		stream.emit(ctx, map[string]string{"content": "[1]."})
		_, _, err := stream.saveAnswer(ctx, f.messages, AddMessageParams{ChatID: turn.ChatID, Content: "Answer [1]."})
		return err
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	user := &auth.Claims{ID: f.userID, Role: auth.RoleUser}
	req := httptest.NewRequestWithContext(auth.WithUser(ctx, user), http.MethodGet, "/", nil)
	req.SetPathValue("id", f.chatID)
	req.SetPathValue("turnId", turn.ID)
	w := httptest.NewRecorder()
	reader.Stream(w, req)
	require.Contains(t, w.Body.String(), "event: terminal")
	var replay strings.Builder
	var cursor int64
	for _, event := range strings.Split(w.Body.String(), "\n\n") {
		if !strings.HasPrefix(event, "id: ") {
			continue
		}
		id, data, found := strings.Cut(event, "\ndata: ")
		require.True(t, found)
		cursor, err = strconv.ParseInt(strings.TrimPrefix(id, "id: "), 10, 64)
		require.NoError(t, err)
		var payload struct{ Content string }
		require.NoError(t, json.Unmarshal([]byte(data), &payload))
		replay.WriteString(payload.Content)
	}
	snapshot := httptest.NewRecorder()
	reader.List(snapshot, req)
	require.Equal(t, http.StatusOK, snapshot.Code)
	var turns []chatturn.Snapshot
	require.NoError(t, json.Unmarshal(snapshot.Body.Bytes(), &turns))
	require.Len(t, turns, 1)
	require.Equal(t, cursor, turns[0].Cursor)
	require.Equal(t, "Answer .", replay.String())
	require.Equal(t, replay.String(), turns[0].Content)
}
