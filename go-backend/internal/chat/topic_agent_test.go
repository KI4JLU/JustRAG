package chat

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"google.golang.org/adk/v2/model"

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
		res := mcp.ToolResult{Text: name + " result"}
		if name == "code_exec" {
			res = mcp.ToolResult{Text: "The code ran.\n" + topicAgentStdout, Meta: map[string]any{mcp.MetaStdout: topicAgentStdout, mcp.MetaRunOK: true}}
		}
		reg.RegisterBuiltin(mcp.Tool{Name: name, Description: name, InputSchema: schema, Origin: "builtin",
			Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
				return res, nil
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
		KbID: "kb1", ChatID: "c1", UserID: "u1",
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

// calls counts the tool calls shown, without their results.
func (r *topicRecorder) calls() int {
	n := 0
	for _, s := range r.steps {
		if s.decision == "agent_tool_call" {
			n++
		}
	}
	return n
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
	if len(rec.steps) != 2 {
		t.Fatalf("steps = %+v, want the call and its result", rec.steps)
	}
	call, done := rec.steps[0], rec.steps[1]
	if call.stage != "decision" || call.decision != "agent_tool_call" || call.reason != "code_exec" ||
		done.stage != "decision" || done.decision != "agent_tool_call_result" || done.reason != "code_exec" {
		t.Fatalf("steps = %+v", rec.steps)
	}
	if got, _ := done.details["output"].(string); got != topicAgentStdout {
		t.Fatalf("step output = %q, want %q", got, topicAgentStdout)
	}
	if got, _ := call.details["args"].(string); got != "print(1)" {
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
	last := reqs[len(reqs)-1]
	if len(last.Tools) != 0 {
		t.Fatal("last call still offered tools")
	}
	// Only the last call is told that the tools are gone, once and in the
	// system message; the conversation gets no extra user message.
	for i, r := range reqs {
		want := 0
		if i == len(reqs)-1 {
			want = 1
		}
		if got := strings.Count(requestJSON(r), "no more tools are available"); got != want {
			t.Fatalf("request %d has the final instruction %d times, want %d", i, got, want)
		}
	}
	if !strings.Contains(last.Messages[0].Content, prompts.TopicAgentFinalBlock) || last.Messages[0].Role != "system" {
		t.Fatalf("final instruction not in the system message: %+v", last.Messages[0])
	}
	users := 0
	for _, m := range last.Messages {
		if m.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("user messages = %d, want only the question", users)
	}
	if strings.Join(rec.content, "") != "Fertig." {
		t.Fatalf("content = %q", rec.content)
	}
	if res.Steps != topicAgentMaxSteps+1 || res.ToolCalls != topicAgentMaxSteps {
		t.Fatalf("result = %+v", res)
	}
}

// A model that keeps calling a tool after the tools are gone is stopped:
// the call is refused, the one final retry's tool call is ignored, and the
// run does not loop.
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
	if !errors.Is(err, errTopicAgentStepLimit) {
		t.Fatalf("err = %v, want the step limit", err)
	}
	// 12 with tools, one without, one retry.
	if n := len(fc.requests()); n != topicAgentMaxSteps+2 || res.Steps != n {
		t.Fatalf("model calls = %d, steps = %d, want %d", n, res.Steps, topicAgentMaxSteps+2)
	}
	if res.ToolCalls != topicAgentMaxSteps || rec.calls() != topicAgentMaxSteps {
		t.Fatalf("tool calls = %d (shown %d), want %d", res.ToolCalls, rec.calls(), topicAgentMaxSteps)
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

// The trajectory output is capped at 16 KiB including the "…", and never
// splits a rune.
func TestTopicAgentCapOutput(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("ä", topicAgentOutputCap),     // 2 bytes per rune
		strings.Repeat("x", topicAgentOutputCap+1),   // one byte over
		strings.Repeat("€", topicAgentOutputCap/3+1), // 3 bytes per rune
	} {
		got := capTopicAgentOutput(s)
		if len(got) > topicAgentOutputCap {
			t.Fatalf("len = %d > %d", len(got), topicAgentOutputCap)
		}
		if !strings.HasSuffix(got, "…") || !utf8.ValidString(got) {
			t.Fatalf("bad cut: …%q", got[len(got)-8:])
		}
	}
	exact := strings.Repeat("x", topicAgentOutputCap)
	if capTopicAgentOutput(exact) != exact {
		t.Fatal("output of exactly the cap was cut")
	}
	if capTopicAgentOutput("short") != "short" {
		t.Fatal("short output changed")
	}
}

// preambleToolTurn streams a text partial and then calls a tool in the
// same response.
func preambleToolTurn(id, text string) []ai.StreamChunk {
	return []ai.StreamChunk{
		{Content: text},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: id, Name: "kb_search", Arguments: `{"query":"x"}`}}},
		{FinishReason: "tool_calls", Done: true},
	}
}

// Content was written, then the run failed for good (preambles and tool calls
// to the limit, then an empty retry): the error is not errTopicAgentNoAnswer
// (the caller must not answer a second time), and each preamble appears once,
// set off by a blank line.
func TestTopicAgentFailureAfterText(t *testing.T) {
	var turns [][]ai.StreamChunk
	for i := range topicAgentMaxSteps + 1 {
		turns = append(turns, preambleToolTurn("call-"+string(rune('a'+i)), "Ich rechne…"))
	}
	turns = append(turns, emptyTurn(), agentTextTurn("zweiter Versuch"))
	fc := &agentFakeClient{turns: turns}
	var rec topicRecorder
	_, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err == nil || errors.Is(err, errTopicAgentNoAnswer) {
		t.Fatalf("err = %v, want a failure that is not errTopicAgentNoAnswer", err)
	}
	if !errors.Is(err, errTopicAgentStepLimit) {
		t.Fatalf("err = %v, want the step limit", err)
	}
	if n := len(fc.requests()); n != topicAgentMaxSteps+2 {
		t.Fatalf("model calls = %d, want %d (one retry)", n, topicAgentMaxSteps+2)
	}
	got := strings.Join(rec.content, "")
	want := strings.TrimSuffix(strings.Repeat("Ich rechne…\n\n", topicAgentMaxSteps+1), "\n\n")
	if got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

// R16: a preamble is not an answer. An empty last response is retried once
// and the answer follows the preamble after one blank line.
func TestTopicAgentPreambleOnlyIsRetried(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		preambleToolTurn("call-1", "Ich rechne…"), emptyTurn(), agentTextTurn("Antwort."),
	}}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	if !slices.Equal(rec.content, []string{"Ich rechne…", "\n\n", "Antwort."}) {
		t.Fatalf("content = %q", rec.content)
	}
	if len(fc.requests()) != 3 || res.Steps != 3 || res.ToolCalls != 1 {
		t.Fatalf("model calls = %d, result = %+v", len(fc.requests()), res)
	}
}

// R16: a tool call in the tool-less step gets the same single retry. A tool
// call in the retry itself is ignored, its text counts.
func TestTopicAgentToolCallPastLimitIsRetried(t *testing.T) {
	for _, tc := range []struct {
		name  string
		retry []ai.StreamChunk
	}{
		{"text", agentTextTurn("Antwort.")},
		{"text and a tool call", preambleToolTurn("call-z", "Antwort.")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var turns [][]ai.StreamChunk
			for i := range topicAgentMaxSteps + 1 {
				turns = append(turns, topicToolTurn("call-"+string(rune('a'+i)), "kb_search", `{"query":"x"}`))
			}
			fc := &agentFakeClient{turns: append(turns, tc.retry, agentTextTurn("zu viel"))}
			var rec topicRecorder
			res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
				topicAgentTestParams(true), rec.onContent, rec.onStep)
			if err != nil {
				t.Fatalf("runTopicAgent: %v", err)
			}
			if !slices.Equal(rec.content, []string{"Antwort."}) {
				t.Fatalf("content = %q", rec.content)
			}
			reqs := fc.requests()
			if len(reqs) != topicAgentMaxSteps+2 || res.Steps != len(reqs) || res.ToolCalls != topicAgentMaxSteps || rec.calls() != topicAgentMaxSteps {
				t.Fatalf("model calls = %d, shown steps = %d, result = %+v", len(reqs), rec.calls(), res)
			}
			last := reqs[len(reqs)-1]
			if len(last.Tools) != 0 || strings.Count(last.Messages[0].Content, prompts.TopicAgentFinalBlock) != 1 {
				t.Fatalf("retry: tools = %v, system = %q", toolNames(last), last.Messages[0].Content)
			}
		})
	}
}

// A real model error after a preamble is no missing answer: no retry.
func TestTopicAgentModelErrorIsNotRetried(t *testing.T) {
	fc := failingAgentClient{&agentFakeClient{turns: [][]ai.StreamChunk{preambleToolTurn("call-1", "Ich rechne…")}}}
	var rec topicRecorder
	_, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if err == nil || errors.Is(err, errTopicAgentNoAnswer) || !strings.Contains(err.Error(), "scripted agent model failure") {
		t.Fatalf("err = %v, want the model failure after text", err)
	}
	if n := len(fc.requests()); n != 2 {
		t.Fatalf("model calls = %d, want 2 (no retry)", n)
	}
}

// A preamble next to a tool call is separated from the answer by exactly one
// blank line; nothing is added at the start or the end.
func TestTopicAgentSeparatesPreambleFromAnswer(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		preambleToolTurn("call-1", "Ich suche."),
		topicToolTurn("call-2", "kb_search", `{"query":"y"}`), // no text: no extra separator
		agentTextTurn("Antwort."),
	}}
	var rec topicRecorder
	if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(),
		topicAgentTestParams(true), rec.onContent, rec.onStep); err != nil {
		t.Fatalf("runTopicAgent: %v", err)
	}
	if !slices.Equal(rec.content, []string{"Ich suche.", "\n\n", "Antwort."}) {
		t.Fatalf("content = %q", rec.content)
	}
}

// answerToolSteps carries a step's output onto the stored event, capped;
// a reader without citations gets it redacted with the arguments.
func TestTopicAgentStepOutputStoredAndRedacted(t *testing.T) {
	var got []map[string]any
	emit := answerToolSteps(func(m map[string]any) { got = append(got, m) })
	long := strings.Repeat("x", topicAgentOutputCap+100)
	emit("decision", "agent_tool_call_result", "code_exec", map[string]any{"args": "print(1)", "output": long})
	if len(got) != 1 {
		t.Fatalf("events = %d", len(got))
	}
	evt := got[0]["agentTrajectory"].(TrajectoryEvent)
	if evt.Stage != "decision" || evt.Args != "print(1)" || evt.Output != capTopicAgentOutput(long) {
		t.Fatalf("event = %+v", evt)
	}
	if r := redactTrajectory(evt, nil); r.Output != "" || r.Args != "" {
		t.Fatalf("redacted = %+v", r)
	}
}

func emptyTurn() []ai.StreamChunk {
	return []ai.StreamChunk{{FinishReason: "stop", Done: true}}
}

// A run that ends without text is asked exactly once more: same
// conversation, no tools, the final instruction once. Early and at the limit.
func TestTopicAgentEmptyAnswerRetriesOnce(t *testing.T) {
	for _, tc := range []struct {
		name      string
		toolCalls int
		empty     []ai.StreamChunk
	}{
		{"early", 1, emptyTurn()},
		{"at the limit", topicAgentMaxSteps, emptyTurn()},
		{"whitespace only", 1, agentTextTurn("\n\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var turns [][]ai.StreamChunk
			for i := range tc.toolCalls {
				turns = append(turns, topicToolTurn("call-"+string(rune('a'+i)), "code_exec", `{"code":"print(1)"}`))
			}
			turns = append(turns, tc.empty, agentTextTurn("Die Summe ist 1234,56."))
			fc := &agentFakeClient{turns: turns}
			var rec topicRecorder
			starts := 0
			p := topicAgentTestParams(true)
			p.OnStart = func() { starts++ }
			res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
			if err != nil {
				t.Fatalf("runTopicAgent: %v", err)
			}
			if got := strings.TrimSpace(strings.Join(rec.content, "")); got != "Die Summe ist 1234,56." {
				t.Fatalf("content = %q", got)
			}
			reqs := fc.requests()
			if want := tc.toolCalls + 2; len(reqs) != want || res.Steps != want {
				t.Fatalf("model calls = %d, steps = %d, want %d", len(reqs), res.Steps, want)
			}
			if res.ToolCalls != tc.toolCalls || rec.calls() != tc.toolCalls || starts != 1 {
				t.Fatalf("tool calls = %d, steps shown = %d, starts = %d", res.ToolCalls, rec.calls(), starts)
			}
			retry := reqs[len(reqs)-1]
			if len(retry.Tools) != 0 || strings.Count(retry.Messages[0].Content, prompts.TopicAgentFinalBlock) != 1 {
				t.Fatalf("retry: tools = %v, system = %q", toolNames(retry), retry.Messages[0].Content)
			}
			// The tool results are still there, nothing was added.
			if prev := reqs[len(reqs)-2]; len(retry.Messages) != len(prev.Messages) ||
				!strings.Contains(retry.Messages[len(retry.Messages)-1].Content, "Summe: 1234.56") {
				t.Fatalf("retry messages differ from the call before: %d vs %d", len(retry.Messages), len(prev.Messages))
			}
		})
	}
}

// emptyThenCancelClient answers empty and cancels the turn.
type emptyThenCancelClient struct {
	*agentFakeClient
	cancel context.CancelFunc
}

func (c emptyThenCancelClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	c.cancel()
	return c.agentFakeClient.StreamChatCompletion(ctx, req)
}

func TestTopicAgentCancelledEmptyAnswerIsNotRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), agentTextTurn("zu spät")}}
	var rec topicRecorder
	_, err := topicAgentHandler(emptyThenCancelClient{fc, cancel}, topicAgentRegistry(t)).runTopicAgent(ctx,
		topicAgentTestParams(true), rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) {
		t.Fatalf("err = %v, want errTopicAgentNoAnswer", err)
	}
	if n := len(fc.requests()); n != 1 || len(rec.content) != 0 {
		t.Fatalf("model calls = %d, content = %q; want no retry after a cancel", n, rec.content)
	}
}

// The guard itself: ADK usually reports the cancel as an error, but a run
// that ended cleanly just before it must not be retried either.
func TestTopicAgentFinalRetryNeedsLiveContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &topicAgentRun{}
	if r.finalRetry(ctx) != nil {
		t.Fatal("retry without a model call")
	}
	if _, err := r.beforeModel(nil, &model.LLMRequest{}); err != nil {
		t.Fatal(err)
	}
	if r.finalRetry(ctx) == nil || r.modelCalls != 2 {
		t.Fatalf("live context: want a retry counted as a step, steps = %d", r.modelCalls)
	}
	cancel()
	if r.finalRetry(ctx) != nil || r.modelCalls != 2 {
		t.Fatalf("cancelled context: want no retry, steps = %d", r.modelCalls)
	}
}
