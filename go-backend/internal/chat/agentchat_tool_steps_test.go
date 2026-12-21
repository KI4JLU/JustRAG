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

// The file tools' rows carry their path or pattern as the step's query, as
// the live rows do (web/src/chatTurns/toolSteps.ts); Grep's pattern wins
// over its path.
func TestAnswerStepBuilderFileToolQueries(t *testing.T) {
	var b answerStepBuilder
	add := func(payload string) { b.add("part", []byte(payload)) }
	add(`{"functionCall":{"id":"r1","name":"Read","args":{"file_path":"/skills/research/references/researcher.md","offset":5}}}`)
	add(`{"functionResponse":{"id":"r1","name":"Read","response":{"result":"     5\tx"}}}`)
	add(`{"functionCall":{"id":"g1","name":"Glob","args":{"pattern":"**/*.md","path":"/skills"}}}`)
	add(`{"functionCall":{"id":"g2","name":"Grep","args":{"pattern":"needle","path":"/skills/research","-i":true}}}`)
	add(`{"functionResponse":{"id":"g2","name":"Grep","response":{"error":"No file or directory at /skills/research."}}}`)
	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "Read", Query: "/skills/research/references/researcher.md", ToolCallID: "r1"},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: "Read", ToolCallID: "r1"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "Glob", Query: "**/*.md", ToolCallID: "g1"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "Grep", Query: "needle", ToolCallID: "g2"},
		{Stage: "decision", Decision: "agent_tool_call_failed", Reason: "Grep", ToolCallID: "g2"},
	}, b.steps)
}

// The oracle is the search's arguments: an agent's kb_search names the
// topics it searched, canonical and without repeats; a topic chat's search
// has no topicIds and names none.
func TestAnswerStepBuilderSearchTopics(t *testing.T) {
	var b answerStepBuilder
	add := func(payload string) { b.add("part", []byte(payload)) }
	a, c := "0b6f2a5e-4c1d-4b7e-9a3f-1d2e3f4a5b6c", "7c8d9e0f-1a2b-4c3d-8e4f-5a6b7c8d9e0f"
	add(`{"functionCall":{"id":"s1","name":"kb_search","args":{"query":"KI-Strategie","topicIds":["` + strings.ToUpper(a) + `","` + c + `","` + a + `"]}}}`)
	add(`{"functionCall":{"id":"s2","name":"kb_search","args":{"query":"KI-Strategie"}}}`)
	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "kb_search", Query: "KI-Strategie", ToolCallID: "s1", Topics: []string{a, c}},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "kb_search", Query: "KI-Strategie", ToolCallID: "s2"},
	}, b.steps)
}

// The oracle is the stream's InterimTextEvent: text before a tool call is a
// note at that call, text after the last one is the answer and no step. The
// task list does not end a text.
func TestAnswerStepBuilderNotes(t *testing.T) {
	var b answerStepBuilder
	add := func(payload string) { b.add("part", []byte(payload)) }
	add(`{"text":"Ich suche zuerst."}`)
	add(`{"functionCall":{"id":"t1","name":"TodoWrite","args":{"todos":[]}}}`)
	add(`{"text":"Dann lese ich."}`)
	add(`{"functionCall":{"id":"c1","name":"web_search","args":{"query":"q"}}}`)
	add(`{"functionCall":{"id":"x","name":"` + toolconfirmation.FunctionCallName + `","args":{}}}`)
	add(`{"functionResponse":{"id":"c1","name":"web_search","response":{"result":"…"}}}`)
	add(`{"text":"Skill laden."}`)
	add(`{"functionCall":{"id":"s1","name":"load_skill","args":{"name":"werktage"}}}`)
	add(`{"text":"Die Antwort."}`)

	var notes []TrajectoryEvent
	for _, s := range b.finish() {
		if s.Stage == AgentNoteStage {
			notes = append(notes, s)
		}
	}
	require.Equal(t, []TrajectoryEvent{
		{Stage: AgentNoteStage, Text: "Ich suche zuerst.\n\nDann lese ich.", ToolCallID: "c1"},
		{Stage: AgentNoteStage, Text: "Skill laden.", ToolCallID: "s1"},
	}, notes)
}

// An ended answer is never empty while the agent said something.
func TestAnswerOrLastNote(t *testing.T) {
	steps := []TrajectoryEvent{{Stage: AgentNoteStage, Text: "eins"}, {Stage: AgentNoteStage, Text: "zwei"}, {Stage: "decision"}}
	text, rest := answerOrLastNote("", steps)
	require.Equal(t, "zwei", text)
	require.Equal(t, []TrajectoryEvent{{Stage: AgentNoteStage, Text: "eins"}, {Stage: "decision"}}, rest)
	require.Len(t, steps, 3)

	text, rest = answerOrLastNote("Antwort", steps)
	require.Equal(t, "Antwort", text)
	require.Equal(t, steps, rest)

	// A stopped turn's saved text is its last note.
	text, rest = answerOrLastNote("zwei ", steps)
	require.Equal(t, "zwei", text)
	require.Len(t, rest, 2)

	text, _ = answerOrLastNote("", nil)
	require.Empty(t, text)
}
