package chat

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/adk/v2/workflow"
)

// The oracle is the step list the agent chat UI folds into rows: one call
// event per tool call id with its outcome after it, skills as their own
// steps, consecutive thinking joined into one reasoning step, and nothing
// for the framework's own calls or a paused call's suspension.
func TestAnswerStepBuilder(t *testing.T) {
	var b answerStepBuilder
	add := func(kind, payload string) { b.add(kind, []byte(payload)) }
	paused := fmt.Sprintf("tool %q: %s", "web_search", tool.ErrConfirmationRequired)

	add("skill", `"werktage"`)
	add("skill", `"werktage"`)
	add("part", `{"thought":true,"text":"Ich suche "}`)
	add("part", `{"thought":true,"text":"im Web."}`)
	add("part", `{"functionCall":{"id":"c1","name":"web_search","args":{"query":"Wetter Gießen"}}}`)
	add("part", `{"functionResponse":{"id":"c1","name":"web_search","response":{"error":`+fmt.Sprintf("%q", paused)+`}}}`)
	add("part", `{"functionCall":{"id":"x","name":"`+toolconfirmation.FunctionCallName+`","args":{}}}`)
	add("part", `{"functionCall":{"id":"c1","name":"web_search","args":{"query":"Wetter Gießen"}}}`)
	add("part", `{"functionResponse":{"id":"c1","name":"web_search","response":{"result":"…"}}}`)
	add("part", `{"thought":true,"text":"Jetzt die Seite."}`)
	add("part", `{"thought":true,"text":"  "}`)
	add("part", `{"functionCall":{"id":"c2","name":"web_fetch","args":{"url":"https://go.dev/doc"}}}`)
	add("part", `{"functionResponse":{"id":"c2","name":"web_fetch","response":{"error":"denied"}}}`)
	add("part", `{"functionCall":{"id":"c3","name":"code_exec","args":{"code":"print(1)","query":"im Code"}}}`)
	add("part", `{"functionCall":{"id":"c4","name":"load_skill","args":{"name":"werktage"}}}`)
	add("part", `{"functionResponse":{"id":"zz","name":"kb_search","response":{"result":"orphan"}}}`)

	require.Equal(t, []TrajectoryEvent{
		{Stage: AgentSkillLoadStage, Step: 1, Query: "werktage"},
		{Stage: trajectoryStageReasoning, Text: "Ich suche im Web."},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "web_search", Query: "Wetter Gießen", ToolCallID: "c1"},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "web_search", ToolCallID: "c1"},
		{Stage: trajectoryStageReasoning, Text: "Jetzt die Seite."},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "web_fetch", Query: "https://go.dev/doc", ToolCallID: "c2"},
		{Stage: "decision", Decision: "agent_tool_call_failed", Reason: "web_fetch", ToolCallID: "c2"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "code_exec", ToolCallID: "c3"},
	}, b.steps)
}

// Thinking is bounded per answer: the text that overflows is cut with an
// ellipsis and later thinking is dropped.
func TestAnswerStepBuilderBoundsThinking(t *testing.T) {
	var b answerStepBuilder
	b.think(strings.Repeat("ä", maxThinkingRunes-2))
	b.add("part", []byte(`{"functionCall":{"id":"c1","name":"web_search","args":{"query":"q"}}}`))
	b.think("abcd")
	b.think("später")
	b.add("part", []byte(`{"functionCall":{"id":"c2","name":"web_search","args":{"query":"q"}}}`))
	b.think("noch mehr")
	b.think("und mehr")
	require.Len(t, b.steps, 5)
	require.Equal(t, "ab…", b.steps[2].Text)
	// A stretch past the bound is still marked, once.
	require.Equal(t, TrajectoryEvent{Stage: trajectoryStageReasoning, Text: "…"}, b.steps[4])
}

// The oracle is the resume payload agui writes for a dead end: an action is
// the chosen one, a cancel leaves the action empty, and an answer to a
// question the builder never saw asked is no step.
func TestAnswerStepBuilderRecordsDeadEndAnswers(t *testing.T) {
	var b answerStepBuilder
	add := func(payload string) { b.add("part", []byte(payload)) }
	ask := func(id, reason string) {
		add(`{"functionCall":{"id":"` + id + `","name":"` + workflow.WorkflowInputFunctionCallName + `","args":{"interruptId":"` + id + `","payload":{"reason":"` + reason + `"}}}}`)
	}
	answer := func(id, payload string) {
		add(`{"functionResponse":{"id":"` + id + `","name":"` + workflow.WorkflowInputFunctionCallName + `","response":{"payload":` + payload + `}}}`)
	}
	ask("i1", "no_evidence")
	answer("i1", `{"actionId":"web"}`)
	answer("i1", `{"actionId":"web"}`)
	ask("i2", "no_files")
	answer("i2", `{"cancelled":true}`)
	answer("i3", `{"actionId":"web"}`)

	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: AgentInputDecision, Reason: "no_evidence", Query: "web"},
		{Stage: "decision", Decision: AgentInputDecision, Reason: "no_files"},
	}, b.steps)
}
