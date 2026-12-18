//go:build integration

package chat

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/ai"
)

// Oracle: Atlas offers TodoWrite in a chat without a topic, runs it
// without asking, and the reloaded answer's steps carry the list each call
// set (answerSteps over the stored ADK events) — what the live log showed.
func TestIndependentAgentTodoWrite(t *testing.T) {
	plan := `{"todos":[{"content":"Quellen suchen","activeForm":"Sucht Quellen","status":"in_progress"},{"content":"Bericht schreiben","activeForm":"Schreibt den Bericht","status":"pending"}]}`
	done := `{"todos":[{"content":"Quellen suchen","activeForm":"Sucht Quellen","status":"completed"},{"content":"Bericht schreiben","activeForm":"Schreibt den Bericht","status":"completed"}]}`
	todoTurn := func(id, args string) []ai.StreamChunk {
		return []ai.StreamChunk{
			{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: todoWriteToolName, Arguments: args}}},
			{FinishReason: "tool_calls", Done: true},
		}
	}
	client := &agentFakeClient{turns: [][]ai.StreamChunk{todoTurn("t1", plan), todoTurn("t2", done), agentTextTurn("Fertig.")}}
	f := newAsyncAgentFixture(t, &asyncAgentProvider{stream: client.StreamChatCompletion}, func(d *AgentChatDeps) {
		d.SiteConfig.(*asyncAgentSettings).mapReader["agent_chat_enabled"] = "true"
		d.SiteConfig.(*asyncAgentSettings).enabled.Store(false)
	})
	resp, wire := surfaceRequest(t, f.server, "/api/agents/atlas/agui/chat", f.userID, agentUserMsg("", "Plane und arbeite ab."))
	require.Equal(t, 200, resp.StatusCode, wire)
	require.Contains(t, wire, "Fertig.")
	require.NotContains(t, wire, "tool_approval", "TodoWrite runs without asking")
	reqs := client.requests()
	require.Len(t, reqs, 3)
	var offered []string
	for _, tl := range reqs[0].Tools {
		offered = append(offered, tl.Function.Name)
	}
	require.Contains(t, offered, todoWriteToolName)

	_, wire = surfaceRequest(t, f.server, "/api/chats/"+resp.Header.Get("X-Chat-Id")+"/messages", f.userID, nil)
	var messages []struct {
		Role       string            `json:"role"`
		Trajectory []TrajectoryEvent `json:"trajectory"`
	}
	require.NoError(t, json.Unmarshal([]byte(wire), &messages), wire)
	var lists [][]AgentTodo
	for _, m := range messages {
		for _, e := range m.Trajectory {
			if e.Decision == "agent_tool_call" && e.Reason == todoWriteToolName {
				lists = append(lists, e.Todos)
			}
		}
	}
	var want [][]AgentTodo
	for _, raw := range []string{plan, done} {
		todos, err := parseAgentTodos(json.RawMessage(raw))
		require.NoError(t, err)
		want = append(want, todos)
	}
	require.Equal(t, want, lists)
}

// withoutTodoWrite is the model request's tools other than TodoWrite, Agent,
// the file tools and AskUserQuestion, which Atlas offers in every chat.
func withoutTodoWrite(tools []ai.ChatTool) []ai.ChatTool {
	var out []ai.ChatTool
	for _, t := range tools {
		// The topic tools are offered in every agent chat too (Atlas#357).
		if n := t.Function.Name; n != todoWriteToolName && n != agentToolName && n != agui.UserQuestionTool && !skillFileTool(n) && !workspaceTool(n) &&
			n != "kb_search" && !topicTool(n) {
			out = append(out, t)
		}
	}
	return out
}
