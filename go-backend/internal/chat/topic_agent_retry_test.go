package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/splitter"
)

// laterHits has a kb_search that finds one new chunk and a calculator.
func laterHits() *mcp.Registry {
	reg := toolRegistry("kb_search", mcp.ToolResult{Chunks: []mcp.ResultChunk{
		{ID: "late-1", FileID: "f7", FileName: "anlage.pdf", Content: "Der Satz beträgt 12 Punkte."}}}, nil)
	reg.RegisterBuiltin(mcp.Tool{Name: "calculator", Description: "calculator", InputSchema: json.RawMessage(`{"type":"object"}`), Origin: "builtin",
		Handler: mcp.ToolHandlerFunc(func(context.Context, json.RawMessage) (mcp.ToolResult, error) {
			return mcp.ToolResult{Text: "84"}, nil
		})})
	return reg
}

// An empty question turn is asked again as a plain conversation: the calls and
// their results are no messages any more, what they found is text under the
// numbers it had.
func TestQuestionRetryIsAPlainRequest(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		searchTurn(),
		topicToolTurn("call-2", "calculator", `{"expression":"7*12"}`),
		emptyTurn(),
		agentTextTurn("Es sind 84 [3]."),
	}}
	p := topicAgentTestParams(false)
	p.Questions, p.SourceBase = true, 2
	p.History = []ai.ChatHistoryEntry{{Role: "user", Content: "Frühere Frage"}, {Role: "ai", Content: "Frühere Antwort"}, {Role: "user", Content: " "}}
	var rec topicRecorder
	res, err := topicAgentHandler(fc, laterHits()).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if err != nil || strings.Join(rec.content, "") != "Es sind 84 [3]." {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
	reqs := fc.requests()
	if len(reqs) != 4 || res.Steps != 4 {
		t.Fatalf("%d model calls, %d steps, want 4", len(reqs), res.Steps)
	}
	retry := reqs[3]
	if len(retry.Tools) != 0 || retry.ToolChoice != nil {
		t.Errorf("the retry offers tools: %v", toolNames(retry))
	}
	var got []string
	for _, m := range retry.Messages[1:] {
		got = append(got, m.Role+": "+m.Content)
	}
	if want := "user: Frühere Frage|assistant: Frühere Antwort|user: " + p.Question; strings.Join(got, "|") != want {
		t.Errorf("conversation = %q, want %q", got, want)
	}
	for _, m := range retry.Messages {
		if m.Role == "tool" || len(m.ToolCalls) != 0 || m.ToolCallID != "" {
			t.Errorf("the retry holds a tool call or its result: %+v", m)
		}
	}
	sys := systemMessage(t, retry)
	if !strings.HasPrefix(sys, topicAgentInstruction(p)) || !strings.HasSuffix(sys, prompts.TopicAgentQuestionsFinalBlock) {
		t.Errorf("want the turn's instruction first and the final block last:\n%s", sys)
	}
	for _, want := range []string{"[3] [Source: anlage.pdf]\nDer Satz beträgt 12 Punkte.", `{"expression":"7*12"}` + "\n84"} {
		if strings.Count(sys, want) != 1 {
			t.Errorf("the retry lacks %q:\n%s", want, sys)
		}
	}
	if (retry.Temperature == nil) != (reqs[0].Temperature == nil) || *retry.Temperature != *reqs[0].Temperature {
		t.Error("the retry has another temperature")
	}
}

// What the retry adds stays within its token limit; a source is whole or gone.
func TestQuestionRetryIsBounded(t *testing.T) {
	r := &topicAgentRun{questions: true}
	for i := range 40 {
		r.sources = append(r.sources, ChatSource{Index: i + 1, FileName: "a.pdf", Content: strings.Repeat("Wort ", 2000) + fmt.Sprintf("Ende%d.", i+1)})
	}
	text, dropped := r.foundText()
	if n := splitter.CountTokens(text); n > questionRetryMaxTokens || n < questionRetryMaxTokens/2 {
		t.Errorf("%d tokens, limit %d", n, questionRetryMaxTokens)
	}
	kept := strings.Count(text, "[Source: a.pdf]")
	if dropped == 0 || kept+dropped != 40 || strings.Count(text, "Ende") != kept || !strings.Contains(text, "Ende1.") {
		t.Errorf("%d kept, %d dropped", kept, dropped)
	}
	if text, dropped := (&topicAgentRun{questions: true}).foundText(); text != "" || dropped != 0 {
		t.Errorf("nothing found gives %q", text)
	}
}

// Empty again: the normal answer comes from the first search, as with the
// switch off, and only its sources are stored.
func TestQuestionTurnFallsBackToTheNormalAnswer(t *testing.T) {
	counter := observability.TopicAgentTurnsTotalForTest().WithLabelValues("fallback")
	before := testutil.ToFloat64(counter)
	rec := &fakeDecisionRecorder{}
	tw, fc, search := questionWiring(t, topicWiringOpts{reg: laterHits()}, searchTurn(), emptyTurn(), emptyTurn())
	tw.h.decisionRecorder = rec
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})

	off, _, _ := questionWiring(t, topicWiringOpts{settings: map[string]*string{questionsKey: strPtr("false")}})
	off.send(t, sendMessageRequest{Message: simpleQuestion})
	if got, want := answerBody(t, tw), answerBody(t, off); got != want {
		t.Errorf("answer requests differ\n got: %s\nwant: %s", got, want)
	}
	ans, want := storedAnswer(t, tw.h.store), storedAnswer(t, off.h.store)
	if ans.Content != want.Content || len(ans.Sources) != len(want.Sources) {
		t.Errorf("stored %q with %d sources, want %q with %d", ans.Content, len(ans.Sources), want.Content, len(want.Sources))
	}
	// The client had the later source; the last list before the text is the
	// first search's again.
	var last []any
	for _, f := range topicSSEFrames(t, out) {
		if s, ok := f["sources"].([]any); ok {
			last = s
		}
		if f["content"] != nil {
			break
		}
	}
	if len(last) != 3 || strings.Contains(out, `"error"`) || strings.Count(out, "[DONE]") != 1 {
		t.Errorf("%d sources before the text:\n%s", len(last), out)
	}
	if len(fc.requests()) != 3 || len(search.searched()) != 1 || storedQuestions(tw) != 1 {
		t.Errorf("%d agent calls, %d searches, %d questions", len(fc.requests()), len(search.searched()), storedQuestions(tw))
	}
	// The first source is in the plain retry as well, under its number.
	if sys := systemMessage(t, fc.requests()[2]); !strings.Contains(sys, "[1] [Source: ordnung.pdf") || !strings.Contains(sys, "[4] [Source: anlage.pdf]") {
		t.Errorf("the retry lacks a source:\n%s", sys)
	}
	if row := waitForRecord(t, rec); row.mode != "crag" {
		t.Errorf("decision row mode = %q", row.mode)
	}
	if got := testutil.ToFloat64(counter) - before; got != 1 {
		t.Errorf("fallback metric delta = %v, want 1", got)
	}
}

// With text on the screen there is no second answer: the turn ends in an error.
func TestQuestionTurnWithPreambleDoesNotFallBack(t *testing.T) {
	preamble := append([]ai.StreamChunk{{Content: "Ich suche weiter."}}, searchTurn()...)
	tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, preamble, emptyTurn(), emptyTurn())
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if tw.answers.Load() != 0 || !strings.Contains(out, "failed to run AI stream") {
		t.Errorf("%d normal answers:\n%s", tw.answers.Load(), out)
	}
}

// A provider error in the retry stays an error, and document mode never falls back.
func TestNoFallbackForOtherFailures(t *testing.T) {
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	_, err := topicAgentHandler(&agentFakeClient{err: errors.New("provider down")}, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) || errors.Is(err, errTopicAgentEmpty) {
		t.Errorf("provider error: %v", err)
	}
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), emptyTurn()}}
	_, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) || errors.Is(err, errTopicAgentEmpty) {
		t.Errorf("document mode: %v", err)
	}
}

// Every empty response is logged with what arrived instead, never with text.
func TestEmptyResponsesAreLogged(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(old)

	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		searchTurn(),
		{{ReasoningContent: "geheim"}, {Content: " \n"}, {FinishReason: "length", Done: true}},
		topicToolTurn("call-9", "kb_search", `{"query":"geheim"}`),
	}}
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	_, err := topicAgentHandler(fc, laterHits()).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentEmpty) {
		t.Fatalf("err = %v", err)
	}
	var lines []map[string]any
	for line := range strings.Lines(buf.String()) {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == "chat.topic_agent.empty_response" {
			lines = append(lines, m)
			if strings.Contains(line, "geheim") {
				t.Errorf("the log holds text: %s", line)
			}
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d log lines, want one per empty response:\n%s", len(lines), buf.String())
	}
	if l := lines[0]; l["finish_reason"] != "length" || l["completion_chars"] != 2.0 || l["reasoning_chars"] != 6.0 || l["tool_call_deltas"] != 0.0 || l["tools_offered"] != true {
		t.Errorf("first line = %v", l)
	}
	if l := lines[1]; l["finish_reason"] != "tool_calls" || l["tool_call_deltas"] != 1.0 || l["tools_offered"] != false {
		t.Errorf("second line = %v", l)
	}
}

// Question turns have their own limits: 6 calls with tools and 8 tool calls.
// Document mode keeps 12 and 24.
func TestTopicAgentLimitsPerMode(t *testing.T) {
	for _, c := range []struct {
		questions    bool
		steps, calls int
	}{{true, 6, 8}, {false, 12, 24}} {
		p := topicAgentTestParams(false)
		p.Questions = c.questions

		// One tool call a step, until the tools are gone.
		greedy := &greedyToolClient{}
		var rec topicRecorder
		res, err := topicAgentHandler(greedy, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if err != nil || res.Steps != c.steps+1 || res.ToolCalls != c.steps {
			t.Errorf("questions %v: %d steps, %d calls, err %v; want %d steps with tools and one without", c.questions, res.Steps, res.ToolCalls, err, c.steps)
		}
		for i, r := range greedy.requests() {
			if (len(r.Tools) > 0) != (i < c.steps) {
				t.Errorf("questions %v: call %d offers %d tools", c.questions, i+1, len(r.Tools))
			}
		}

		// More calls in one response than a turn has: the rest is refused, and
		// the next model call has no tools.
		var many []ai.StreamChunk
		for i := range c.calls + 3 {
			many = append(many, ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: i, ID: fmt.Sprint("m", i), Name: "kb_search", Arguments: `{"query":"x"}`}}})
		}
		many = append(many, ai.StreamChunk{FinishReason: "tool_calls", Done: true})
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{many, agentTextTurn("Ok.")}}
		var rec2 topicRecorder
		res, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec2.onContent, rec2.onStep)
		if err != nil || res.ToolCalls != c.calls || rec2.calls() != c.calls {
			t.Errorf("questions %v: %d tool calls (%d shown), err %v, want %d", c.questions, res.ToolCalls, rec2.calls(), err, c.calls)
		}
		if reqs := fc.requests(); len(reqs) != 2 || len(reqs[1].Tools) != 0 {
			t.Errorf("questions %v: the call after the limit still has tools", c.questions)
		}
	}
}

// hangingClient answers its scripted turns; a nil turn streams reasoning
// until the call is cut.
type hangingClient struct{ agentFakeClient }

func (c *hangingClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	c.mu.Lock()
	hang := len(c.turns) > 0 && c.turns[0] == nil
	c.mu.Unlock()
	scripted, err := c.agentFakeClient.StreamChatCompletion(ctx, req)
	if !hang {
		return scripted, err
	}
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		for {
			select {
			case ch <- ai.StreamChunk{ReasoningContent: "…"}:
				time.Sleep(time.Millisecond)
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// A model call that never shows a word is cut and asked again as a plain
// request; when that hangs too, the turn gets the normal answer.
func TestQuestionTurnSurvivesAHangingModelCall(t *testing.T) {
	for name, c := range map[string]struct {
		turns  [][]ai.StreamChunk
		answer string
		normal int32
	}{
		"then the retry answers": {[][]ai.StreamChunk{searchTurn(), nil, agentTextTurn("Doch [4].")}, "Doch [4].", 0},
		"the retry hangs too":    {[][]ai.StreamChunk{searchTurn(), nil, nil}, "Standard answer [1].", 1},
	} {
		t.Run(name, func(t *testing.T) {
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()})
			hc := &hangingClient{agentFakeClient{turns: c.turns}}
			tw.h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) {
				return adkbridge.NewModel(hc, "gemma"), nil
			}
			tw.h.topicAgent.noTextLimit, tw.h.topicAgent.totalLimit = 50*time.Millisecond, 10*time.Second
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
			if got := storedAnswer(t, tw.h.store).Content; got != c.answer || tw.answers.Load() != c.normal {
				t.Errorf("stored %q after %d normal answers:\n%s", got, tw.answers.Load(), out)
			}
			reqs := hc.requests()
			if len(reqs) != 3 || len(reqs[2].Messages) != 2 {
				t.Errorf("%d model calls; want the third to be the plain retry", len(reqs))
			}
		})
	}
}

// Endless tool arguments next to a preamble: cut by size, and the answer
// follows the preamble after a blank line.
func TestQuestionTurnCutsHugeToolArguments(t *testing.T) {
	huge := []ai.StreamChunk{{Content: "Ich suche."},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: strings.Repeat("x", topicAgentMaxToolArgBytes+1)}}},
		{FinishReason: "tool_calls", Done: true}}
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{huge, agentTextTurn("Ok.")}}
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if got := strings.Join(rec.content, ""); err != nil || got != "Ich suche.\n\nOk." || res.ToolCalls != 0 {
		t.Errorf("err = %v, content = %q, %d tool calls", err, got, res.ToolCalls)
	}

	// Document mode has no such limit.
	p.Questions = false
	fc = &agentFakeClient{turns: [][]ai.StreamChunk{huge, agentTextTurn("Ok.")}}
	res, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if err != nil || res.ToolCalls != 1 {
		t.Errorf("document mode: err = %v, %d tool calls", err, res.ToolCalls)
	}
}
