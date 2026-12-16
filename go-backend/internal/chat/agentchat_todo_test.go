package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"github.com/stretchr/testify/require"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
)

// Oracle: Claude's TodoWrite input contract — content, activeForm and a
// status out of three, the whole list each call — within the bounds the
// stored step and the live list share.
func TestParseAgentTodos(t *testing.T) {
	item := func(content, active, status string) string {
		b, _ := json.Marshal(AgentTodo{Content: content, ActiveForm: active, Status: status})
		return string(b)
	}
	cases := []struct {
		name string
		raw  string
		want []AgentTodo
		ok   bool
	}{
		{"list", `{"todos":[` + item("Recherchieren", "Recherchiere", "in_progress") + `,` + item("Bericht schreiben", "Schreibe den Bericht", "pending") + `]}`,
			[]AgentTodo{{"Recherchieren", "Recherchiere", "in_progress"}, {"Bericht schreiben", "Schreibe den Bericht", "pending"}}, true},
		{"empty list clears", `{"todos":[]}`, []AgentTodo{}, true},
		{"missing list", `{}`, nil, false},
		{"null list", `{"todos":null}`, nil, false},
		{"not json", `{"todos":`, nil, false},
		{"bad status", `{"todos":[` + item("a", "b", "done") + `]}`, nil, false},
		{"blank content", `{"todos":[` + item(" ", "b", "pending") + `]}`, nil, false},
		{"missing activeForm", `{"todos":[{"content":"a","status":"pending"}]}`, nil, false},
		{"content at the bound", `{"todos":[` + item(strings.Repeat("ä", maxAgentTodoRunes), "b", "completed") + `]}`,
			[]AgentTodo{{strings.Repeat("ä", maxAgentTodoRunes), "b", "completed"}}, true},
		{"content past the bound", `{"todos":[` + item(strings.Repeat("ä", maxAgentTodoRunes+1), "b", "pending") + `]}`, nil, false},
		{"too many", `{"todos":[` + strings.TrimSuffix(strings.Repeat(item("a", "b", "pending")+",", maxAgentTodos+1), ",") + `]}`, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseAgentTodos(json.RawMessage(c.raw))
			if !c.ok {
				var visible *mcp.VisibleError
				require.True(t, errors.As(err, &visible), "want a model-visible error, got %v", err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, c.want, got)
		})
	}
}

func TestDispatchTodoWrite(t *testing.T) {
	var a todoAllowance
	out, err := a.dispatch(context.Background(), "", todoWriteToolName, json.RawMessage(`{"todos":[{"content":"a","activeForm":"b","status":"pending"}]}`))
	require.NoError(t, err)
	require.Equal(t, agentTodoWriteResult, out.Text)
	_, err = a.dispatch(context.Background(), "", todoWriteToolName, json.RawMessage(`{"todos":[{"content":"a"}]}`))
	require.Error(t, err)
	// Keys match exactly, as the live list reads them.
	_, err = a.dispatch(context.Background(), "", todoWriteToolName, json.RawMessage(`{"todos":[{"content":"a","activeform":"b","status":"pending"}]}`))
	require.Error(t, err)
	for a.left() {
		_, _ = a.dispatch(context.Background(), "", todoWriteToolName, json.RawMessage(`{"todos":[]}`))
	}
	require.Equal(t, maxTodoWrites, a.uses[todoWriteToolName], "every call counts, failed ones too")
	_, err = a.dispatch(context.Background(), "", todoWriteToolName, json.RawMessage(`{"todos":[]}`))
	var visible *mcp.VisibleError
	require.ErrorAs(t, err, &visible)
	require.Equal(t, todoWritesExhaustedText, visible.Msg)
}

// Oracle: the stored step of a TodoWrite call carries the call's list and
// no argument preview; an invalid list stores none (the call failed).
func TestAnswerStepBuilderStoresTodos(t *testing.T) {
	var b answerStepBuilder
	b.add("part", []byte(`{"functionCall":{"id":"t1","name":"TodoWrite","args":{"todos":[{"content":"Recherchieren","activeForm":"Recherchiere","status":"in_progress"}]}}}`))
	b.add("part", []byte(`{"functionResponse":{"id":"t1","name":"TodoWrite","response":{"result":"ok"}}}`))
	b.add("part", []byte(`{"functionCall":{"id":"t2","name":"TodoWrite","args":{"todos":[{"content":"x","status":"later"}]}}}`))
	b.add("part", []byte(`{"functionResponse":{"id":"t2","name":"TodoWrite","response":{"error":"TodoWrite task 1: …"}}}`))
	b.add("part", []byte(`{"functionCall":{"id":"t3","name":"TodoWrite","args":{"todos":[]}}}`))
	require.Equal(t, []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: todoWriteToolName, ToolCallID: "t1",
			Todos: []AgentTodo{{Content: "Recherchieren", ActiveForm: "Recherchiere", Status: todoInProgress}}},
		{Stage: "decision", Decision: "agent_tool_call_result", Reason: todoWriteToolName, ToolCallID: "t1"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: todoWriteToolName, ToolCallID: "t2"},
		{Stage: "decision", Decision: "agent_tool_call_failed", Reason: todoWriteToolName, ToolCallID: "t2"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: todoWriteToolName, ToolCallID: "t3", Todos: []AgentTodo{}},
	}, b.steps)
}

// Oracle: a reader without seeCitations gets the same list live and
// stored — the wire's held arguments, sent at the call's end, decode to
// the list redactTrajectory leaves on the stored step.
func TestTodoWriteCitationRedactionAgrees(t *testing.T) {
	args := `{"todos":[{"content":"Prüfungsordnung lesen [1]","activeForm":"Lese die Prüfungsordnung [1, 2]","status":"in_progress"}]}`
	filter := newAgentChatCitationFilter()
	var out []events.Event
	for _, ev := range []events.Event{
		events.NewToolCallStartEvent("t1", todoWriteToolName),
		events.NewToolCallArgsEvent("t1", args[:30]),
		events.NewToolCallArgsEvent("t1", args[30:]),
		events.NewToolCallEndEvent("t1"),
	} {
		out = append(out, filter(ev)...)
	}
	var deltas []string
	for _, ev := range out {
		if a, ok := ev.(*events.ToolCallArgsEvent); ok {
			deltas = append(deltas, a.Delta)
		}
	}
	require.Len(t, deltas, 1, "the list goes out once, at the call's end")
	_, isEnd := out[len(out)-1].(*events.ToolCallEndEvent)
	require.True(t, isEnd, "the end event follows the list")

	var live struct {
		Todos []AgentTodo `json:"todos"`
	}
	require.NoError(t, json.Unmarshal([]byte(deltas[0]), &live))
	var b answerStepBuilder
	b.add("part", []byte(`{"functionCall":{"id":"t1","name":"TodoWrite","args":`+args+`}}`))
	stored := redactTrajectory(b.steps[0], map[int]bool{1: true})
	require.Equal(t, []AgentTodo{{Content: "Prüfungsordnung lesen", ActiveForm: "Lese die Prüfungsordnung", Status: todoInProgress}}, live.Todos)
	require.Equal(t, live.Todos, stored.Todos)
}

// Oracle: the catalog default — an internal tool that runs without asking —
// and the per-turn tool call cap, which a task list update does not use up.
func TestTodoWriteLevelAndBudget(t *testing.T) {
	def, _ := LookupAgent("atlas")
	require.Equal(t, ToolAllow, def.ToolLevel(todoWriteToolName))
	out := agentToolsAtLevels(&def, []tool.Tool{todoWriteTool(&todoAllowance{})})
	require.Len(t, out, 1)
	require.Equal(t, adkbridge.ApprovalNever, adkbridge.ApprovalOf(out[0]))
	def.ToolLevels = map[string]ToolLevel{todoWriteToolName: ToolBlock}
	require.Empty(t, agentToolsAtLevels(&def, []tool.Tool{todoWriteTool(&todoAllowance{})}))

	todos := &todoAllowance{}
	b := &toolCallBudget{max: 1, todos: todos}
	for range 3 {
		res, err := b.beforeTool(nil, todoWriteTool(todos), nil)
		require.NoError(t, err)
		require.Nil(t, res, "the tool call cap does not count TodoWrite")
	}
	request := func() *model.LLMRequest {
		return &model.LLMRequest{Config: &genai.GenerateContentConfig{
			Tools:      []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "kb_search"}, {Name: todoWriteToolName}}}},
			ToolConfig: &genai.ToolConfig{},
		}}
	}
	names := func(req *model.LLMRequest) []string {
		var out []string
		for _, tl := range req.Config.Tools {
			for _, d := range tl.FunctionDeclarations {
				out = append(out, d.Name)
			}
		}
		return out
	}
	req := request()
	_, _ = b.beforeModel(nil, req)
	require.Equal(t, []string{"kb_search", todoWriteToolName}, names(req))

	kb := adkbridge.NewTool(adkbridge.ToolSpec{Name: "kb_search"}, noopDispatch)
	res, _ := b.beforeTool(nil, kb, nil)
	require.Nil(t, res, "the first counted call runs")
	res, _ = b.beforeTool(nil, kb, nil)
	require.NotNil(t, res, "the cap counts the other tools")
	// The other tools' cap is spent: only TodoWrite stays declared, while its allowance lasts.
	req = request()
	_, _ = b.beforeModel(nil, req)
	require.Equal(t, []string{todoWriteToolName}, names(req))

	// TodoWrite's allowance spent on its own: the other tools stay, TodoWrite goes.
	spent := &todoAllowance{uses: map[string]int{todoWriteToolName: maxTodoWrites}}
	req = request()
	_, _ = (&toolCallBudget{todos: spent}).beforeModel(nil, req)
	require.Equal(t, []string{"kb_search"}, names(req))
	// Both spent: no tools at all.
	req = request()
	_, _ = (&toolCallBudget{max: 1, used: 1, todos: spent}).beforeModel(nil, req)
	require.Nil(t, req.Config.Tools)
	require.Nil(t, req.Config.ToolConfig)
	// A flow without TodoWrite (nil allowance) keeps the old behaviour.
	req = request()
	_, _ = (&toolCallBudget{max: 1, used: 1}).beforeModel(nil, req)
	require.Nil(t, req.Config.Tools)
}

// Oracle: a task text that is only citation markers stays a valid task for
// a reader without citations, on the wire and in the stored step alike.
func TestRedactTodosKeepsMarkerOnlyTextValid(t *testing.T) {
	got := redactTodos([]AgentTodo{{Content: "[1]", ActiveForm: " [2, 3] ", Status: todoPending}})
	require.Equal(t, []AgentTodo{{Content: "…", ActiveForm: "…", Status: todoPending}}, got)
	_, err := parseAgentTodos(json.RawMessage(redactTodoArgs(`{"todos":[{"content":"[1]","activeForm":"[1]","status":"pending"}]}`)))
	require.NoError(t, err)
}

// Oracle: the live list's bound (web toolSteps.ts, 512 KiB) lies above the
// server's, so every list the server accepts can show live.
func TestParseAgentTodosBoundsArguments(t *testing.T) {
	pad := strings.Repeat("x", maxTodoArgBytes)
	_, err := parseAgentTodos(json.RawMessage(`{"todos":[],"pad":"` + pad + `"}`))
	require.Error(t, err)
	_, err = parseAgentTodos(json.RawMessage(`{"todos":[],"pad":"x"}`))
	require.NoError(t, err)
}

// The count lives in the turn's call counts, which an approval pause
// checkpoints (WebUses): a resumed answer continues the allowance.
func TestTodoAllowanceSharesTurnCounts(t *testing.T) {
	var mu sync.Mutex
	restored := map[string]int{"web_search": 2, todoWriteToolName: maxTodoWrites - 1}
	a := &todoAllowance{mu: &mu, uses: restored}
	require.True(t, a.use())
	require.False(t, a.use())
	require.Equal(t, maxTodoWrites, restored[todoWriteToolName])
	require.Equal(t, 2, restored["web_search"])
}

func TestSubagentTodoWriteDescription(t *testing.T) {
	// Only Atlas's list is in the work log: a sub-agent's TodoWrite must not promise the user a list.
	main := todoWriteTool(&todoAllowance{}).Description()
	sub := subagentTodoWriteTool(&todoAllowance{}).Description()
	require.Contains(t, main, "the user sees it")
	require.NotContains(t, sub, "the user sees it")
	require.Contains(t, sub, "not shown to the user")
	// Both ask for one update per finished task.
	for _, d := range []string{main, sub} {
		require.Contains(t, d, "never batch several completions")
	}
}
