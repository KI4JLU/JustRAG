//go:build integration

package chat

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/ai"
)

// The oracle is the step list answerStepBuilder makes of the stored events:
// the query must read this chat's ADK parts and skill loads since the
// question, in time order, and nothing of another chat.
func TestAnswerStepsReadsTheTurnsCalls(t *testing.T) {
	ctx := t.Context()
	provider := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Hello!")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: provider.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	request, stream := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg("", "Wetter?"))
	require.Equal(t, 200, request.StatusCode, stream)
	id := request.Header.Get("X-Chat-Id")

	at := time.Now().UTC().Add(time.Second)
	insert := func(eventID string, offset time.Duration, body string) {
		_, err := f.pool.Exec(ctx, `INSERT INTO adk_events(app_name,user_id,session_id,id,ts,body) VALUES($1,$2,$3,$4,$5,$6::jsonb)`,
			agentChatApp, f.userID, id, eventID, at.Add(offset), body)
		require.NoError(t, err)
	}
	insert("a", 0, `{"content":{"role":"model","parts":[{"text":"x"},{"thought":true,"text":"Ich suche."},{"thought":"yes","text":"no"},{"functionCall":{"id":"c1","name":"web_search","args":{"query":"Wetter"}}}]}}`)
	insert("b", time.Millisecond, `{"content":{"parts":[{"functionResponse":{"id":"c1","name":"web_search","response":{"result":"ok"}}}]}}`)
	insert("d", -time.Millisecond, `{"output":"node","content":{"role":"model","parts":[{"text":"node"}]}}`)
	insert("c", 2*time.Millisecond, `{"content":"not parts"}`)
	_, err := f.pool.Exec(ctx, `INSERT INTO harness_plugin_events(chat_id,actor,kind,details,ts) VALUES($1,'atlas','agent.skill_load','{"skill":"wetter"}',$2)`, id, at.Add(-time.Millisecond))
	require.NoError(t, err)

	steps, err := answerSteps(ctx, f.pool, id, nil)
	require.NoError(t, err)
	require.Equal(t, []TrajectoryEvent{
		{Stage: AgentSkillLoadStage, Step: 1, Query: "wetter"},
		{Stage: trajectoryStageReasoning, Text: "Ich suche."},
		{Stage: AgentNoteStage, Text: "Hello!\n\nx", ToolCallID: "c1"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "web_search", Query: "Wetter", ToolCallID: "c1"},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "web_search", ToolCallID: "c1"},
	}, steps)

	other, err := answerSteps(ctx, f.pool, f.chatID, nil)
	require.NoError(t, err)
	require.Empty(t, other)
}

// The oracle is the rule in pausedWorkedSQL: a resumed answer carries the
// time of the latest earlier run for the same question — which already
// counts the runs before it, text written before the pause or not — not
// another question's, not a later answer's.
func TestPausedWorkedMsSumsThePausedRuns(t *testing.T) {
	ctx := t.Context()
	provider := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Hello!")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: provider.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	request, stream := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg("", "Wetter?"))
	require.Equal(t, 200, request.StatusCode, stream)
	id := request.Header.Get("X-Chat-Id")
	var question string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT id::text FROM messages WHERE chat_id=$1 AND role='user'`, id).Scan(&question))
	at := time.Now().UTC().Add(time.Minute)
	answer := func(offset time.Duration, content string, ms int64, parent *string) string {
		var aid string
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO messages(chat_id,role,content,parent_message_id,trajectory,created_at)
			VALUES($1,'ai',$2,$3,jsonb_build_array(jsonb_build_object('stage','agent_worked','duration_ms',$4::bigint)),$5) RETURNING id::text`,
			id, content, parent, ms, at.Add(offset)).Scan(&aid))
		return aid
	}
	answer(0, "", 1500, &question)                       // paused run
	answer(time.Second, "", 1900, &question)             // resumed, paused again: 1500 + 400
	answer(2*time.Second, "Ich suche.", 2200, &question) // resumed, wrote text, paused again: the latest
	answer(3*time.Second, "", 5000, nil)                 // no parent: another question
	current := answer(4*time.Second, "", 0, &question)
	answer(5*time.Second, "", 4000, &question) // after the answer: not counted

	ms, err := pausedWorkedMs(ctx, f.pool, current)
	require.NoError(t, err)
	require.Equal(t, int64(2200), ms)
}

// The oracle is the stored events of each turn: a stopped answer that wrote
// no steps reads its own turn's calls — not the next question's — with the
// time its turn ran; a running one reads its calls so far, with no time yet.
func TestFillUnsettledStepsReadsTheTurnsEvents(t *testing.T) {
	ctx := t.Context()
	provider := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Hello!")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: provider.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
	})
	request, stream := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg("", "Wetter?"))
	require.Equal(t, 200, request.StatusCode, stream)
	id := request.Header.Get("X-Chat-Id")
	at := time.Now().UTC().Add(time.Minute)
	message := func(role, status string, offset time.Duration) string {
		var mid string
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO messages(chat_id,role,content,turn_status,created_at)
			VALUES($1,$2,'',NULLIF($3,''),$4) RETURNING id::text`, id, role, status, at.Add(offset)).Scan(&mid))
		return mid
	}
	event := func(eventID string, offset time.Duration, body string) {
		_, err := f.pool.Exec(ctx, `INSERT INTO adk_events(app_name,user_id,session_id,id,ts,body) VALUES($1,$2,$3,$4,$5,$6::jsonb)`,
			agentChatApp, f.userID, id, eventID, at.Add(offset), body)
		require.NoError(t, err)
	}
	q2 := message("user", "", 0)
	stopped := message("ai", "stopped", time.Millisecond)
	event("s1", 2*time.Millisecond, `{"content":{"parts":[{"functionCall":{"id":"c1","name":"web_search","args":{"query":"Wetter"}}}]}}`)
	_, err := f.pool.Exec(ctx, `INSERT INTO chat_turns(user_id,chat_id,question_message_id,answer_message_id,client_request_id,kind,
		owner_token,status,started_at,finished_at,deadline_at,lease_until,completion_revision)
		VALUES ($1,$2,$3,$4,gen_random_uuid()::text,'agent',gen_random_uuid(),'stopped',$5,$6,$6,$6,99)`,
		f.userID, id, q2, stopped, at, at.Add(3*time.Second))
	require.NoError(t, err)
	message("user", "", 10*time.Second)
	running := message("ai", "running", 10*time.Second+time.Millisecond)
	event("r1", 11*time.Second, `{"content":{"parts":[{"functionCall":{"id":"c2","name":"web_fetch","args":{"url":"https://example.org"}}}]}}`)

	messages, err := f.messages.GetChatMessages(ctx, id)
	require.NoError(t, err)
	require.NoError(t, f.messages.fillUnsettledSteps(ctx, id, messages))
	byID := map[string][]TrajectoryEvent{}
	for _, m := range messages {
		byID[m.ID] = m.Trajectory
	}
	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "web_search", Query: "Wetter", ToolCallID: "c1"},
		{Stage: AgentWorkedStage, DurationMs: 3000},
	}, byID[stopped])
	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "web_fetch", Query: "https://example.org", ToolCallID: "c2"},
	}, byID[running])
}
