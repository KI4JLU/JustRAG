package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/codeexec"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/prompts"
)

const topicAgentStdout = "Summe: 1234.56\n"

// topicAgentRegistry holds the five allowlisted tools plus web_search, which
// the agent must never offer. code_exec returns canned stdout.
func topicAgentRegistry(t *testing.T, skip ...string) *mcp.Registry {
	t.Helper()
	reg := mcp.NewRegistry()
	schema := json.RawMessage(`{"type":"object","properties":{"code":{"type":"string"},"query":{"type":"string"}}}`)
	for _, name := range []string{"kb_search", "chunk_read", "document_outline", "calculator", "code_exec", "web_search"} {
		if slices.Contains(skip, name) {
			continue
		}
		text := name + " result"
		if name == "code_exec" {
			text = topicAgentStdout
		}
		reg.RegisterBuiltin(mcp.Tool{Name: name, Description: name, InputSchema: schema, Origin: "builtin",
			Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
				return mcp.ToolResult{Text: text}, nil
			})})
	}
	return reg
}

func topicAgentHandler(fc adkbridge.ChatClient, reg *mcp.Registry) *Handler {
	return &Handler{topicAgent: TopicAgentDeps{
		Registry: reg,
		modelFor: func(context.Context, string, string) (*adkbridge.Model, error) {
			return adkbridge.NewModel(fc, "gemma"), nil
		},
	}}
}

func topicAgentTestParams(withCode bool) topicAgentParams {
	p := topicAgentParams{
		KbID: "kb1", ChatID: "c1", UserID: "u1", Lang: "de",
		Instruction: "TOPIC PROMPT",
		Question:    "Wie hoch ist die Summe?",
		Scope:       adkbridge.Scope{UserID: "u1", KBID: "kb1", ChatID: "c1", Role: "view"},
	}
	if withCode {
		p.CodeTurn = codeexec.NewTurn("u1", nil)
		p.Manifest = "/work/in/A1_Kontoauszug.pdf.md — the document as text"
	}
	return p
}

func topicToolTurn(id, name, args string) []ai.StreamChunk {
	return []ai.StreamChunk{
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: name, Arguments: args}}},
		{FinishReason: "tool_calls", Done: true},
	}
}

type topicStep struct {
	stage, decision, reason string
	details                 map[string]any
}

type topicRecorder struct {
	mu      sync.Mutex
	content []string
	steps   []topicStep
}

func (r *topicRecorder) onContent(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.content = append(r.content, s)
}

func (r *topicRecorder) onStep(stage, decision, reason string, details map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, topicStep{stage, decision, reason, details})
}

func toolNames(req ai.ChatRequest) []string {
	var out []string
	for _, t := range req.Tools {
		out = append(out, t.Function.Name)
	}
	slices.Sort(out)
	return out
}

func TestTopicAgentStreamsTextOnce(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{{
		{Content: "Sum"}, {Content: " ok"}, {FinishReason: "stop", Done: true},
	}}}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	if !slices.Equal(rec.content, []string{"Sum", " ok"}) {
		t.Fatalf("content = %q, want [Sum  ok]", rec.content)
	}
	if res.Steps != 1 || res.ToolCalls != 0 {
		t.Fatalf("result = %+v", res)
	}
}

func TestTopicAgentRecordsCodeOutput(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		topicToolTurn("call-1", "code_exec", `{"code":"print(1)"}`),
		agentTextTurn("Die Summe ist 1234,56."),
	}}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	if len(rec.steps) != 1 {
		t.Fatalf("steps = %+v, want one", rec.steps)
	}
	st := rec.steps[0]
	if st.stage != "topic_agent_tool" || st.reason != "code_exec" {
		t.Fatalf("step = %+v", st)
	}
	if got, _ := st.details["output"].(string); got != topicAgentStdout {
		t.Fatalf("step output = %q, want %q", got, topicAgentStdout)
	}
	if got, _ := st.details["args"].(string); got != "print(1)" {
		t.Fatalf("step args = %q, want the code", got)
	}
	if !slices.Equal(res.CodeOutputs, []string{topicAgentStdout}) {
		t.Fatalf("CodeOutputs = %q", res.CodeOutputs)
	}
	if res.ToolCalls != 1 || res.Steps != 2 {
		t.Fatalf("result = %+v", res)
	}
	if strings.Join(rec.content, "") != "Die Summe ist 1234,56." {
		t.Fatalf("content = %q", rec.content)
	}
	// The step answer for the model carries the stdout.
	reqs := fc.requests()
	last := reqs[len(reqs)-1].Messages
	if !strings.Contains(last[len(last)-1].Content, "Summe: 1234.56") {
		t.Fatalf("tool result not passed to the model: %+v", last[len(last)-1])
	}
}

func TestTopicAgentToolAllowlist(t *testing.T) {
	want := []string{"calculator", "chunk_read", "code_exec", "document_outline", "kb_search"}
	for _, withCode := range []bool{true, false} {
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("ok")}}
		var rec topicRecorder
		if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
			topicAgentTestParams(withCode), rec.onContent, rec.onStep); err != nil {
			t.Fatalf("runTopicAgent(code=%v): %v", withCode, err)
		}
		exp := want
		if !withCode {
			exp = slices.DeleteFunc(slices.Clone(want), func(n string) bool { return n == "code_exec" })
		}
		if got := toolNames(fc.requests()[0]); !slices.Equal(got, exp) {
			t.Fatalf("code=%v: tools = %v, want %v", withCode, got, exp)
		}
	}
}

// A tool the registry lacks for the KB is skipped, not fatal.
func TestTopicAgentSkipsUnregisteredTool(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("ok")}}
	var rec topicRecorder
	if _, err := topicAgentHandler(fc, topicAgentRegistry(t, "calculator")).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep); err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	want := []string{"chunk_read", "code_exec", "document_outline", "kb_search"}
	if got := toolNames(fc.requests()[0]); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
}

// greedyToolClient calls kb_search whenever tools are offered and answers
// only when they are not.
type greedyToolClient struct{ agentFakeClient }

func (g *greedyToolClient) StreamChatCompletion(_ context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	g.mu.Lock()
	g.reqs = append(g.reqs, req)
	n := len(g.reqs)
	g.mu.Unlock()
	chunks := agentTextTurn("Fertig.")
	if len(req.Tools) > 0 {
		chunks = topicToolTurn("call-"+string(rune('a'+n)), "kb_search", `{"query":"x"}`)
	}
	ch := make(chan ai.StreamChunk, len(chunks))
	for _, c := range chunks {
		ch <- c
	}
	close(ch)
	return ch, nil
}

func TestTopicAgentStepLimit(t *testing.T) {
	fc := &greedyToolClient{}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	reqs := fc.requests()
	withTools := 0
	for _, r := range reqs {
		if len(r.Tools) > 0 {
			withTools++
		}
	}
	if withTools != topicAgentMaxSteps || len(reqs) != topicAgentMaxSteps+1 {
		t.Fatalf("model calls = %d (with tools %d), want %d with tools then one without", len(reqs), withTools, topicAgentMaxSteps)
	}
	if len(reqs[len(reqs)-1].Tools) != 0 {
		t.Fatal("last call still offered tools")
	}
	if strings.Join(rec.content, "") != "Fertig." {
		t.Fatalf("content = %q", rec.content)
	}
	if res.Steps != topicAgentMaxSteps+1 || res.ToolCalls != topicAgentMaxSteps {
		t.Fatalf("result = %+v", res)
	}
}

// A model that keeps calling a tool after the tools are gone is stopped:
// the call is refused and the run does not loop.
func TestTopicAgentStepLimitStopsStubbornModel(t *testing.T) {
	turns := make([][]ai.StreamChunk, 0, 20)
	for i := range 20 {
		turns = append(turns, topicToolTurn("call-"+string(rune('a'+i)), "kb_search", `{"query":"x"}`))
	}
	fc := &agentFakeClient{turns: turns}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) {
		t.Fatalf("err = %v, want errTopicAgentNoAnswer", err)
	}
	if n := len(fc.requests()); n > topicAgentMaxSteps+1 {
		t.Fatalf("model calls = %d, want at most %d", n, topicAgentMaxSteps+1)
	}
	if res.ToolCalls > topicAgentMaxSteps {
		t.Fatalf("tool calls = %d, want at most %d", res.ToolCalls, topicAgentMaxSteps)
	}
}

func TestTopicAgentErrorBeforeFirstToken(t *testing.T) {
	fc := &agentFakeClient{err: errors.New("provider down")}
	var rec topicRecorder
	_, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) {
		t.Fatalf("err = %v, want errTopicAgentNoAnswer", err)
	}
	if len(rec.content) != 0 {
		t.Fatalf("content called: %q", rec.content)
	}
}

func TestTopicAgentInstructionHasBlockAndManifest(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("ok")}}
	var rec topicRecorder
	p := topicAgentTestParams(true)
	p.Instruction = "TOPIC PROMPT with {braces} kept"
	p.History = []ai.ChatHistoryEntry{{Role: "user", Content: "Frühere Frage"}, {Role: "ai", Content: "Frühere Antwort"}}
	if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		p, rec.onContent, rec.onStep); err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	msgs := fc.requests()[0].Messages
	if len(msgs) == 0 || msgs[0].Role != "system" {
		t.Fatalf("no system message: %+v", msgs)
	}
	sys := msgs[0].Content
	for _, want := range []string{"TOPIC PROMPT with {braces} kept", prompts.TopicAgentBlock, p.Manifest} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system message lacks %q:\n%s", want, sys)
		}
	}
	if strings.Index(sys, prompts.TopicAgentBlock) > strings.Index(sys, p.Manifest) {
		t.Fatal("manifest must follow the block")
	}
	// History comes before the question, in order.
	var roles, texts []string
	for _, m := range msgs[1:] {
		roles = append(roles, m.Role)
		texts = append(texts, m.Content)
	}
	if !slices.Equal(roles, []string{"user", "assistant", "user"}) {
		t.Fatalf("roles = %v (texts %q)", roles, texts)
	}
	if texts[0] != "Frühere Frage" || texts[1] != "Frühere Antwort" || !strings.Contains(texts[2], p.Question) {
		t.Fatalf("texts = %q", texts)
	}
}

// The trajectory output is capped at 16 KiB and never splits a rune.
func TestTopicAgentCapOutput(t *testing.T) {
	s := strings.Repeat("ä", topicAgentOutputCap) // 2 bytes per rune
	got := capTopicAgentOutput(s)
	if len(got) > topicAgentOutputCap+len("…") {
		t.Fatalf("len = %d", len(got))
	}
	if !strings.HasPrefix(got, "ää") || !strings.HasSuffix(got, "…") || strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("bad cut: …%q", got[len(got)-8:])
	}
	if capTopicAgentOutput("short") != "short" {
		t.Fatal("short output changed")
	}
}

// answerToolSteps carries a step's output onto the stored event, capped;
// a reader without citations gets it redacted with the arguments.
func TestTopicAgentStepOutputStoredAndRedacted(t *testing.T) {
	var got []map[string]any
	emit := answerToolSteps(func(m map[string]any) { got = append(got, m) })
	long := strings.Repeat("x", topicAgentOutputCap+100)
	emit("topic_agent_tool", "agent_tool_call", "code_exec", map[string]any{"args": "print(1)", "output": long})
	if len(got) != 1 {
		t.Fatalf("events = %d", len(got))
	}
	evt := got[0]["agentTrajectory"].(TrajectoryEvent)
	if evt.Stage != "topic_agent_tool" || evt.Args != "print(1)" || evt.Output != capTopicAgentOutput(long) {
		t.Fatalf("event = %+v", evt)
	}
	if r := redactTrajectory(evt, nil); r.Output != "" || r.Args != "" {
		t.Fatalf("redacted = %+v", r)
	}
}
