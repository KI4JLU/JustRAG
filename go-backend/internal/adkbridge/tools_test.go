package adkbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/chatpolicy"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
)

type recorder struct {
	kbID string
	args map[string]any
	n    int
}

func (r *recorder) dispatch(_ context.Context, kbID, _ string, args json.RawMessage) (mcp.ToolResult, error) {
	r.n++
	r.kbID = kbID
	_ = json.Unmarshal(args, &r.args)
	return mcp.ToolResult{Text: "ok"}, nil
}

func runWithScope(t *testing.T, sc Scope, turns [][]ai.StreamChunk, tools ...tool.Tool) []*session.Event {
	t.Helper()
	r := newRunner(t, &fakeClient{turns: turns}, tools, session.InMemoryService())
	ctx := WithScope(context.Background(), sc)
	var evs []*session.Event
	for ev, err := range r.Run(ctx, sc.UserID, "s1", genai.NewContentFromText("go", genai.RoleUser), runCfg()) {
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, ev)
	}
	return evs
}

// toolOutcome reports whether the run asked for a confirmation and returns
// the error result the model saw for the named tool.
func toolOutcome(evs []*session.Event, name string) (asked bool, refusal string) {
	for _, ev := range evs {
		if ev.Content == nil || ev.Partial {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.FunctionCall != nil && p.FunctionCall.Name == toolconfirmation.FunctionCallName {
				asked = true
			}
			if p.FunctionResponse != nil && p.FunctionResponse.Name == name {
				refusal, _ = p.FunctionResponse.Response["error"].(string)
			}
		}
	}
	return asked, refusal
}

// A call the scope can never run is refused before approval: the user is
// not asked to approve something that would fail anyway. A viewer can
// never run a KB write.
func TestRoleRefusalPrecedesApproval(t *testing.T) {
	rec := &recorder{}
	imp := NewTool(ToolSpec{Name: "confluence_import", Policy: PolicyFor("confluence_import")}, rec.dispatch)
	evs := runWithScope(t, Scope{UserID: "u", KBID: "kb", Role: "view"},
		[][]ai.StreamChunk{toolTurn("c1", "confluence_import", `{"spaceKey":"X"}`), textTurn("done")}, imp)
	asked, refusal := toolOutcome(evs, "confluence_import")
	if asked || !strings.Contains(refusal, "requires role edit") || rec.n != 0 {
		t.Fatalf("asked=%v refusal=%q n=%d", asked, refusal, rec.n)
	}
}

func TestPrivilegeRefusalPrecedesApproval(t *testing.T) {
	rec := &recorder{}
	ws := NewTool(ToolSpec{Name: "sql_query", Policy: PolicyFor("sql_query")}, rec.dispatch)
	evs := runWithScope(t, Scope{UserID: "u", KBID: "kb", Role: "owner"},
		[][]ai.StreamChunk{toolTurn("c1", "sql_query", `{"code":"x"}`), textTurn("done")}, ws)
	asked, refusal := toolOutcome(evs, "sql_query")
	if asked || !strings.Contains(refusal, "is privileged") || rec.n != 0 {
		t.Fatalf("asked=%v refusal=%q n=%d", asked, refusal, rec.n)
	}
}

func TestDispatchOverridesModelKBID(t *testing.T) {
	rec := &recorder{}
	search := NewTool(ToolSpec{Name: "kb_search", Policy: PolicyFor("kb_search")}, rec.dispatch)
	runWithScope(t, Scope{UserID: "u", KBID: "kb-mine", ChatID: "chat-1", Role: "view"},
		[][]ai.StreamChunk{toolTurn("c1", "kb_search", `{"query":"q","kb_id":"kb-victim","chat_id":"other"}`), textTurn("done")},
		search)
	if rec.n != 1 || rec.kbID != "kb-mine" || rec.args["kb_id"] != "kb-mine" || rec.args["chat_id"] != "chat-1" {
		t.Fatalf("n=%d dispatched kb=%q args=%v", rec.n, rec.kbID, rec.args)
	}
}

func TestDispatchWithoutScopeFails(t *testing.T) {
	rec := &recorder{}
	tl := NewTool(ToolSpec{Name: "kb_search", Policy: PolicyFor("kb_search")}, rec.dispatch).(*dispatchTool)
	if _, err := tl.dispatchChecked(context.Background(), map[string]any{"query": "q"}); err != ErrNoScope {
		t.Fatalf("err = %v", err)
	}
}

// TestKBWriteFollowsAddSources pins the KB-write gate: the edit role AND the
// addSources capability. A viewer never writes — not even with a scope that
// claims addSources (CapabilitiesFor never grants it to view; the role
// floor is the second line) — an editor or owner without the capability
// may not, and a scope without capabilities (zero value) fails closed.
//
// Oracle: the recorder's dispatch count, written out by hand per case from
// the rule "a KB write needs edit and addSources; viewers never add".
func TestKBWriteFollowsAddSources(t *testing.T) {
	withAdd := kbaccess.Capabilities{SeeSources: true, AddSources: true}
	cases := []struct {
		name string
		sc   Scope
		ok   bool
	}{
		{"viewer_without_add", Scope{UserID: "u", KBID: "kb", Role: "view"}, false},
		{"viewer_with_add", Scope{UserID: "u", KBID: "kb", Role: "view", Capabilities: withAdd}, false},
		{"editor_without_add", Scope{UserID: "u", KBID: "kb", Role: "edit", Capabilities: kbaccess.Capabilities{SeeSources: true, ManageSources: true}}, false},
		{"editor_with_add", Scope{UserID: "u", KBID: "kb", Role: "edit", Capabilities: withAdd}, true},
		{"owner_zero_capabilities", Scope{UserID: "u", KBID: "kb", Role: "owner"}, false},
		{"no_role_with_add", Scope{UserID: "u", KBID: "kb", Capabilities: withAdd}, false},
	}
	for _, tc := range cases {
		for _, tool := range []string{"confluence_import", "library_add_to_kb"} {
			rec := &recorder{}
			imp := NewTool(ToolSpec{Name: tool, Policy: PolicyFor(tool)}, rec.dispatch).(*dispatchTool)
			_, err := imp.dispatchChecked(WithScope(context.Background(), tc.sc), map[string]any{"spaceKey": "X"})
			if tc.ok != (err == nil) || tc.ok != (rec.n == 1) {
				t.Errorf("%s/%s: err=%v dispatched=%d, want ok=%v", tc.name, tool, err, rec.n, tc.ok)
			}
			if !tc.ok && !errors.Is(err, ErrForbiddenTool) {
				t.Errorf("%s/%s: err=%v, want ErrForbiddenTool", tc.name, tool, err)
			}
		}
	}
}

func TestPrivilegedToolNeedsFlag(t *testing.T) {
	rec := &recorder{}
	ce := NewTool(ToolSpec{Name: "sql_query", Policy: PolicyFor("sql_query")}, rec.dispatch).(*dispatchTool)
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "owner"})
	if _, err := ce.dispatchChecked(ctx, map[string]any{}); err == nil {
		t.Fatal("privileged tool ran without AllowPrivileged")
	}
	if rec.n != 0 {
		t.Fatal("dispatched despite privilege gate")
	}
}

func TestPolicyDefaults(t *testing.T) {
	for name, want := range map[string]ToolPolicy{
		"code_exec":         {SideEffect: SideEffectNone, RequiresRole: RoleNone, Approval: ApprovalAlways},
		"kb_search":         {SideEffect: SideEffectNone, RequiresRole: "view", Approval: ApprovalNever},
		"web_search":        {SideEffect: SideEffectExternalRead, RequiresRole: RoleNone, Approval: ApprovalAlways},
		"web_fetch":         {SideEffect: SideEffectExternalRead, RequiresRole: RoleNone, Approval: ApprovalAlways},
		"confluence_import": {SideEffect: SideEffectKBWrite, RequiresRole: "edit", RequiresCapability: "addSources", Approval: ApprovalAlways},
		"library_add_to_kb": {SideEffect: SideEffectKBWrite, RequiresRole: "edit", RequiresCapability: "addSources", Approval: ApprovalAlways},
		"unknown_remote":    {SideEffect: SideEffectExternalWrite, RequiresRole: "edit", Approval: ApprovalAlways},
	} {
		if got := PolicyFor(name); got != want {
			t.Errorf("%s: got %+v want %+v", name, got, want)
		}
	}
}

func TestRoleAtLeast(t *testing.T) {
	cases := []struct {
		have, need string
		ok         bool
	}{{"view", "view", true}, {"view", "edit", false}, {"owner", "admin", true}, {"", "view", false}, {"bogus", "view", false}}
	for _, c := range cases {
		if RoleAtLeast(c.have, c.need) != c.ok {
			t.Errorf("RoleAtLeast(%q,%q) != %v", c.have, c.need, c.ok)
		}
	}
}

func TestRoleAtLeastFailsClosedOnUnknownNeed(t *testing.T) {
	if RoleAtLeast("owner", "") || RoleAtLeast("owner", "bogus") {
		t.Fatal("unknown need must never be met")
	}
}

func TestZeroPolicyDefaultsToPolicyFor(t *testing.T) {
	d := NewTool(ToolSpec{Name: "confluence_import"}, (&recorder{}).dispatch).(*dispatchTool)
	if d.spec.Policy != PolicyFor("confluence_import") {
		t.Fatalf("policy = %+v", d.spec.Policy)
	}
}

func TestToolWithoutPolicyStillRequestsApproval(t *testing.T) {
	rec := &recorder{}
	imp := NewTool(ToolSpec{Name: "confluence_import"}, rec.dispatch)
	runWithScope(t, Scope{UserID: "u", KBID: "kb", Role: "owner"},
		[][]ai.StreamChunk{toolTurn("c1", "confluence_import", `{"spaceKey":"X"}`), textTurn("done")}, imp)
	if rec.n != 0 {
		t.Fatal("dispatched without approval")
	}
}

func TestUnknownApprovalValueTreatedAsAlways(t *testing.T) {
	rec := &recorder{}
	tl := NewTool(ToolSpec{Name: "x", Policy: ToolPolicy{SideEffect: SideEffectNone, RequiresRole: "view", Approval: "bogus"}}, rec.dispatch)
	runWithScope(t, Scope{UserID: "u", KBID: "kb", Role: "owner"},
		[][]ai.StreamChunk{toolTurn("c1", "x", `{}`), textTurn("done")}, tl)
	if rec.n != 0 {
		t.Fatal("dispatched despite unrecognised approval value")
	}
}

// bridgeOnlyTools have policies but are no registered built-ins: the KB
// write actions and the agent chat's web_fetch.
var bridgeOnlyTools = map[string]bool{"confluence_import": true, "library_add_to_kb": true, "web_fetch": true, "topic_search": true, "recommend_topic": true}

// TestBuiltinPoliciesCoverKnownTools pins builtinPolicies against
// chatpolicy.KnownAnswerTools, which internal/mcp/builtin's cross-check test
// pins against the real registry (both directions). Going through chatpolicy
// avoids importing internal/chat or internal/app.
func TestBuiltinPoliciesCoverKnownTools(t *testing.T) {
	known := map[string]bool{}
	for _, n := range chatpolicy.KnownAnswerTools {
		known[n] = true
		if _, ok := builtinPolicies[n]; !ok {
			t.Errorf("built-in %q has no entry in builtinPolicies", n)
		}
	}
	for n := range builtinPolicies {
		if !known[n] && !bridgeOnlyTools[n] {
			t.Errorf("builtinPolicies key %q names no built-in tool", n)
		}
	}
}

func failingDispatch(err error) DispatchFunc {
	return func(context.Context, string, string, json.RawMessage) (mcp.ToolResult, error) {
		return mcp.ToolResult{}, err
	}
}

// Dispatch failures carry internal detail (DB, provider, network); the
// result goes to the model and is streamed to the client, so it is opaque.
func TestDispatchErrorIsOpaque(t *testing.T) {
	tl := NewTool(ToolSpec{Name: "kb_search"}, failingDispatch(errors.New("pq: password authentication failed for user secret"))).(*dispatchTool)
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"})
	if got := tl.result(ctx, map[string]any{"query": "q"}); got["error"] != "tool failed" || len(got) != 1 {
		t.Fatalf("result = %v", got)
	}
}

func TestPolicyRefusalStaysModelVisible(t *testing.T) {
	imp := NewTool(ToolSpec{Name: "confluence_import"}, (&recorder{}).dispatch).(*dispatchTool)
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"})
	got, _ := imp.result(ctx, map[string]any{"spaceKey": "X"})["error"].(string)
	if !strings.Contains(got, "requires role edit") {
		t.Fatalf("error = %q", got)
	}
	// An editor without the capability gets the capability refusal, also
	// model-visible.
	edCtx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "edit"})
	if got, _ := imp.result(edCtx, map[string]any{"spaceKey": "X"})["error"].(string); !strings.Contains(got, "requires the addSources permission") {
		t.Fatalf("editor error = %q", got)
	}
	if got, _ := imp.result(context.Background(), map[string]any{})["error"].(string); got != ErrNoScope.Error() {
		t.Fatalf("no-scope error = %q", got)
	}
}

func TestUnknownToolStaysModelVisible(t *testing.T) {
	tl := NewTool(ToolSpec{Name: "kb_search"}, failingDispatch(fmt.Errorf("%w: %q (kb=kb)", mcp.ErrUnknownTool, "kb_search"))).(*dispatchTool)
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"})
	if got, _ := tl.result(ctx, map[string]any{})["error"].(string); !strings.Contains(got, "unknown tool") {
		t.Fatalf("error = %q", got)
	}
}

func TestWebSearchNeedsNoPrivilegeButApproval(t *testing.T) {
	rec := &recorder{}
	ws := NewTool(ToolSpec{Name: "web_search", Policy: PolicyFor("web_search")}, rec.dispatch).(*dispatchTool)
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"}) // AllowPrivileged false
	if _, err := ws.checkPolicy(ctx); err != nil {
		t.Fatalf("web_search refused without privilege: %v", err)
	}
	if PolicyFor("web_search").Approval != ApprovalAlways {
		t.Fatal("web_search must stay approval-always")
	}
}

func TestVisibleErrorReachesModel(t *testing.T) {
	ctx := WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"})
	wrapped := fmt.Errorf("mcp: kb_search: %w", &mcp.VisibleError{Msg: "sandbox busy", Err: errors.New("pod 10.0.0.1 full")})
	tl := NewTool(ToolSpec{Name: "kb_search"}, failingDispatch(wrapped)).(*dispatchTool)
	if got := tl.result(ctx, map[string]any{"query": "q"}); got["error"] != "sandbox busy" {
		t.Fatalf("result = %v", got)
	}
	empty := NewTool(ToolSpec{Name: "kb_search"}, failingDispatch(&mcp.VisibleError{Err: errors.New("x")})).(*dispatchTool)
	if got := empty.result(ctx, map[string]any{"query": "q"}); got["error"] != "tool failed" {
		t.Fatalf("empty Msg result = %v", got)
	}
	plain := NewTool(ToolSpec{Name: "kb_search"}, failingDispatch(errors.New("boom"))).(*dispatchTool)
	if got := plain.result(ctx, map[string]any{"query": "q"}); got["error"] != "tool failed" {
		t.Fatalf("plain result = %v", got)
	}
}

func TestCodeExecNeedsNoRole(t *testing.T) {
	sc := Scope{UserID: "u"}
	ctx := WithScope(context.Background(), sc)
	rec := &recorder{}
	ce := NewTool(ToolSpec{Name: "code_exec", Policy: PolicyFor("code_exec")}, rec.dispatch).(*dispatchTool)
	if _, err := ce.dispatchChecked(ctx, map[string]any{"code": "x"}); err != nil || rec.n != 1 {
		t.Fatalf("code_exec err=%v n=%d", err, rec.n)
	}
	kb := NewTool(ToolSpec{Name: "kb_search", Policy: PolicyFor("kb_search")}, rec.dispatch).(*dispatchTool)
	if _, err := kb.dispatchChecked(ctx, map[string]any{"query": "q"}); !errors.Is(err, ErrForbiddenTool) {
		t.Fatalf("kb_search err = %v", err)
	}
	// An empty RequiresRole is a missing policy, not "no role needed".
	empty := NewTool(ToolSpec{Name: "code_exec", Policy: ToolPolicy{Approval: ApprovalNever}}, rec.dispatch).(*dispatchTool)
	if _, err := empty.dispatchChecked(ctx, map[string]any{}); !errors.Is(err, ErrForbiddenTool) {
		t.Fatalf("empty role err = %v", err)
	}
	acts := VisibleActions(sc, []Action{{ID: "c", Tool: "code_exec"}, {ID: "k", Tool: "kb_search"}}, []string{"code_exec", "kb_search"})
	if len(acts) != 1 || acts[0].ID != "c" || acts[0].RequiresRole != "" {
		t.Fatalf("actions = %+v", acts)
	}
}

// TestApprovalModesAndChatAllowance pins how each approval mode treats a
// stored chat allowance (the oracle is the mode's definition in policy.go):
// never runs at once, always runs on an allowance and asks without one,
// each asks even with one.
func TestApprovalModesAndChatAllowance(t *testing.T) {
	for _, tc := range []struct {
		approval  Approval
		allowance bool
		wantAsk   bool
		wantRun   bool
	}{
		{ApprovalNever, false, false, true},
		{ApprovalAlways, false, true, false},
		{ApprovalAlways, true, false, true},
		{ApprovalEach, true, true, false},
		{ApprovalEach, false, true, false},
	} {
		rec := &recorder{}
		consulted := false
		sc := Scope{UserID: "u", ChatApproval: func(context.Context, string, string) (bool, error) {
			consulted = true
			return tc.allowance, nil
		}}
		tl := NewTool(ToolSpec{Name: "web_search", Policy: PolicyFor("web_search")}, rec.dispatch)
		tl = WithApproval(tl, tc.approval)
		evs := runWithScope(t, sc, [][]ai.StreamChunk{toolTurn("c1", "web_search", `{"query":"x"}`), textTurn("done")}, tl)
		asked, _ := toolOutcome(evs, "web_search")
		if asked != tc.wantAsk || (rec.n > 0) != tc.wantRun {
			t.Errorf("%s allowance=%v: asked=%v ran=%v", tc.approval, tc.allowance, asked, rec.n > 0)
		}
		if tc.approval == ApprovalEach && consulted {
			t.Errorf("each consulted the chat allowance")
		}
	}
}

func TestWithApprovalLeavesOtherToolsAndCopies(t *testing.T) {
	orig := NewTool(ToolSpec{Name: "web_search"}, (&recorder{}).dispatch)
	changed := WithApproval(orig, ApprovalNever)
	if ApprovalOf(orig) != ApprovalAlways || ApprovalOf(changed) != ApprovalNever {
		t.Fatalf("approvals orig=%s changed=%s", ApprovalOf(orig), ApprovalOf(changed))
	}
}

// The hook gets a call's Meta under the id of the call; the model never does.
func TestResultHookSeesMeta(t *testing.T) {
	tl := NewTool(ToolSpec{Name: "calculator"}, func(context.Context, string, string, json.RawMessage) (mcp.ToolResult, error) {
		return mcp.ToolResult{Text: "report", Meta: map[string]any{mcp.MetaStdout: "printed"}}, nil
	})
	got := map[string]any{}
	ctx := WithResultHook(WithScope(context.Background(), Scope{UserID: "u", KBID: "kb", Role: "view"}),
		func(callID string, res mcp.ToolResult) { got[callID] = res.Meta[mcp.MetaStdout] })
	r := newRunner(t, &fakeClient{turns: [][]ai.StreamChunk{
		{{ToolCallDeltas: []ai.ToolCallDelta{{ID: "call-7", Name: "calculator", Arguments: `{}`}}}, {FinishReason: "tool_calls", Done: true}},
		{{Content: "ok"}, {FinishReason: "stop", Done: true}},
	}}, []tool.Tool{tl}, session.InMemoryService())
	seen := false
	for ev, err := range r.Run(ctx, "u", "s1", genai.NewContentFromText("go", genai.RoleUser), runCfg()) {
		if err != nil {
			t.Fatal(err)
		}
		if ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.FunctionResponse != nil {
				seen = true
				if len(p.FunctionResponse.Response) != 1 || p.FunctionResponse.Response["result"] != "report" {
					t.Errorf("the model sees %v", p.FunctionResponse.Response)
				}
			}
		}
	}
	if !seen || len(got) != 1 || got["call-7"] != "printed" {
		t.Errorf("hook got %v (tool ran: %v)", got, seen)
	}
}
