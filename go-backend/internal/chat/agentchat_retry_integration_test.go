//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
)

func brokenStream() []ai.StreamChunk {
	return []ai.StreamChunk{{Content: "Half an ans"}, {Done: true, Err: errors.New("provider gone")}}
}

func retrySearch(id, query string) []ai.StreamChunk {
	raw, _ := json.Marshal(map[string]string{"query": query})
	return toolCalls(ai.ToolCallDelta{ID: id, Name: "web_search", Arguments: string(raw)})
}

type retryMessage struct {
	ID, Role, Content string
	TurnStatus        *string
	Trajectory        []TrajectoryEvent
	Sources           []ChatSource
}

func chatMessages(t *testing.T, f *asyncAgentFixture) (out []retryMessage) {
	t.Helper()
	_, wire := surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/messages", f.userID, nil)
	require.NoError(t, json.Unmarshal([]byte(wire), &out), wire)
	return out
}

func retryAnswer(t *testing.T, f *asyncAgentFixture, id string) (*http.Response, string) {
	t.Helper()
	return surfaceRequest(t, f.server, agentRoute, f.userID, map[string]any{"threadId": f.chatID, "forwardedProps": map[string]string{"retryOfMessageId": id}})
}

func userTexts(req ai.ChatRequest) (out []string) {
	for _, m := range req.Messages {
		if m.Role == "user" {
			out = append(out, m.Content)
		}
	}
	return out
}

// Oracle: a retry of a failed answer stays in its chat and goes on after the
// finished search: the model gets the question once and the search's result,
// the search does not run again and its source keeps its number. The failed
// answer is gone; a tab that still shows it gets 409 and changes nothing. A
// second retry works the same, and so does the next question and a branch.
func TestRetryContinuesAFailedAnswer(t *testing.T) {
	search := &topicSearch{}
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		retrySearch("w1", "alpha"), brokenStream(),
		retrySearch("w2", "beta"), brokenStream(),
		agentTextTurn("Done [1][2]."), agentTextTurn("Next."),
	}
	f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
	resp, _ := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Was ist neu?"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	first := chatMessages(t, f)
	require.Len(t, first, 2)
	require.Equal(t, "failed", *first[1].TurnStatus)
	require.Equal(t, "Half an ans", first[1].Content)
	require.Len(t, first[1].Sources, 1)

	resp, wire := retryAnswer(t, f, first[1].ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Equal(t, f.chatID, resp.Header.Get("X-Chat-Id"))
	second := chatMessages(t, f)
	require.Len(t, second, 2)
	require.Equal(t, first[0].ID, second[0].ID)
	require.NotEqual(t, first[1].ID, second[1].ID)
	require.Equal(t, "failed", *second[1].TurnStatus)

	resp, wire = retryAnswer(t, f, first[1].ID)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	require.Contains(t, wire, "message_anchor_changed")
	require.Equal(t, second, chatMessages(t, f))

	resp, wire = retryAnswer(t, f, second[1].ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "Done [1][2].")
	third := chatMessages(t, f)
	require.Len(t, third, 2)
	require.Equal(t, "Done [1][2].", third[1].Content)
	require.Len(t, third[1].Sources, 2)
	require.Equal(t, "https://example.org/alpha", third[1].Sources[0].URL)
	require.Equal(t, "https://example.org/beta", third[1].Sources[1].URL)
	require.EqualValues(t, 2, search.calls.Load())
	var calls []string
	for _, s := range third[1].Trajectory {
		if s.Decision == "agent_tool_call" {
			calls = append(calls, s.Query)
		}
	}
	require.Equal(t, []string{"alpha", "beta"}, calls)

	reqs := model.requests()
	require.Equal(t, []string{"Was ist neu?"}, userTexts(reqs[0]))
	require.Equal(t, []string{"Was ist neu?", retryInstruction}, userTexts(reqs[2]))
	require.Equal(t, []string{"Was ist neu?", retryInstruction, retryInstruction}, userTexts(reqs[4]))
	ids, results := toolResults(t, reqs[4])
	require.Equal(t, []string{"w1", "w2"}, ids)
	require.Contains(t, results["w1"]["result"], "[1]")
	require.Contains(t, results["w2"]["result"], "[2]")
	for _, m := range reqs[4].Messages {
		require.NotContains(t, m.Content, "Half an ans")
	}

	_, wire = surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg(f.chatID, "Und jetzt?"))
	require.Contains(t, wire, "Next.")
	ids, _ = toolResults(t, model.requests()[5])
	require.Equal(t, []string{"w1", "w2"}, ids)
	// A finished answer is not retried.
	resp, _ = retryAnswer(t, f, chatMessages(t, f)[3].ID)
	require.Equal(t, http.StatusConflict, resp.StatusCode)

	resp, wire = surfaceRequest(t, f.server, "/api/chats/"+f.chatID+"/branch", f.userID, map[string]any{"messageId": third[1].ID})
	require.Equal(t, http.StatusCreated, resp.StatusCode, wire)
	var branch struct{ ID string }
	require.NoError(t, json.Unmarshal([]byte(wire), &branch))
	require.Equal(t, 2, f.count(t, `SELECT count(*) FROM adk_events WHERE session_id=$1 AND jsonb_path_exists(body,'$.content.parts[*].functionResponse')`, branch.ID))
	require.Equal(t, 2, f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2`, f.chatID, retryEventKind))
	require.Zero(t, f.count(t, `SELECT count(*) FROM chat_turns WHERE chat_id=$1 AND status='finished' AND agent_code_resume IS NOT NULL`, f.chatID))
}

// Oracle: when nothing was done, a retry asks the question again as it was.
func TestRetryAsksAgainWhenNothingWasDone(t *testing.T) {
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{brokenStream(), agentTextTurn("Hello.")}
	f := newSubagentFixture(t, model, nil, nil)
	resp, _ := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Hallo"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	_, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
	require.Contains(t, wire, "Hello.")
	require.Equal(t, []string{"Hallo"}, userTexts(model.requests()[1]))
	require.Len(t, chatMessages(t, f), 2)
}

// Oracle: the server dies while one of two parallel sub-agents still works.
// The retry gives the model the finished one's result and says that the other
// was interrupted, so only that one runs again.
func TestRetryKeepsAFinishedSubagentOfABrokenBatch(t *testing.T) {
	var alpha, beta atomic.Int32
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{
		toolCalls(agentCall("a1", "Thema A", "alpha"), agentCall("a2", "Thema B", "beta")),
		toolCalls(agentCall("a3", "Thema B", "beta")),
		agentTextTurn("Both."),
	}
	model.child = func(ctx context.Context, prompt string, step int, _ ai.ChatRequest) []ai.StreamChunk {
		if step > 0 {
			return agentTextTurn("result " + prompt + " [1]")
		}
		if prompt == "alpha" {
			alpha.Add(1)
			return toolCalls(topicCall(prompt))
		}
		if beta.Add(1) == 1 {
			<-ctx.Done()
			return []ai.StreamChunk{{Done: true, Err: ctx.Err()}}
		}
		return agentTextTurn("result beta")
	}
	f := newSubagentFixture(t, model, &topicSearch{}, map[string]ToolLevel{"web_search": ToolAllow})
	done := make(chan struct{})
	go func() {
		defer close(done)
		surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	}()
	require.Eventually(t, func() bool {
		return f.pool.QueryRow(t.Context(), `SELECT e.chat_id::text FROM harness_plugin_events e JOIN chats c ON c.id=e.chat_id WHERE c.user_id=$1 AND e.kind=$2`, f.userID, subagentEndKind).Scan(&f.chatID) == nil
	}, 10*time.Second, 20*time.Millisecond)
	// As the sweep settles a turn whose server is gone.
	_, err := f.pool.Exec(t.Context(), `WITH t AS (UPDATE chat_turns SET status='failed', reason='interrupted', finished_at=clock_timestamp(), completion_revision=1
		WHERE chat_id=$1 RETURNING answer_message_id) UPDATE messages SET turn_status='failed', turn_reason='interrupted' WHERE id=(SELECT answer_message_id FROM t)`, f.chatID)
	require.NoError(t, err)
	<-done

	resp, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "Both.")
	ids, results := toolResults(t, model.requests()[1])
	require.Equal(t, []string{"a1", "a2"}, ids)
	require.Equal(t, "result alpha [1]", results["a1"]["result"])
	require.Equal(t, interruptedCallText, results["a2"]["error"])
	require.EqualValues(t, 1, alpha.Load())
	require.EqualValues(t, 2, beta.Load())
	last := chatMessages(t, f)[1]
	require.Len(t, last.Sources, 1)
	require.Equal(t, "https://example.org/alpha", last.Sources[0].URL)
	_, settled := byCall(last.Trajectory)
	require.Equal(t, map[string]string{"a1": "agent_tool_call_result", "a2": "agent_tool_call_failed", "a3": "agent_tool_call_result"}, settled)
}

// Oracle: a run that failed after the user approved its call is continued with
// the approved call's result, without asking again; a step limit counts on.
func TestRetryAfterAnApproval(t *testing.T) {
	search := &topicSearch{}
	model := &subagentModel{}
	model.turns = [][]ai.StreamChunk{retrySearch("w1", "alpha"), brokenStream(), agentTextTurn("Done [1].")}
	f := newSubagentFixture(t, model, search, nil)
	resp, wire := surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Was ist neu?"))
	f.chatID = resp.Header.Get("X-Chat-Id")
	entry := pendingTool(t, f, wire, "web_search")
	answerCode(t, f, entry, map[string]any{"approved": true, "scope": "once"})
	messages := chatMessages(t, f)
	failed := messages[len(messages)-1]
	require.Equal(t, "failed", *failed.TurnStatus)

	resp, wire = retryAnswer(t, f, failed.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "Done [1].")
	require.NotContains(t, wire, `"reason":"tool_approval"`)
	require.EqualValues(t, 1, search.calls.Load())
	last := model.requests()[2]
	_, results := toolResults(t, last)
	require.Contains(t, results["w1"]["result"], "[1]")
	texts := userTexts(last)
	require.Equal(t, 1, strings.Count(strings.Join(texts, "|"), "Was ist neu?"))
	require.Equal(t, 3, f.count(t, `SELECT harness_steps FROM chats WHERE id=$1`, f.chatID))
	messages = chatMessages(t, f)
	require.Equal(t, "Done [1].", messages[len(messages)-1].Content)
}

// failTurn settles the running turn as the sweep does when its server is gone.
func failTurn(t *testing.T, f *asyncAgentFixture) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `WITH t AS (UPDATE chat_turns SET status='failed', reason='interrupted', finished_at=clock_timestamp(), completion_revision=7
		WHERE chat_id=$1 AND status='running' RETURNING answer_message_id) UPDATE messages SET turn_status='failed', turn_reason='interrupted' WHERE id=(SELECT answer_message_id FROM t)`, f.chatID)
	require.NoError(t, err)
}

// Oracle: a search that was done when the server died, next to a call that was
// not, keeps its result and its source's number; the next search gets the next
// number. The retried answer's revision is above the failed one's.
func TestRetryKeepsAFinishedSearchOfABrokenBatch(t *testing.T) {
	search := &topicSearch{}
	model := &subagentModel{}
	batch := toolCalls(
		ai.ToolCallDelta{ID: "w1", Name: "web_search", Arguments: `{"query":"alpha"}`}, agentCall("a1", "Thema", "slow"))
	model.turns = [][]ai.StreamChunk{batch, retrySearch("w2", "beta"), agentTextTurn("Both [1][2].")}
	model.child = func(ctx context.Context, _ string, _ int, _ ai.ChatRequest) []ai.StreamChunk {
		<-ctx.Done()
		return []ai.StreamChunk{{Done: true, Err: ctx.Err()}}
	}
	f := newSubagentFixture(t, model, search, map[string]ToolLevel{"web_search": ToolAllow})
	done := make(chan struct{})
	go func() {
		defer close(done)
		surfaceRequest(t, f.server, agentRoute, f.userID, agentUserMsg("", "Recherchiere"))
	}()
	require.Eventually(t, func() bool {
		return f.pool.QueryRow(t.Context(), `SELECT e.chat_id::text FROM harness_plugin_events e JOIN chats c ON c.id=e.chat_id WHERE c.user_id=$1 AND e.kind=$2`, f.userID, toolResultKind).Scan(&f.chatID) == nil
	}, 10*time.Second, 20*time.Millisecond)
	failTurn(t, f)
	<-done

	resp, wire := retryAnswer(t, f, chatMessages(t, f)[1].ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	_, results := toolResults(t, model.requests()[1])
	require.Contains(t, results["w1"]["result"], "https://example.org/alpha")
	require.Equal(t, interruptedCallText, results["a1"]["error"])
	last := chatMessages(t, f)[1]
	require.Equal(t, "Both [1][2].", last.Content)
	require.Len(t, last.Sources, 2)
	require.Equal(t, "https://example.org/beta", last.Sources[1].URL)
	require.EqualValues(t, 2, search.calls.Load())
	require.Equal(t, 8, f.count(t, `SELECT completion_revision FROM chat_turns WHERE chat_id=$1`, f.chatID))
	require.Zero(t, f.count(t, `SELECT count(*) FROM harness_plugin_events WHERE chat_id=$1 AND kind=$2`, f.chatID, toolResultKind))
}

// Oracle: the user's answer to a question survives a run that failed before the
// agent read it.
func TestRetryKeepsTheUsersAnswer(t *testing.T) {
	q := newQuestionFixture(t, toolTurn([3]string{"q1", "AskUserQuestion", askPeriod}), brokenStream(), agentTextTurn("Done."))
	q.ask(t)
	entry := q.pending(t)[0]
	resp, wire := q.resume(t, q.userID, answered(entry, map[string]any{"selected": []string{"Alle"}, "other": ""}))
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	messages := chatMessages(t, q.asyncAgentFixture)
	failed := messages[len(messages)-1]
	require.Equal(t, "failed", *failed.TurnStatus)
	// As if it had failed before ADK stored the answer.
	_, err := q.pool.Exec(t.Context(), `DELETE FROM adk_events WHERE session_id=$1 AND jsonb_path_exists(body,'$.content.parts[*].functionResponse.response.answers')`, q.chatID)
	require.NoError(t, err)
	resp, wire = retryAnswer(t, q.asyncAgentFixture, failed.ID)
	require.Equal(t, http.StatusOK, resp.StatusCode, wire)
	require.Contains(t, wire, "Done.")
	require.Contains(t, q.toolResult(t, "q1"), "Alle")
}
