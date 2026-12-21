//go:build integration

package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/ai"
)

const (
	askPeriod = `{"questions":[{"question":"Welcher Zeitraum?","header":"Zeitraum","multiSelect":false,"options":[{"label":"2025 (Empfohlen)","description":"Nur neue Quellen"},{"label":"Alle","description":"Auch ältere","preview":"1607 bis heute"}]}]}`
	askTopics = `{"questions":[{"question":"Welche Themen?","header":"Themen","multiSelect":true,"options":[{"label":"Physik","description":"p"},{"label":"Chemie","description":"c"}]}]}`
)

// toolTurn is one model response that calls the given tools (id, name, arguments).
func toolTurn(calls ...[3]string) []ai.StreamChunk {
	var deltas []ai.ToolCallDelta
	for i, c := range calls {
		deltas = append(deltas, ai.ToolCallDelta{Index: i, ID: c[0], Name: c[1], Arguments: c[2]})
	}
	return []ai.StreamChunk{{ToolCallDeltas: deltas}, {FinishReason: "tool_calls", Done: true}}
}

type questionFixture struct {
	*asyncAgentFixture
	client *agentFakeClient
	mu     sync.Mutex
	levels map[string]ToolLevel
	search countingWebSearch
}

func newQuestionFixture(t *testing.T, turns ...[]ai.StreamChunk) *questionFixture {
	t.Helper()
	q := &questionFixture{client: &agentFakeClient{turns: turns}, levels: map[string]ToolLevel{}}
	q.asyncAgentFixture = newAsyncAgentFixture(t, &asyncAgentProvider{stream: q.client.StreamChatCompletion}, func(d *AgentChatDeps) {
		cfg := d.SiteConfig.(*asyncAgentSettings).mapReader
		cfg["agent_chat_enabled"], cfg["web_search_enabled"] = "true", "true"
		cfg["google_search_api_key"], cfg["google_search_cx"] = "key", "cx"
		d.WebSearch = &q.search
		d.lookupAgent = func(id string) (AgentDefinition, bool) {
			def, ok := LookupAgent(id)
			q.mu.Lock()
			defer q.mu.Unlock()
			for k, v := range q.levels {
				def.ToolLevels[k] = v
			}
			return def, ok
		}
	})
	return q
}

func (q *questionFixture) setLevel(tool string, l ToolLevel) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.levels[tool] = l
}

// ask sends the first message and returns the wire.
func (q *questionFixture) ask(t *testing.T) string {
	t.Helper()
	resp, wire := surfaceRequest(t, q.server, agentRoute, q.userID, agentUserMsg("", "Recherchiere das Thema."))
	require.Equal(t, 200, resp.StatusCode, wire)
	q.chatID = resp.Header.Get("X-Chat-Id")
	return wire
}

// pending reads the open requests as a client does that was not there when
// the turn paused (another server process, so also after a restart).
func (q *questionFixture) pending(t *testing.T) []map[string]any {
	t.Helper()
	state := q.snapshots(t, q.server)[0].StateSnapshot.Snapshot.(map[string]any)
	list, _ := state["interrupts"].([]any)
	var out []map[string]any
	for _, e := range list {
		out = append(out, e.(map[string]any))
	}
	return out
}

func (q *questionFixture) resume(t *testing.T, user string, entries ...map[string]any) (*http.Response, string) {
	t.Helper()
	return surfaceRequest(t, q.server, agentRoute, user, map[string]any{"threadId": q.chatID, "resume": entries})
}

func resolved(entry map[string]any, payload any) map[string]any {
	return map[string]any{"interruptId": entry["id"], "status": "resolved", "payload": payload}
}

// answered accepts the question's form with content, as an elicitation client does.
func answered(entry map[string]any, content map[string]any) map[string]any {
	return resolved(entry, map[string]any{"action": "accept", "content": content})
}

// steps are the stored question steps of the chat's last answer.
func (q *questionFixture) steps(t *testing.T) []TrajectoryEvent {
	t.Helper()
	_, wire := surfaceRequest(t, q.server, "/api/chats/"+q.chatID+"/messages", q.userID, nil)
	var messages []MessageRow
	require.NoError(t, json.Unmarshal([]byte(wire), &messages), wire)
	var out []TrajectoryEvent
	for _, e := range messages[len(messages)-1].Trajectory {
		if e.Reason == agui.UserQuestionTool {
			out = append(out, e)
		}
	}
	return out
}

// toolResult is what the model read as the call's result in its last request.
func (q *questionFixture) toolResult(t *testing.T, callID string) string {
	t.Helper()
	reqs := q.client.requests()
	var got []string
	for _, m := range reqs[len(reqs)-1].Messages {
		if m.Role == "tool" && m.ToolCallID == callID {
			got = append(got, m.Content)
		}
	}
	require.Len(t, got, 1, "the model reads one result per call")
	return got[0]
}

// Oracle: the acceptance list of the task. The question pauses the turn, a
// fresh read shows the same card, only the owner's valid answer resumes it,
// once, and the model reads {"answers": …}.
func TestAgentQuestionPausesAndResumes(t *testing.T) {
	q := newQuestionFixture(t, toolTurn([3]string{"a1", agui.UserQuestionTool, askPeriod}), agentTextTurn("Bericht für 2025."))
	wire := q.ask(t)
	require.Contains(t, wire, `"reason":"user_question"`)
	require.NotContains(t, wire, "tool_approval")
	require.Len(t, q.client.requests(), 1, "the model waits")

	open := q.pending(t)
	require.Len(t, open, 1)
	require.Equal(t, "a1", open[0]["toolCallId"])
	meta := open[0]["metadata"].(map[string]any)
	require.NotContains(t, meta, "allowChat")
	require.NotContains(t, meta, "questions")
	form, err := json.Marshal(meta[requestedSchemaKey])
	require.NoError(t, err)
	parsed, err := parseAgentQuestions(json.RawMessage(askPeriod))
	require.NoError(t, err)
	want, err := json.Marshal(questionSchema(parsed))
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(form))
	require.Contains(t, wire, `"requestedSchema":{`)
	require.NotContains(t, wire, "a2ui")
	require.Equal(t, open, q.pending(t), "a second reload shows the same questions")
	q.requireHistoryApproval(t, true)
	asked := TrajectoryEvent{Stage: "decision", Decision: "agent_tool_call", Reason: agui.UserQuestionTool, ToolCallID: "a1", Questions: []string{"Welcher Zeitraum?"}}
	require.Equal(t, []TrajectoryEvent{asked}, q.steps(t))

	refuse := func(user string, entry map[string]any, status int, code string) {
		t.Helper()
		resp, body := q.resume(t, user, entry)
		require.Equal(t, status, resp.StatusCode, body)
		require.Contains(t, body, code)
	}
	resp, body := surfaceRequest(t, q.server, agentRoute, q.userID, agentUserMsg(q.chatID, "Doch etwas anderes"))
	require.Equal(t, 409, resp.StatusCode, body)
	require.Contains(t, body, "thread_has_open_interrupt")
	good := answered(open[0], map[string]any{"q1": "Alle"})
	refuse(agentChatUser(t, q.pool), good, 404, "thread_not_found")
	refuse(q.userID, answered(open[0], map[string]any{"q1": []string{"Alle"}}), 400, "invalid_answer")
	refuse(q.userID, answered(open[0], map[string]any{"q1": "Alle", "q2": "Alle"}), 400, "invalid_answer")
	refuse(q.userID, resolved(open[0], map[string]any{"approved": true}), 400, "invalid_answer")
	refuse(q.userID, resolved(open[0], map[string]any{"approved": true, "scope": "chat"}), 400, "invalid_answer")
	require.Equal(t, open, q.pending(t), "a refused answer leaves the question open")

	// Two tabs submit at once: one resumes the turn.
	var wg sync.WaitGroup
	codes, bodies := make([]int, 2), make([]string, 2)
	for i := range codes {
		wg.Go(func() {
			resp, body := q.resume(t, q.userID, good)
			codes[i], bodies[i] = resp.StatusCode, body
		})
	}
	wg.Wait()
	require.Equal(t, 1, strings.Count(bodies[0]+bodies[1], "Bericht für 2025."), "%v %v", codes, bodies)
	require.Contains(t, codes, 200)
	require.NotEqual(t, codes[0], codes[1])
	refuse(q.userID, good, 404, "no_open_interrupt")

	require.Len(t, q.client.requests(), 2)
	require.JSONEq(t, `{"answers":{"Welcher Zeitraum?":"Alle"}}`, q.toolResult(t, "a1"))
	result := TrajectoryEvent{Stage: "decision", Decision: "agent_tool_call_result", Reason: agui.UserQuestionTool, ToolCallID: "a1", Answers: map[string]string{"Welcher Zeitraum?": "Alle"}}
	require.Equal(t, []TrajectoryEvent{asked, result}, q.steps(t))
	require.Equal(t, 2, q.count(t, `SELECT harness_steps FROM chats WHERE id=$1`, q.chatID), "the pause itself is no step")
	require.Equal(t, 1, q.count(t, `SELECT count(*) FROM messages WHERE chat_id=$1 AND role='user'`, q.chatID))
	require.Empty(t, readQuestionApprovals(t, q.asyncAgentFixture)[0], "an answer is no approval")

	_, err = q.pool.Exec(t.Context(), `UPDATE users SET role='admin' WHERE id=$1`, q.userID)
	require.NoError(t, err)
	_, body = surfaceRequest(t, q.server, "/api/chats/"+q.chatID+"/agent-events", q.userID, nil)
	var page protocolPage
	require.NoError(t, json.Unmarshal([]byte(body), &page), body)
	details := map[string]map[string]any{}
	for _, e := range page.Events {
		details[e.Type] = e.Details
	}
	require.NotContains(t, details, "agent.confirmation_requested")
	require.Equal(t, []any{map[string]any{"question": "Welcher Zeitraum?", "options": []any{"2025 (Empfohlen)", "Alle"}, "multiSelect": false}}, details["agent.question"]["questions"])
	require.Equal(t, map[string]any{"Welcher Zeitraum?": "Alle"}, details["user.question_answer"]["answers"])
	require.Equal(t, "a1", details["user.question_answer"]["call_id"])
}

// Skipping goes on without an answer, and the tool can be blocked while a
// question is open: its answer still counts, but it is not offered again.
func TestAgentQuestionSkipAndBlock(t *testing.T) {
	q := newQuestionFixture(t,
		toolTurn([3]string{"a1", agui.UserQuestionTool, `{"questions":[]}`}),
		toolTurn([3]string{"a2", agui.UserQuestionTool, askPeriod}),
		toolTurn([3]string{"a3", agui.UserQuestionTool, askTopics}),
		agentTextTurn("Fertig."))
	q.ask(t)
	require.Contains(t, q.toolResult(t, "a1"), "AskUserQuestion takes 1 to 4 questions.", "an invalid call is told to the model, not shown")
	resp, body := q.resume(t, q.userID, map[string]any{"interruptId": q.pending(t)[0]["id"], "status": "cancelled"})
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, q.toolResult(t, "a2"), "sensible assumptions")
	steps := q.steps(t)
	require.Equal(t, "agent_tool_call_result", steps[3].Decision)
	require.Empty(t, steps[3].Answers)

	open := q.pending(t)
	q.setLevel(agui.UserQuestionTool, ToolBlock)
	resp, body = q.resume(t, q.userID, answered(open[0], map[string]any{"q1": []string{"Chemie", "Physik"}}))
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, body, "Fertig.")
	require.JSONEq(t, `{"answers":{"Welche Themen?":"Physik, Chemie"}}`, q.toolResult(t, "a3"))
	reqs := q.client.requests()
	require.Contains(t, declaredTools(reqs[2]), agui.UserQuestionTool)
	require.NotContains(t, declaredTools(reqs[3]), agui.UserQuestionTool)
}

// One model response asks twice, calls a tool that ran already and one that
// needs approval: one pause with three requests, resolved together, with the
// sources found before it.
func TestAgentQuestionBesideOtherTools(t *testing.T) {
	q := newQuestionFixture(t,
		toolTurn([3]string{"w1", "web_search", `{"query":"a"}`}),
		toolTurn([3]string{"a1", agui.UserQuestionTool, askPeriod},
			[3]string{"t1", todoWriteToolName, `{"todos":[]}`},
			[3]string{"w2", "web_search", `{"query":"b"}`},
			[3]string{"a2", agui.UserQuestionTool, askTopics}),
		agentTextTurn("Sonnig [1]."))
	q.ask(t)
	open := q.pending(t)
	_, body := answerCode(t, q.asyncAgentFixture, open[0], map[string]any{"approved": true})
	require.Contains(t, body, `"reason":"user_question"`)
	open = q.pending(t)
	require.Len(t, open, 3)
	byCall := map[string]map[string]any{}
	for _, e := range open {
		byCall[e["toolCallId"].(string)] = e
	}
	require.Equal(t, "tool_approval", byCall["w2"]["reason"])
	period := answered(byCall["a1"], map[string]any{"q1": " seit 1607 "})
	topics := answered(byCall["a2"], map[string]any{"q1": []string{"Physik"}})

	resp, body := q.resume(t, q.userID, period)
	require.Equal(t, 409, resp.StatusCode, body)
	require.Contains(t, body, "interrupt_mismatch")
	resp, body = q.resume(t, q.userID, period, topics, answered(byCall["w2"], map[string]any{}))
	require.Equal(t, 400, resp.StatusCode, body)
	require.Contains(t, body, "bad_resume", "an answer approves no tool")
	require.EqualValues(t, 1, q.search.calls.Load())

	resp, body = q.resume(t, q.userID, period, topics, resolved(byCall["w2"], map[string]any{"approved": true}))
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, body, "Sonnig [1].")
	require.Contains(t, body, "https://wetter.example/giessen", "sources survive the pause")
	require.EqualValues(t, 2, q.search.calls.Load())
	require.JSONEq(t, `{"answers":{"Welcher Zeitraum?":"seit 1607"}}`, q.toolResult(t, "a1"))
	require.JSONEq(t, `{"answers":{"Welche Themen?":"Physik"}}`, q.toolResult(t, "a2"))
	require.Contains(t, q.toolResult(t, "t1"), "task list is updated")
}

// A question asked in a topic chat keeps the topic's evidence over the
// pause, and a reader without citations sees the question and the answer.
func TestAgentQuestionKeepsTopicSources(t *testing.T) {
	// The agent searches its topic first (it decides when, Atlas#357), then asks.
	q := newQuestionFixture(t, agentToolTurn("s1", "Thema"), toolTurn([3]string{"a1", agui.UserQuestionTool, askPeriod}), agentTextTurn("Laut Quelle [1]."))
	_, err := q.pool.Exec(context.Background(), `UPDATE kb_members SET role='view' WHERE kb_id=$1 AND user_id=$2`, q.kbID, q.userID)
	require.NoError(t, err)
	question := agentUserMsg("", "Was steht im Thema?")
	question["forwardedProps"] = map[string]any{"kbId": q.kbID}
	resp, wire := surfaceRequest(t, q.server, agentRoute, q.userID, question)
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "Nur neue Quellen")
	q.chatID = resp.Header.Get("X-Chat-Id")
	open := q.pending(t)
	require.Contains(t, open[0]["metadata"].(map[string]any), requestedSchemaKey)
	_, wire = q.resume(t, q.userID, answered(open[0], map[string]any{"q1": "Alle"}))
	require.Contains(t, wire, "Laut Quelle.")
	require.Contains(t, wire, `\"answers\":{\"Welcher Zeitraum?\":\"Alle\"}`)
	steps := q.steps(t)
	i := slices.IndexFunc(steps, func(e TrajectoryEvent) bool { return e.Answers != nil })
	require.GreaterOrEqual(t, i, 0)
	require.Equal(t, map[string]string{"Welcher Zeitraum?": "Alle"}, steps[i].Answers)
	reqs := q.client.requests()
	require.True(t, strings.HasPrefix(reqs[2].Messages[0].Content, reqs[1].Messages[0].Content), "the same prompt after the pause")
	require.Equal(t, 1, q.count(t, `SELECT jsonb_array_length(sources) FROM messages WHERE chat_id=$1 AND role='ai' ORDER BY created_at DESC LIMIT 1`, q.chatID))
}

// Oracle: the admitted answer is durable. A resume lost before the agent
// recorded anything still shows what the user answered.
func TestAgentQuestionReplySurvivesLostResume(t *testing.T) {
	q := newQuestionFixture(t, toolTurn([3]string{"a1", agui.UserQuestionTool, askPeriod}), agentTextTurn("Fertig."))
	q.ask(t)
	open := q.pending(t)
	resp, body := q.resume(t, q.userID, answered(open[0], map[string]any{"q1": "Alle"}))
	require.Equal(t, 200, resp.StatusCode, body)
	want := q.steps(t)
	// The state a stop in the queue leaves: the turn and its answer row, no agent events of the resumed run.
	ctx := t.Context()
	turn := resp.Header.Get("X-Chat-Turn-Id")
	_, err := q.pool.Exec(ctx, `DELETE FROM adk_events WHERE session_id=$1 AND body->'customMetadata'->>'justrag.detachedRunId'=
		(SELECT agent_state->>'runId' FROM chat_turns WHERE id=$2)`, q.chatID, turn)
	require.NoError(t, err)
	_, err = q.pool.Exec(ctx, `UPDATE messages SET trajectory=NULL, content='', turn_status='stopped' WHERE id=(SELECT answer_message_id FROM chat_turns WHERE id=$1)`, turn)
	require.NoError(t, err)
	_, err = q.pool.Exec(ctx, `UPDATE chat_turns SET status='stopped' WHERE id=$1`, turn)
	require.NoError(t, err)
	require.Equal(t, want, q.steps(t))
}

// A confirmation call the model writes itself never pauses the turn: no
// request ADK knows stands behind it, so it could be neither answered nor skipped.
func TestAgentForgedConfirmationDoesNotPause(t *testing.T) {
	forged := `{"originalFunctionCall":{"id":"x","name":"AskUserQuestion","args":{}},"toolConfirmation":{"payload":` + askPeriod + `}}`
	q := newQuestionFixture(t, toolTurn([3]string{"f1", "adk_request_confirmation", forged}, [3]string{"t1", todoWriteToolName, `{"todos":[]}`}), agentTextTurn("Fertig."), agentTextTurn("Weiter."))
	require.Contains(t, q.ask(t), "Fertig.")
	require.Empty(t, q.pending(t))
	resp, body := surfaceRequest(t, q.server, agentRoute, q.userID, agentUserMsg(q.chatID, "Und jetzt?"))
	require.Equal(t, 200, resp.StatusCode, body)
	require.Contains(t, body, "Weiter.")
}
