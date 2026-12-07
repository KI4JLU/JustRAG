//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/sandbox"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

const agentRoute = "/api/agents/atlas/agui/chat"

func codeCall(id string) []ai.StreamChunk {
	return []ai.StreamChunk{{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: "code_exec", Arguments: `{"code":"print(6 * 7)"}`}}}, {FinishReason: "tool_calls", Done: true}}
}

func pendingCode(t *testing.T, f *asyncAgentFixture, wire string) map[string]any {
	t.Helper()
	require.Contains(t, wire, `"reason":"tool_approval"`)
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	entry := state["interrupts"].([]any)[0].(map[string]any)
	meta := entry["metadata"].(map[string]any)
	require.Equal(t, "code_exec", meta["tool"])
	original := meta["request"].(map[string]any)["originalFunctionCall"].(map[string]any)
	require.Equal(t, "print(6 * 7)", original["args"].(map[string]any)["code"])
	require.Equal(t, original["id"], entry["toolCallId"])
	return entry
}

func answerCode(t *testing.T, f *asyncAgentFixture, entry map[string]any, payload map[string]any) (*http.Response, string) {
	t.Helper()
	return surfaceRequest(t, f.server, agentRoute, f.userID, map[string]any{"threadId": f.chatID, "resume": []any{map[string]any{"interruptId": entry["id"], "status": "resolved", "payload": payload}}})
}

func TestAgentSandboxApprovalAndFiles(t *testing.T) {
	var calls atomic.Int32
	// Echo the input under a new name. The library then deduplicates the blob,
	// making the alias on a later resume observable at the sandbox boundary.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		mr, err := r.MultipartReader()
		require.NoError(t, err)
		var meta sandbox.RunMeta
		require.NoError(t, sandbox.ReadHead(mr, "meta", &meta, 1<<20))
		require.Equal(t, "print(6 * 7)", meta.Code)
		var names []string
		require.NoError(t, sandbox.ReadFiles(mr, meta.Files, 1<<20, func(info sandbox.FileInfo, reader io.Reader) error {
			names = append(names, info.Name)
			b, err := io.ReadAll(reader)
			if info.Name == "answer.csv" {
				require.Equal(t, "42", string(b))
			} else {
				require.Equal(t, "abc", string(b))
			}
			return err
		}))
		require.Contains(t, names, "input.csv")
		if n >= 2 && n <= 5 {
			require.Contains(t, names, "copy.csv")
		}
		if n >= 3 && n <= 5 {
			require.Contains(t, names, "answer.csv")
		}
		out := sandbox.File{FileInfo: sandbox.FileInfo{Name: "copy.csv", Size: 3}, Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("abc")), nil }}
		if n == 2 {
			out.FileInfo = sandbox.FileInfo{Name: "answer.csv", Size: 2}
			out.Open = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("42")), nil }
		}
		mw := multipart.NewWriter(w)
		w.Header().Set("Content-Type", mw.FormDataContentType())
		require.NoError(t, sandbox.Write(mw, "result", sandbox.RunResult{Outcome: sandbox.OutcomeOK, Stdout: strings.Repeat("large stdout ", 1000), Files: []sandbox.FileInfo{out.FileInfo}}, []sandbox.File{out}))
	}))
	t.Cleanup(srv.Close)
	client := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("first"), agentTextTurn("second"), agentTextTurn("third"), codeCall("c1"), codeCall("c2"), codeCall("c3"), codeCall("c4"), codeCall("c5"), agentTextTurn("42"), codeCall("next-question"), agentTextTurn("again"), codeCall("new-chat"), codeCall("after-disable"), agentTextTurn("unexpected execution")}}
	var ing *userfiles.Ingester
	var library *userfiles.Handler
	var deleter *cascade.Deleter
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["chat_code_exec_enabled"] = "true"
		d.summaryFor = func(context.Context, string, string) (*ai.CompletionResult, error) {
			return &ai.CompletionResult{Content: "Earlier calculations."}, nil
		}
		blobs, err := storage.New(storage.Config{DataDir: t.TempDir()})
		require.NoError(t, err)
		deleter = cascade.New(d.Store.pool, nil, blobs)
		store := userfiles.NewStore(d.Store.pool)
		ing = userfiles.NewIngester(store, blobs, nil)
		library = userfiles.NewHandler(store, ing, blobs, nil, nil)
		d.CodeExecutor = codeexec.NewExecutor(codeexec.NewClient(srv.URL, "test"), store, blobs, ing)
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(testCodeTool(d.CodeExecutor.Run))
	})
	input, _, err := ing.Ingest(t.Context(), f.userID, &uploadcheck.Upload{File: &memoryUpload{Reader: strings.NewReader("abc")}, Header: &multipart.FileHeader{Filename: "input.csv", Size: 3}, MimeType: "text/csv"})
	require.NoError(t, err)
	question := agentUserMsg("", "Calculate with the attachment")
	question["forwardedProps"] = map[string]any{"attachmentIds": []string{input.ID}}
	resp, wire := surfaceRequest(t, f.server, agentRoute, agentChatUser(t, f.pool), question)
	require.Equal(t, 404, resp.StatusCode, wire)
	require.Contains(t, wire, "attachment_not_found")
	id := ""
	for range 3 {
		resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(id, "Earlier question"))
		require.Contains(t, wire, "RUN_FINISHED")
		id = resp.Header.Get("X-Chat-Id")
	}
	question["threadId"] = id
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, question)
	require.Equal(t, 200, resp.StatusCode, wire)
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingCode(t, f, wire)
	require.True(t, entry["metadata"].(map[string]any)["allowChat"].(bool))
	require.Zero(t, calls.Load())
	compact := func() {
		t.Helper()
		resp, body := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/context/compact", f.userID, map[string]any{})
		require.Equal(t, 200, resp.StatusCode, body)
	}
	compact()
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "once"})
	entry = pendingCode(t, f, wire)
	require.EqualValues(t, 1, calls.Load())
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true})
	entry = pendingCode(t, f, wire)
	var outputID string
	cutoff := time.Now().Add(-userfiles.OrphanGrace)
	require.NoError(t, f.pool.QueryRow(t.Context(), `UPDATE user_files SET updated_at=$2
		WHERE owner_user_id=$1 AND name='answer.csv' AND scope='chat' RETURNING id`,
		f.userID, cutoff.Add(-time.Hour)).Scan(&outputID))
	st := userfiles.NewOrphanStore(f.pool)
	checkPending := func() {
		t.Helper()
		require.Zero(t, f.count(t, `SELECT count(*) FROM message_attachments WHERE user_file_id=$1`, outputID))
		pending, err := st.PendingChatFiles(t.Context(), cutoff, userfiles.OrphanMaxPerRun)
		require.NoError(t, err)
		require.NotContains(t, pending, userfiles.PendingFile{ID: outputID, OwnerID: f.userID})
		// Also exercise the locked recheck with a stale candidate list.
		deleted, err := deleter.DeleteChatAttachment(t.Context(), f.userID, outputID, cutoff)
		require.NoError(t, err)
		require.False(t, deleted)
	}
	checkPending()
	_, wire = answerCode(t, f, entry, map[string]any{"approved": true})
	entry = pendingCode(t, f, wire)
	checkPending()
	resp, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "justrag.tool_approval.v1")
	require.Contains(t, wire, `"automatic":true`)
	require.Contains(t, wire, "justrag.files.v1")
	require.Contains(t, wire, "justrag.message.v1")
	require.EqualValues(t, 5, calls.Load())
	var results []string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT array_agg(p->'functionResponse'->'response'->>'result')
        FROM adk_events CROSS JOIN LATERAL jsonb_array_elements(body->'content'->'parts') p
        WHERE session_id=$1 AND p->'functionResponse'->>'name'='code_exec' AND (p->'functionResponse'->'response') ? 'result'`, f.chatID).Scan(&results))
	require.Len(t, results, 5)
	for _, result := range results {
		raw, err := json.Marshal(map[string]string{"result": result})
		require.NoError(t, err)
		require.LessOrEqual(t, len(raw), 8<<10)
		require.Contains(t, result, "large stdout")
		require.Contains(t, result, "[Truncated:")
	}
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	require.Contains(t, state["autoApprovedToolCallIds"], "c5")
	_, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/messages", f.userID, nil)
	require.Contains(t, wire, "answer.csv")
	require.NotContains(t, wire, "print(6 * 7)")
	var attachedID string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT f.id FROM user_files f JOIN message_attachments a ON a.user_file_id=f.id
        JOIN messages m ON m.id=a.message_id WHERE m.chat_id=$1 AND m.role='ai' AND f.name='answer.csv' AND f.scope='chat'`, f.chatID).Scan(&attachedID))
	require.Equal(t, outputID, attachedID)
	require.Zero(t, f.count(t, `SELECT count(*) FROM agent_pending_code_outputs WHERE user_file_id=$1`, outputID))
	req := httptest.NewRequest(http.MethodGet, "/api/library/files/"+outputID+"/download", nil)
	req.SetPathValue("id", outputID)
	w := httptest.NewRecorder()
	library.Download(w, req.WithContext(auth.WithUser(t.Context(), &auth.Claims{ID: f.userID})))
	require.Equal(t, 200, w.Code)
	require.Equal(t, "42", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
	compact()
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "again"))
	require.Contains(t, wire, "justrag.tool_approval.v1")
	require.EqualValues(t, 6, calls.Load())
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "different chat"))
	require.Contains(t, wire, `"reason":"tool_approval"`)
	require.EqualValues(t, 6, calls.Load())

	// The worker still offers chat approval from its old settings snapshot.
	// Dispatch must see the committed switch on the very next call.
	_, err = f.pool.Exec(t.Context(), `UPDATE site_configs SET value='false' WHERE key=$1`, chatApprovalKey)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := f.pool.Exec(context.Background(), `UPDATE site_configs SET value='true' WHERE key=$1`, chatApprovalKey)
		require.NoError(t, err)
	})
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "after disable"))
	pendingCode(t, f, wire)
	require.NotContains(t, wire, `"automatic":true`)
	require.EqualValues(t, 6, calls.Load())
}

type memoryUpload struct{ *strings.Reader }

func (*memoryUpload) Close() error { return nil }

// The production builtin imports chat. This fake adapter delegates to the
// same executor, with the real multipart protocol and file stores.
func testCodeTool(run func(context.Context, string) (string, error)) mcp.Tool {
	return mcp.Tool{Name: "code_exec", Description: "Run Python", InputSchema: json.RawMessage(`{"type":"object","properties":{"code":{"type":"string"}}}`),
		Handler: mcp.ToolHandlerFunc(func(ctx context.Context, raw json.RawMessage) (mcp.ToolResult, error) {
			var args struct{ Code string }
			if err := json.Unmarshal(raw, &args); err != nil {
				return mcp.ToolResult{}, err
			}
			result, err := run(ctx, args.Code)
			return mcp.ToolResult{Text: result}, err
		})}
}

func TestAgentDeniedCodeWithTopic(t *testing.T) {
	var calls atomic.Int32
	client := &agentFakeClient{turns: [][]ai.StreamChunk{codeCall("pending"), agentToolTurn("resumed-search", "again"), agentTextTurn("Denied [1].")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"] = "true"
		cfg["chat_code_exec_enabled"] = "true"
		cfg[chatApprovalKey] = "false"
		d.CodeExecutor = &codeexec.Executor{}
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(testCodeTool(func(context.Context, string) (string, error) { calls.Add(1); return "", nil }))
	})
	question := agentUserMsg("", "Use the topic and calculate")
	question["forwardedProps"] = map[string]any{"kbId": f.kbID}
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, question)
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingCode(t, f, wire)
	require.False(t, entry["metadata"].(map[string]any)["allowChat"].(bool))
	// Simulate a pause saved before the citation namespace was kept in state.
	_, err := f.pool.Exec(t.Context(), `UPDATE adk_sessions SET state=state-$4::text
  WHERE app_name=$1 AND user_id=$2 AND id=$3`, agentChatApp, f.userID, f.chatID, contextSourceInvocation)
	require.NoError(t, err)
	resp, wire = answerCode(t, f, entry, map[string]any{"approved": true, "scope": "chat"})
	require.Equal(t, 403, resp.StatusCode, wire)
	require.Contains(t, wire, "chat_approval_disabled")
	resp, wire = answerCode(t, f, entry, map[string]any{"scope": "once"})
	require.Equal(t, 400, resp.StatusCode, wire)
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "Denied")
	require.Contains(t, wire, "justrag.sources.v1")
	require.Zero(t, calls.Load())
	reqs := client.requests()
	require.Len(t, reqs, 3)
	// This repeated hit after resume still addresses the original floor's [1].
	var origin, floor string
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT
  body->'customMetadata'->>'justrag.contextSourceInvocation',
  (SELECT e.body->>'invocationId' FROM adk_events e WHERE e.session_id=$1 AND e.body->'customMetadata' ? 'justrag.contextSources')
  FROM adk_events WHERE session_id=$1 AND body->'customMetadata'->'justrag.searchSources'->'resumed-search'->0->>'index'='1'`, f.chatID).Scan(&origin, &floor))
	require.Equal(t, floor, origin)
	raw, err := json.Marshal(reqs[1].Messages)
	require.NoError(t, err)
	require.Contains(t, string(raw), "denied")
}

func TestAgentStepLimitAcrossTurns(t *testing.T) {
	client := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("one"), agentTextTurn("two")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, ok := LookupAgent(id)
			limit := 2
			def.MaxSteps = &limit
			return def, ok
		}
	})
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "first"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	require.Contains(t, wire, "one")
	require.NotContains(t, wire, "step_limit_reached")
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "second"))
	require.Contains(t, wire, "two")
	require.Contains(t, wire, "justrag.step_limit_reached.v1")
	state := f.snapshots(t, f.server)[0].StateSnapshot.Snapshot.(map[string]any)
	require.Equal(t, map[string]any{"limit": float64(2)}, state["step_limit_reached"])
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "third"))
	require.Equal(t, 409, resp.StatusCode)
	require.Contains(t, wire, "step_limit_reached")
	require.Len(t, client.requests(), 2)
	require.Equal(t, 2, f.count(t, "SELECT harness_steps FROM chats WHERE id=$1", f.chatID))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM chat_turns WHERE chat_id=$1", f.chatID))
	resp, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", uuid.NewString()))
	require.Equal(t, 200, resp.StatusCode, wire)
}

// Simulate an administrator changing the global execution switch between
// requests, while the independent runner can still be finishing a prior turn.
type switchableCodeConfig struct {
	SiteConfigReader
	enabled atomic.Bool
}

func (s *switchableCodeConfig) GetSiteConfigValue(ctx context.Context, key string) (*string, error) {
	if key == "chat_code_exec_enabled" {
		value := "false"
		if s.enabled.Load() {
			value = "true"
		}
		return &value, nil
	}
	return s.SiteConfigReader.GetSiteConfigValue(ctx, key)
}

func TestAgentCodeGateWhilePaused(t *testing.T) {
	var cfg *switchableCodeConfig
	var calls atomic.Int32
	client := &agentFakeClient{turns: [][]ai.StreamChunk{codeCall("open"), agentTextTurn("Declined"), agentTextTurn("plain")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		cfg = &switchableCodeConfig{SiteConfigReader: d.SiteConfig}
		cfg.enabled.Store(true)
		d.SiteConfig = cfg
		d.CodeExecutor = &codeexec.Executor{}
		d.Registry = mcp.NewRegistry()
		d.Registry.RegisterBuiltin(testCodeTool(func(context.Context, string) (string, error) { calls.Add(1); return "", nil }))
	})
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "calculate"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingCode(t, f, wire)
	cfg.enabled.Store(false)
	resp, wire = answerCode(t, f, entry, map[string]any{"approved": true})
	require.Equal(t, 409, resp.StatusCode, wire)
	require.Contains(t, wire, "code_exec_unavailable")
	_, wire = answerCode(t, f, entry, map[string]any{"approved": false})
	require.Contains(t, wire, "Declined")
	require.Zero(t, calls.Load())
	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "hello"))
	require.Contains(t, wire, "plain")
	reqs := client.requests()
	require.Len(t, reqs, 3)
	require.Empty(t, reqs[1].Tools)
	require.Empty(t, reqs[2].Tools)
	msgs, err := json.Marshal(reqs[1].Messages)
	require.NoError(t, err)
	require.Contains(t, string(msgs), "denied")
}
