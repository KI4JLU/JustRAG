//go:build integration

package chat

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/types"
	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/ai"
)

func TestAgentProtocol(t *testing.T) {
	ctx := t.Context()
	provider := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Hello!")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: provider.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	request, stream := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg("", "Real question"))
	require.Equal(t, 200, request.StatusCode, stream)
	require.Contains(t, stream, "RUN_FINISHED")
	id := request.Header.Get("X-Chat-Id")
	path := "/api/chats/" + id + "/agent-events"
	call := func(path, user string, want int) string {
		resp, body := surfaceRequest(t, f.server, path, user, nil)
		require.Equal(t, want, resp.StatusCode, body)
		return body
	}
	call(path, f.userID, 403)
	other := agentChatUser(t, f.pool)
	_, err := f.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id IN ($1,$2)`, f.userID, other)
	require.NoError(t, err)
	call(path, other, 404)
	call("/api/chats/"+f.chatID+"/agent-events", f.userID, 404)
	call(path+"?limit=101", f.userID, 400)
	call(path+"?cursor=broken", f.userID, 400)

	// The first three events come from a real ADK run and its turn checkpoint.
	var first protocolPage
	require.NoError(t, json.Unmarshal([]byte(call(path, f.userID, 200)), &first))
	require.Len(t, first.Events, 3, "%+v", first.Events)
	require.Equal(t, []string{"user.message", "span.model_request_end", "session.turn_end"}, []string{first.Events[0].Type, first.Events[1].Type, first.Events[2].Type})
	require.Equal(t, "Real question", first.Events[0].Details["preview"])
	require.Equal(t, "model", first.Events[1].Details["model"])
	require.NotContains(t, first.Events[1].Details, "prompt_tokens")
	require.Equal(t, 1, first.Steps["atlas"])
	require.Nil(t, first.NextCursor)
	require.NotContains(t, stream, `"modelVersion"`)

	at := time.Now().UTC().Add(time.Second)
	insert := func(eventID string, body string) {
		_, err := f.pool.Exec(ctx, `INSERT INTO adk_events(app_name,user_id,session_id,id,ts,body) VALUES($1,$2,$3,$4,$5,$6::jsonb)`, agentChatApp, f.userID, id, eventID, at, body)
		require.NoError(t, err)
	}
	// Same timestamp, multiple calls per row, and more invisible rows than
	// the SQL batch size exercise every boundary independently of wall time.
	for i := range 40 {
		insert(fmt.Sprintf("ignore-%02d", i), `{"content":{"parts":[{"thought":true,"text":"private reasoning"}]}}`)
	}
	insert("x", `{"customMetadata":{"harness_agent_id":"helper"},"modelVersion":"previous-model","usageMetadata":{"promptTokenCount":12,"cachedContentTokenCount":3,"candidatesTokenCount":5},"content":{"parts":[{"functionCall":{"id":"a","name":"code_exec","args":{"code":"print(27)"}}},{"functionCall":{"id":"b","name":"adk_request_confirmation","args":{"originalFunctionCall":{"id":"a","name":"code_exec"}}}}]}}`)
	insert("x-pending", `{"content":{"parts":[{"functionResponse":{"id":"a","name":"code_exec","response":{"error":"tool \"code_exec\": requires confirmation, please approve or reject"}}}]}}`)
	input := types.RunAgentInput{ThreadID: id, Resume: []types.ResumeEntry{{InterruptID: "b", Status: types.ResumeStatusResolved, Payload: map[string]any{"approved": true, "scope": "chat"}}}}
	reply, err := agui.PrepareInput(ctx, agentChatApp, adkbridge.NewPGSessionService(f.pool), adkbridge.NewRunStore(f.pool, time.Hour), adkbridge.Scope{UserID: f.userID, AgentID: "atlas"}, &input)
	require.NoError(t, err)
	body, err := json.Marshal(map[string]any{"author": "user", "content": reply})
	require.NoError(t, err)
	insert("y", string(body))
	insert("z", `{"content":{"parts":[{"functionResponse":{"id":"a","name":"code_exec","response":{"result":"`+strings.Repeat("ü", 600)+`"}}}]}}`)
	insert("za-summary", `{"actions":{"compaction":{"compactedContent":{"parts":[{"text":"private summary"}]}}},"customMetadata":{"eventType":"session.context_compaction","justrag.contextCounts":{"messages":7}},"modelVersion":"fast","usageMetadata":{"promptTokenCount":18,"cachedContentTokenCount":4,"candidatesTokenCount":6}}`)
	// Action-only historical rows still project, even without content or usage.
	insert("zb-summary", `{"actions":{"compaction":{}},"customMetadata":{"harness_agent_id":"helper"}}`)
	var got []protocolEvent
	next := path + "?limit=1"
	for len(got) <= 10 {
		var page protocolPage
		require.NoError(t, json.Unmarshal([]byte(call(next, f.userID, 200)), &page))
		require.Len(t, page.Events, 1)
		require.Equal(t, map[string]int{"atlas": 1, "helper": 1}, page.Steps)
		got = append(got, page.Events...)
		if page.NextCursor == nil {
			break
		}
		next = path + "?limit=1&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	require.Len(t, got, 10)
	require.Equal(t, "helper", got[3].Actor)
	require.Equal(t, map[string]any{"model": "previous-model", "prompt_tokens": 12.0, "cached_tokens": 3.0, "completion_tokens": 5.0}, got[3].Details)
	require.Equal(t, "agent.tool_use", got[4].Type)
	require.Contains(t, got[4].Details["arguments"], "print(27)")
	require.Equal(t, "agent.confirmation_requested", got[5].Type)
	require.Equal(t, "b", got[5].Details["interrupt_id"])
	require.Equal(t, "a", got[5].Details["call_id"])
	require.Equal(t, "user.tool_confirmation", got[6].Type)
	require.Equal(t, "chat", got[6].Details["scope"])
	require.Equal(t, "agent.tool_result", got[7].Type)
	require.Equal(t, 1200.0, got[7].Details["size_bytes"])
	require.Equal(t, strings.Repeat("ü", 512), got[7].Details["preview"])
	require.Equal(t, true, got[7].Details["truncated"])
	require.Equal(t, "session.context_compaction", got[8].Type)
	require.Equal(t, "atlas", got[8].Actor)
	require.Equal(t, map[string]any{"model": "fast", "prompt_tokens": 18.0, "cached_tokens": 4.0, "completion_tokens": 6.0, "summarized_messages": 7.0}, got[8].Details)
	require.Equal(t, "session.context_compaction", got[9].Type)
	require.Equal(t, "helper", got[9].Actor)
	require.Empty(t, got[9].Details)
	// Automatic grants are checkpointed even though they never interrupt ADK.
	var runID string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT agent_state->>'runId' FROM chat_turns WHERE id=$1`, request.Header.Get("X-Chat-Turn-Id")).Scan(&runID))
	insert("w", fmt.Sprintf(`{"customMetadata":{"justrag.detachedRunId":%q},"content":{"parts":[{"functionCall":{"id":"auto-call","name":"code_exec"}}]}}`, runID))
	_, err = f.pool.Exec(ctx, `UPDATE chat_turns SET agent_state=jsonb_set(agent_state,'{autoApprovedToolCallIds}','["auto-call"]') WHERE id=$1`, request.Header.Get("X-Chat-Turn-Id"))
	require.NoError(t, err)
	var automatic protocolPage
	require.NoError(t, json.Unmarshal([]byte(call(path, f.userID, 200)), &automatic))
	require.Len(t, automatic.Events, 12)
	found := false
	for _, e := range automatic.Events {
		if e.Type == "user.tool_confirmation" && e.Details["automatic"] == true {
			require.Equal(t, "auto-call", e.Details["call_id"])
			found = true
		}
	}
	require.True(t, found)
	cursor := protocolCursor{Chat: uuid.NewString(), Time: at, ID: "z"}
	call(path+"?cursor="+cursor.encode(), f.userID, 400)
	// An owner who can no longer read the bound topic loses access to the log.
	_, err = f.pool.Exec(ctx, `UPDATE chats SET kb_id=$2 WHERE id=$1`, id, f.kbID)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE kb_members SET role='view' WHERE kb_id=$1 AND user_id=$2`, f.kbID, f.userID)
	require.NoError(t, err)
	// The log is for system admins: on a shared topic they hold the admin rung
	// whatever their own row says, so nothing is redacted for them.
	shared := call(path, f.userID, 200)
	require.NotContains(t, shared, `"redacted":true`)
	require.Contains(t, shared, strings.Repeat("ü", 10))
	_, err = f.pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id=$1 AND user_id=$2`, f.kbID, f.userID)
	require.NoError(t, err)
	call(path, f.userID, 403)
}
