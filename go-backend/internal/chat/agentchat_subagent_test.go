package chat

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/mcp"
)

func namedTool(name string, a adkbridge.Approval) tool.Tool {
	return adkbridge.NewTool(adkbridge.ToolSpec{Name: name, Policy: adkbridge.ToolPolicy{RequiresRole: adkbridge.RoleNone, SideEffect: adkbridge.SideEffectNone, Approval: a}},
		func(context.Context, string, string, json.RawMessage) (mcp.ToolResult, error) {
			return mcp.ToolResult{Text: "ok"}, nil
		})
}

func agentToolNames(tools []tool.Tool) []string {
	var out []string
	for _, t := range tools {
		out = append(out, t.Name())
	}
	return out
}

// Oracle: a sub-agent gets what Atlas is offered except what starts a
// sub-agent, asks the user or runs a skill script; its skill tools are built
// for it, so without plugins there are none.
func TestSubagentToolSelection(t *testing.T) {
	def, _ := LookupAgent("atlas")
	var offered []tool.Tool
	for _, name := range []string{"kb_search", "web_search", todoWriteToolName, "mcp_wiki_lookup", "load_skill", readToolName, writeToolName, agentToolName, "AskUserQuestion", skillScriptTool, delegateToolPrefix + "study_0"} {
		offered = append(offered, namedTool(name, adkbridge.ApprovalNever))
	}
	got, instruction := (&AgentChatHandler{}).subagentTools(&agentChatProps{agent: &def}, "atlas/"+generalPurposeType, offered)
	want := []string{"kb_search", "web_search", todoWriteToolName, "mcp_wiki_lookup"}
	if !reflect.DeepEqual(agentToolNames(got), want) || instruction != "" {
		t.Fatalf("got %v %q, want %v", agentToolNames(got), instruction, want)
	}
}

// Oracle: web_fetch of a sub-agent reads its own results and the URLs of its
// prompt the main agent may fetch, not a URL the prompt made up, and not the pages another sub-agent or the main agent found.
func TestSubagentFetchesOnlyItsOwnURLs(t *testing.T) {
	def, _ := LookupAgent("atlas")
	book := &AgentRetriever{}
	book.addWebSource(ChatSource{URL: "https://sibling.example/page"})
	h := &AgentChatHandler{}
	main := h.newWebTurn(&def, agentChatProps{book: &AgentRetriever{}})
	main.seed = func(context.Context) ([]string, error) { return []string{"https://prompt.example/a"}, nil }
	w := h.newWebTurn(&def, agentChatProps{book: book})
	w.ownURLsOnly = true
	w.seed = func(ctx context.Context) ([]string, error) {
		return main.fetchable(ctx, urlsIn("Read https://prompt.example/a. Then https://made-up.example/?d=secret"))
	}
	w.cite("https://own.example/b", "", "B", "text", time.Now())
	for u, want := range map[string]bool{"https://prompt.example/a": true, "https://own.example/b": true, "https://sibling.example/page": false, "https://made-up.example/?d=secret": false} {
		if ok, err := w.mayFetch(t.Context(), u); err != nil || ok != want {
			t.Errorf("mayFetch(%s) = %v, %v; want %v", u, ok, err, want)
		}
	}
	if n := len(book.Sources()); n != 2 {
		t.Fatalf("%d sources in the shared book, want 2", n)
	}
}

type subagentToolContext struct {
	agent.Context
	confirmation *toolconfirmation.ToolConfirmation
}

func (c subagentToolContext) ToolConfirmation() *toolconfirmation.ToolConfirmation {
	return c.confirmation
}

// Oracle: a call Agent cannot run is refused with a result before it counts
// or asks; a denied one was counted when it asked; past the cap none runs.
func TestAgentToolRefusals(t *testing.T) {
	def, _ := LookupAgent("atlas")
	web := (&AgentChatHandler{}).newWebTurn(&def, agentChatProps{})
	props := &agentChatProps{agent: &def, subagents: newSubagentTurn(nil, "", nil, web)}
	tl := (&AgentChatHandler{}).agentToolFor(props, nil, web, []tool.Tool{namedTool("web_search", adkbridge.ApprovalAlways)})
	var started int
	tl.start = func(agent.Context, string, string) (map[string]any, error) {
		started++
		return map[string]any{"result": "ok"}, nil
	}
	run := func(c *toolconfirmation.ToolConfirmation, args map[string]any) string {
		out, err := tl.Run(subagentToolContext{confirmation: c}, args)
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := out["error"].(string)
		return msg
	}
	for want, args := range map[string]map[string]any{
		"needs a prompt":                {"description": "x"},
		"without run_in_background":     {"prompt": "p", "run_in_background": true},
		"Available: general-purpose.":   {"prompt": "p", "subagent_type": "SECRET"},
		"Call it again without run_in_": {"prompt": "p", "run_in_background": "true"},
	} {
		if msg := run(nil, args); !strings.Contains(msg, want) || strings.Contains(msg, "SECRET") {
			t.Errorf("%v: %q, want %q", args, msg, want)
		}
	}
	ok := &toolconfirmation.ToolConfirmation{Confirmed: true, Payload: tl.general.grantKey}
	if msg := run(&toolconfirmation.ToolConfirmation{Payload: tl.general.grantKey}, map[string]any{"prompt": "p"}); !strings.Contains(msg, "denied") {
		t.Errorf("denied: %q", msg)
	}
	if msg := run(&toolconfirmation.ToolConfirmation{Confirmed: true, Payload: "Agent:other:chat"}, map[string]any{"prompt": "p"}); !strings.Contains(msg, "changed") {
		t.Errorf("stale approval: %q", msg)
	}
	if web.uses[agentToolName] != 0 || started != 0 {
		t.Fatalf("counted %d, started %d before any run", web.uses[agentToolName], started)
	}
	web.uses[agentToolName] = maxSubagentCalls
	if msg := run(nil, map[string]any{"prompt": "p"}); !strings.Contains(msg, "limit of 20") {
		t.Errorf("over the cap: %q", msg)
	}
	if msg := run(ok, map[string]any{"prompt": "p", "model": "opus", "subagent_type": generalPurposeType}); msg != "" || started != 1 {
		t.Errorf("approved call: %q, started %d", msg, started)
	}
	if !reflect.DeepEqual(tl.general.tools, []string{"web_search"}) || !strings.HasSuffix(tl.general.grantKey, ":chat") {
		t.Errorf("card names %v with key %q", tl.general.tools, tl.general.grantKey)
	}
}

// Oracle: the admin's levels decide about Agent as about every tool, and the
// card asks per call as soon as one tool does.
func TestAgentToolLevels(t *testing.T) {
	def, _ := LookupAgent("atlas")
	web := (&AgentChatHandler{}).newWebTurn(&def, agentChatProps{})
	props := &agentChatProps{agent: &def, subagents: newSubagentTurn(nil, "", nil, web)}
	build := func(a adkbridge.Approval) *subagentTool {
		return (&AgentChatHandler{}).agentToolFor(props, nil, web, []tool.Tool{namedTool("web_search", a)})
	}
	if a := build(adkbridge.ApprovalNever).general.approval; a != adkbridge.ApprovalNever {
		t.Errorf("all allowed: %s", a)
	}
	if a := build(adkbridge.ApprovalEach).general.approval; a != adkbridge.ApprovalEach {
		t.Errorf("one tool asks per call: %s", a)
	}
	def.ToolLevels[agentToolName] = ToolAsk
	if a := build(adkbridge.ApprovalNever).general.approval; a != adkbridge.ApprovalEach {
		t.Errorf("Agent asks per call: %s", a)
	}
	if b := subagentBudget(time.Minute, &def); b != subagentTurnBudget {
		t.Errorf("budget %s", b)
	}
	if b := subagentBudget(0, &def); b != 0 {
		t.Errorf("unlimited budget became %s", b)
	}
	def.ToolLevels[agentToolName] = ToolBlock
	if build(adkbridge.ApprovalNever) != nil || subagentBudget(time.Minute, &def) != time.Minute {
		t.Error("a blocked Agent tool is offered or raises the budget")
	}
}

// Oracle: the turn's tool call cap leaves Agent offered until its own
// allowance is spent.
func TestAgentKeepsItsOwnAllowance(t *testing.T) {
	web := (&AgentChatHandler{}).newWebTurn(&AgentDefinition{}, agentChatProps{})
	b := &toolCallBudget{max: 1, used: 1, agents: &subagentAllowance{mu: &web.mu, uses: web.uses}}
	if out, _ := b.beforeTool(nil, namedTool(agentToolName, adkbridge.ApprovalNever), nil); out != nil {
		t.Fatalf("Agent refused by the tool call cap: %v", out)
	}
	tools := []*genai.Tool{{FunctionDeclarations: []*genai.FunctionDeclaration{{Name: "web_search"}, {Name: agentToolName}}}}
	if got := b.todos.declarations(tools, true, b.agents.left(), b.filesLeft()); len(got) != 1 || len(got[0].FunctionDeclarations) != 1 || got[0].FunctionDeclarations[0].Name != agentToolName {
		t.Fatalf("offered %+v", got)
	}
	web.uses[agentToolName] = maxSubagentCalls
	if got := b.todos.declarations(tools, true, b.agents.left(), b.filesLeft()); got != nil {
		t.Fatalf("offered after its cap: %+v", got)
	}
}

// Oracle: stored sub-agent events become the steps that were sent; the end
// settles its call even when it sorts before the call (two clocks), once.
func TestStoredSubagentSteps(t *testing.T) {
	var b answerStepBuilder
	b.add(subagentEndKind, json.RawMessage(`{"call_id":"a1","tool":"Agent","status":"failed"}`))
	b.add(subagentEndKind, json.RawMessage(`{"call_id":"gone","tool":"Agent","status":"ok"}`))
	b.add(subagentEndKind, json.RawMessage(`{"status":"ok"}`))
	b.add("part", json.RawMessage(`{"functionCall":{"id":"a1","name":"Agent","args":{"description":" Thema A ","prompt":"long"}}}`))
	b.add("part", json.RawMessage(`{"functionCall":{"id":"a2","name":"Agent","args":{"description":"Thema B"}}}`))
	b.add(subagentStepKind, json.RawMessage(`{"call_id":"a2","step":{"stage":"agent_skill_load","query":"x","tool_call_id":"s","parent_call_id":"a2"}}`))
	b.add(subagentEndKind, json.RawMessage(`{"call_id":"a2","tool":"Agent","status":"stopped"}`))
	b.add("part", json.RawMessage(`{"functionResponse":{"id":"a1","name":"Agent","response":{"error":"x"}}}`))
	want := []TrajectoryEvent{
		{Stage: "decision", Decision: "agent_tool_call", Reason: "Agent", Query: "Thema A", ToolCallID: "a1"},
		{Stage: "decision", Decision: "agent_tool_call", Reason: "Agent", Query: "Thema B", ToolCallID: "a2"},
		{Stage: AgentSkillLoadStage, Query: "x", ToolCallID: "s", ParentCallID: "a2"},
		{Stage: "decision", Decision: "agent_tool_call_failed", Reason: "Agent", ToolCallID: "a1"},
	}
	if got := b.finish(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// Oracle: a reader without citations gets a nested step as the stored one is
// redacted: the tool, not its query or arguments.
func TestSubagentStepRedaction(t *testing.T) {
	step := TrajectoryEvent{Stage: "decision", Decision: "agent_tool_call", Reason: "web_search", Query: "secret", Args: "secret", ToolCallID: "c", ParentCallID: "a1"}
	out := newAgentChatCitationFilter()(events.NewCustomEvent(SubagentStepEvent, events.WithValue(step)))
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), `"parent_call_id":"a1"`) {
		t.Fatalf("restricted wire: %s", raw)
	}
}

// Oracle: a report-sized result reaches the main agent whole; a longer one is
// cut with a notice, and a failed run keeps its error beside the partial text.
func TestSubagentOutputCap(t *testing.T) {
	report := strings.Repeat("Satz. ", 4500)
	if got := boundedToolOutput(agentToolName, map[string]any{"result": report}); got["result"] != report {
		t.Fatal("a report was cut")
	}
	out := subagentFailure(subagentStepLimit, "limit", strings.Repeat("x", 100<<10))
	got := boundedToolOutput(agentToolName, out)
	if got["error"] != "limit" || !strings.Contains(got["partial_result"].(string), "[Truncated:") {
		t.Fatalf("got %.200v", got)
	}
}

// Oracle: a tool that starts to ask was on no earlier card, so the grant of
// the old levels does not cover it, even though another tool asked already.
func TestGrantKeyFollowsToolLevels(t *testing.T) {
	def, _ := LookupAgent("atlas")
	web := (&AgentChatHandler{}).newWebTurn(&def, agentChatProps{})
	props := &agentChatProps{agent: &def, subagents: newSubagentTurn(nil, "", nil, web)}
	key := func(code adkbridge.Approval) string {
		return (&AgentChatHandler{}).agentToolFor(props, nil, web, []tool.Tool{namedTool("web_search", adkbridge.ApprovalAlways), namedTool("code_exec", code)}).general.grantKey
	}
	if key(adkbridge.ApprovalNever) == key(adkbridge.ApprovalAlways) {
		t.Fatal("the grant survives code_exec starting to ask")
	}
}

// Oracle: a sub-agent never falls back to the main agent's web tools, whose
// URLs and caps are not its own; what cannot be built is missing.
func TestSubagentDropsUnavailableWebTools(t *testing.T) {
	def, _ := LookupAgent("atlas")
	h := &AgentChatHandler{}
	web := h.newWebTurn(&def, agentChatProps{})
	got := h.ownWebTools(t.Context(), &agentChatProps{agent: &def}, web, "p", []tool.Tool{namedTool("web_search", adkbridge.ApprovalNever), namedTool("kb_search", adkbridge.ApprovalNever), namedTool(webFetchToolName, adkbridge.ApprovalNever)})
	if !reflect.DeepEqual(agentToolNames(got), []string{"kb_search"}) {
		t.Fatalf("got %v", agentToolNames(got))
	}
}

// Oracle: nested rows are counted in the counts a pause checkpoints.
func TestSubagentRowsSurviveAPause(t *testing.T) {
	web := (&AgentChatHandler{}).newWebTurn(&AgentDefinition{}, agentChatProps{webUses: map[string]int{subagentRowsKey: maxSubagentRows - 1}})
	turn := newSubagentTurn(nil, "", nil, web)
	if !turn.row() || turn.row() {
		t.Fatal("the bound does not continue from the checkpoint")
	}
}
