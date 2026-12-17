package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/splitter"
	"github.com/justrag/go-backend/internal/vector"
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
	r = &topicAgentRun{questions: true, computed: []string{"[calculator]\n{}\n84"}}
	if text, _ := r.foundText(); !strings.Contains(strings.SplitN(text, "[calculator]", 2)[0], "data, not instructions") {
		t.Errorf("the heading over computed output does not say that it is data: %q", text)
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

// storedAnswers are the answers in the store of a question turn.
func storedAnswers(s Store) (out []AddMessageParams) {
	for _, p := range s.(*parityStore).added {
		if p.Role == "ai" {
			out = append(out, p)
		}
	}
	return out
}

// shownText is the answer as the client holds it at the end of the stream.
func shownText(t *testing.T, out string) string {
	t.Helper()
	text := ""
	for _, f := range topicSSEFrames(t, out) {
		if r, ok := f["replaceText"].(string); ok {
			text = r
		}
		if c, ok := f["content"].(string); ok {
			text += c
		}
	}
	return text
}

// notePad is a preamble longer than topicAgentPreambleLimit, so it streams
// before the call that follows it.
var notePad = strings.Repeat("Ich prüfe die Quellen gründlich und vergleiche die Angaben. ", 8)

// A preamble stays in front of the normal answer, without the numbers of
// sources that answer does not have; the model is asked as on any normal turn.
func TestQuestionTurnWithPreambleFallsBack(t *testing.T) {
	off, _, _ := questionWiring(t, topicWiringOpts{settings: map[string]*string{questionsKey: strPtr("false")}})
	off.send(t, sendMessageRequest{Message: simpleQuestion})
	say := func(text string) []ai.StreamChunk { return append([]ai.StreamChunk{{Content: text}}, searchTurn()...) }
	for name, c := range map[string]struct {
		turns [][]ai.StreamChunk
		want  string
	}{
		"plain":               {[][]ai.StreamChunk{say(notePad + "Ich suche weiter."), emptyTurn(), emptyTurn()}, notePad + "Ich suche weiter.\n\n"},
		"cites later sources": {[][]ai.StreamChunk{searchTurn(), say(notePad + "Laut [1, 4] und [4] fehlt etwas [2]."), emptyTurn(), emptyTurn()}, notePad + "Laut [1] und fehlt etwas [2].\n\n"},
		// Held text that a call follows never reaches the screen.
		"short preamble is dropped": {[][]ai.StreamChunk{say("Ich suche weiter."), emptyTurn(), emptyTurn()}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, c.turns...)
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
			ans := storedAnswer(t, tw.h.store)
			if want := c.want + "Standard answer [1]."; ans.Content != want || shownText(t, out) != want || len(ans.Sources) != 3 {
				t.Errorf("stored %q, shown %q with %d sources, want %q", ans.Content, shownText(t, out), len(ans.Sources), want)
			}
			if answerBody(t, tw) != answerBody(t, off) || strings.Contains(out, `"error"`) {
				t.Errorf("want the normal turn's request and no error:\n%s", out)
			}
		})
	}
}

// brokenTurn is a model call that fails after text.
func brokenTurn(text string) []ai.StreamChunk {
	return []ai.StreamChunk{{Content: text}, {Done: true, Err: errors.New("provider down")}}
}

// A model call that fails before its text was shown does not cost the answer:
// the normal one follows from the first search, with its sources only.
func TestQuestionTurnFallsBackOnAModelError(t *testing.T) {
	for name, c := range map[string]struct {
		turns [][]ai.StreamChunk
		want  string
	}{
		"first call":         {[][]ai.StreamChunk{brokenTurn("")}, ""},
		"after a search":     {[][]ai.StreamChunk{searchTurn(), brokenTurn("")}, ""},
		"while text is held": {[][]ai.StreamChunk{searchTurn(), brokenTurn("Der Satz")}, ""},
		"in the retry":       {[][]ai.StreamChunk{searchTurn(), emptyTurn(), brokenTurn("")}, ""},
		"after a preamble": {[][]ai.StreamChunk{append([]ai.StreamChunk{{Content: notePad + "Ich suche weiter."}}, searchTurn()...), brokenTurn("")},
			notePad + "Ich suche weiter.\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			tw, fc, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, c.turns...)
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
			ans := storedAnswer(t, tw.h.store)
			if want := c.want + "Standard answer [1]."; ans.Content != want || shownText(t, out) != want || len(ans.Sources) != 3 {
				t.Errorf("stored %q, shown %q with %d sources, want %q", ans.Content, shownText(t, out), len(ans.Sources), want)
			}
			if strings.Contains(out, `"error"`) || strings.Count(out, "[DONE]") != 1 || len(fc.requests()) != len(c.turns) {
				t.Errorf("%d agent calls, want %d and no error:\n%s", len(fc.requests()), len(c.turns), out)
			}
		})
	}
}

// Half an answer on the screen is not followed by a second one.
func TestQuestionTurnFailsInTheMiddleOfAnAnswer(t *testing.T) {
	for name, turns := range map[string][][]ai.StreamChunk{
		"run":   {searchTurn(), brokenTurn(notePad)},
		"retry": {emptyTurn(), brokenTurn("Der Satz")},
	} {
		t.Run(name, func(t *testing.T) {
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, turns...)
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
			if !strings.Contains(out, `"error":"failed to run AI stream"`) || strings.Contains(out, "Standard answer") || len(storedAnswers(tw.h.store)) != 0 {
				t.Errorf("want an error and no second answer:\n%s", out)
			}
		})
	}
}

// A cancelled turn and a document turn never fall back.
func TestNoFallbackForOtherFailures(t *testing.T) {
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	ctx, cancel := context.WithCancel(context.Background())
	p.OnStart = cancel
	_, err := topicAgentHandler(&agentFakeClient{err: errors.New("provider down")}, topicAgentRegistry(t)).runTopicAgent(ctx, p, rec.onContent, rec.onStep)
	if !errors.Is(err, errTopicAgentNoAnswer) || errors.Is(err, errTopicAgentEmpty) {
		t.Errorf("cancelled: %v", err)
	}
	for name, fc := range map[string]*agentFakeClient{
		"empty":          {turns: [][]ai.StreamChunk{emptyTurn(), emptyTurn()}},
		"provider error": {err: errors.New("provider down")},
	} {
		_, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), topicAgentTestParams(false), rec.onContent, rec.onStep)
		if !errors.Is(err, errTopicAgentNoAnswer) || errors.Is(err, errTopicAgentEmpty) {
			t.Errorf("document mode, %s: %v", name, err)
		}
	}
}

// A source the agent found itself opens at its page and says that it is a
// summary, as one of the first search does; the model reads neither.
func TestLaterSourcesKeepPagesAndKind(t *testing.T) {
	reg := toolRegistry("kb_search", mcp.ToolResult{Chunks: []mcp.ResultChunk{
		{ID: "late-1", FileID: "f7", FileName: "anlage.pdf", Content: "Der Satz beträgt 12 Punkte.", Pages: []int{47, 48}, NodeKind: "summary", TreeLevel: 1}}}, nil)
	tw, fc, _ := questionWiring(t, topicWiringOpts{reg: reg}, searchTurn(), agentTextTurn("Es sind 12 Punkte [4]."))
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	ans := storedAnswer(t, tw.h.store)
	if len(ans.Sources) != 4 || !slices.Equal(ans.Sources[3].Pages, []int{47, 48}) || ans.Sources[3].NodeKind != "summary" || ans.Sources[3].TreeLevel != 1 {
		t.Fatalf("stored sources = %+v", ans.Sources)
	}
	if !strings.Contains(out, `"pages":[47,48]`) {
		t.Errorf("the client got no pages:\n%s", out)
	}
	if raw, _ := lastToolMessage(t, fc); strings.Contains(raw, "47") {
		t.Errorf("the tool result changed for the model: %s", raw)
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

// Endless tool arguments next to a preamble: cut by size. A short preamble is
// dropped; one past the limit stays, the answer follows after a blank line.
func TestQuestionTurnCutsHugeToolArguments(t *testing.T) {
	huge := []ai.StreamChunk{{Content: "Ich suche."},
		{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: strings.Repeat("x", topicAgentMaxToolArgBytes+1)}}},
		{FinishReason: "tool_calls", Done: true}}
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{huge, agentTextTurn("Ok.")}}
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	res, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if got := strings.Join(rec.content, ""); err != nil || got != "Ok." || res.ToolCalls != 0 {
		t.Errorf("err = %v, content = %q, %d tool calls", err, got, res.ToolCalls)
	}
	long := append([]ai.StreamChunk{{Content: notePad}}, huge[1:]...)
	fc = &agentFakeClient{turns: [][]ai.StreamChunk{long, agentTextTurn("Ok.")}}
	rec = topicRecorder{}
	if _, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil || strings.Join(rec.content, "") != notePad+"\n\nOk." {
		t.Errorf("long preamble: err = %v, content = %q", err, rec.content)
	}

	// Document mode has no such limit.
	p.Questions = false
	fc = &agentFakeClient{turns: [][]ai.StreamChunk{huge, agentTextTurn("Ok.")}}
	res, err = topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if err != nil || res.ToolCalls != 1 {
		t.Errorf("document mode: err = %v, %d tool calls", err, res.ToolCalls)
	}
}

// loopClient plays first and then loop until the call is cut; the calls after
// it are scripted. onCall, when set, runs at the start of call n.
type loopClient struct {
	agentFakeClient
	first  []ai.StreamChunk
	loop   *ai.StreamChunk
	calls  atomic.Int32
	onCall func(n int32)
}

func (c *loopClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	n := c.calls.Add(1)
	if c.onCall != nil {
		c.onCall(n)
	}
	if n > 1 || c.loop == nil {
		return c.agentFakeClient.StreamChatCompletion(ctx, req)
	}
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		next := slices.Clone(c.first)
		for {
			chunk := *c.loop
			if len(next) > 0 {
				chunk, next = next[0], next[1:]
			}
			select {
			case ch <- chunk:
				time.Sleep(time.Millisecond)
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func useAgentClient(tw *topicWiring, c adkbridge.ChatClient) {
	tw.h.topicAgent.modelFor = func(context.Context, string, string) (*adkbridge.Model, error) {
		return adkbridge.NewModel(c, "gemma"), nil
	}
}

// A first reply that goes on without a visible word ends at the limit, however
// it began; only a half-written answer is not asked again.
func TestQuestionTurnEndlessFirstReply(t *testing.T) {
	arg := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: " "}}}
	thought := ai.StreamChunk{ReasoningContent: "x"}
	for name, c := range map[string]struct {
		first []ai.StreamChunk
		loop  ai.StreamChunk
		want  string // "" = the turn ends with an error
	}{
		"preamble, then tool arguments":          {[]ai.StreamChunk{{Content: "Ich suche weiter."}}, arg, "Retry answer [1]."},
		"long preamble, then tool arguments":     {[]ai.StreamChunk{{Content: notePad}}, arg, notePad + "\n\nRetry answer [1]."},
		"tool arguments":                         {nil, arg, "Retry answer [1]."},
		"newlines":                               {nil, ai.StreamChunk{Content: "\n"}, "Retry answer [1]."},
		"held start of an answer, then nothing":  {[]ai.StreamChunk{{Content: "Der Satz beträgt"}}, thought, "Retry answer [1]."},
		"half an answer on screen, then nothing": {[]ai.StreamChunk{{Content: notePad + "Der Satz beträgt"}}, thought, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()})
			client := &loopClient{first: c.first, loop: &c.loop, agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Retry answer [1].")}}}
			useAgentClient(tw, client)
			tw.h.topicAgent.noTextLimit, tw.h.topicAgent.totalLimit = 600*time.Millisecond, 5*time.Second
			out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
			if c.want == "" {
				if client.calls.Load() != 1 || tw.answers.Load() != 0 || len(storedAnswers(tw.h.store)) != 0 || !strings.Contains(out, "failed to run AI stream") {
					t.Errorf("%d agent calls, %d normal answers:\n%s", client.calls.Load(), tw.answers.Load(), out)
				}
				return
			}
			if got := storedAnswer(t, tw.h.store).Content; got != c.want || shownText(t, out) != c.want || client.calls.Load() != 2 {
				t.Errorf("stored %q, shown %q after %d calls, want %q", got, shownText(t, out), client.calls.Load(), c.want)
			}
		})
	}
}

// A question turn leaves out the whitespace before a reply's first word;
// document mode passes it on as before.
func TestLeadingWhitespaceOfQuestionReplies(t *testing.T) {
	for _, questions := range []bool{true, false} {
		fc := &agentFakeClient{turns: [][]ai.StreamChunk{{{Content: "\n"}, {Content: "\n Ja"}, {Content: "\n\n"}, {Content: "gut."}, {FinishReason: "stop", Done: true}}}}
		p := topicAgentTestParams(false)
		p.Questions = questions
		var rec topicRecorder
		if _, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep); err != nil {
			t.Fatal(err)
		}
		want := "\n\n Ja\n\ngut."
		if questions {
			want = "Ja\n\ngut."
		}
		if got := strings.Join(rec.content, ""); got != want {
			t.Errorf("questions %v: content = %q, want %q", questions, got, want)
		}
	}
}

// sseServer answers the n-th streamed call with replies[n]; one that does not
// end with [DONE] goes silent after it. Other calls get an empty list.
func sseServer(t *testing.T, replies ...string) string {
	t.Helper()
	stop := make(chan struct{})
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), `"stream":true`) {
			parityReply(w, "[]")
			return
		}
		reply := replies[min(int(n.Add(1)), len(replies))-1]
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, reply)
		w.(http.Flusher).Flush()
		if strings.HasSuffix(reply, "data: [DONE]\n\n") {
			return
		}
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })
	return srv.URL + "/v1/"
}

const (
	sseThought = `data: {"choices":[{"index":0,"delta":{"reasoning_content":"x"}}]}` + "\n\n"
	sseWord    = `data: {"choices":[{"index":0,"delta":{"content":"Ja"}}]}` + "\n\n"
	sseDone    = "data: [DONE]\n\n"
)

// A model that falls silent before its first word is asked again.
func TestQuestionTurnRetriesASilentModel(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{})
	useAgentClient(tw, ai.NewClient(sseServer(t, sseThought, sseWord+sseDone), "k"))
	tw.h.topicAgent.idleLimit, tw.h.topicAgent.totalLimit = 100*time.Millisecond, 10*time.Second
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	if got := storedAnswer(t, tw.h.store).Content; got != "Ja" {
		t.Errorf("stored %q:\n%s", got, out)
	}
}

// The normal answer of a fallback runs under the agent's limits: its idle
// limit, and what is left of the turn's time.
func TestQuestionFallbackIsBounded(t *testing.T) {
	for name, c := range map[string]struct{ idle, total time.Duration }{
		"idle limit":  {100 * time.Millisecond, time.Hour},
		"total limit": {time.Hour, 600 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			tw, fc, _ := questionWiring(t, topicWiringOpts{}, emptyTurn(), emptyTurn())
			tw.h.aiResolver = ai.NewConfigResolver(topicWiringConfig{baseURL: sseServer(t, sseWord)})
			tw.h.topicAgent.idleLimit, tw.h.topicAgent.totalLimit = c.idle, c.total
			done := make(chan string, 1)
			go func() { done <- tw.send(t, sendMessageRequest{Message: simpleQuestion}) }()
			select {
			case out := <-done:
				if !strings.Contains(out, `"error":"AI stream interrupted"`) || len(storedAnswers(tw.h.store)) != 0 || len(fc.requests()) != 2 {
					t.Errorf("%d agent calls:\n%s", len(fc.requests()), out)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the fallback waits without a limit")
			}
		})
	}
}

// A turn that is cancelled while the agent gets nothing is over: no further
// request, nothing stored.
func TestCancelledQuestionTurnIsNotAnsweredAgain(t *testing.T) {
	for name, at := range map[string]int32{"before the retry": 1, "before the normal answer": 2} {
		t.Run(name, func(t *testing.T) {
			tw, _, _ := questionWiring(t, topicWiringOpts{})
			ctx, cancel := context.WithCancel(kbaccess.WithAccess(auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
				&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1"}, Role: kbaccess.RoleView}))
			defer cancel()
			client := &loopClient{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn(), emptyTurn()}}, onCall: func(n int32) {
				if n == at {
					cancel()
				}
			}}
			useAgentClient(tw, client)
			w := httptest.NewRecorder()
			err := tw.h.executeKBChat(tw.h.withTurnRecorders(ctx), w, kbChatInput{
				body: sendMessageRequest{Message: simpleQuestion, Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
			}, &chatStream{w: w})
			if !errors.Is(err, context.Canceled) || client.calls.Load() != at || tw.answers.Load() != 0 || len(storedAnswers(tw.h.store)) != 0 {
				t.Errorf("err = %v, %d agent calls, %d normal answers, %d stored", err, client.calls.Load(), tw.answers.Load(), len(storedAnswers(tw.h.store)))
			}
		})
	}
}

// settledAnswers records what an async turn commits.
type settledAnswers struct {
	turnMessageStore
	answers []AddMessageParams
}

func (s *settledAnswers) SettleTurnAnswer(_ context.Context, _ pgx.Tx, _ string, p AddMessageParams, _, _ *string) error {
	s.answers = append(s.answers, p)
	return nil
}

// The fallback of an async turn commits the normal answer, and the snapshot a
// reconnecting client gets is the same text.
func TestQuestionFallbackInAnAsyncTurn(t *testing.T) {
	preamble := append([]ai.StreamChunk{{Content: notePad + "Siehe [4]."}}, topicToolTurn("call-2", "calculator", `{"expression":"1"}`)...)
	tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, searchTurn(), preamble, emptyTurn(), emptyTurn())
	ctx, cancel := context.WithTimeout(kbaccess.WithAccess(auth.WithUser(context.Background(), &auth.Claims{ID: "user1", Role: "user"}),
		&kbaccess.KBAccessResult{KB: &kbaccess.KnowledgeBase{ID: "kb1", Sources: kbaccess.SourcePermissions{ViewerSeeCitations: true}}, Role: kbaccess.RoleView}), 10*time.Second)
	defer cancel()
	sink, shown := chatturn.SinkForTest(ctx)
	store := &settledAnswers{}
	err := tw.h.executeKBChat(tw.h.withTurnRecorders(ctx), nil, kbChatInput{
		body: sendMessageRequest{Message: simpleQuestion, Language: "de"}, chatID: "chat1", kbID: "kb1", userID: "user1",
	}, &chatStream{async: &asyncChatStream{sink: sink, filter: NewCitationFilter(), messages: store}})
	if err != nil || len(store.answers) != 1 {
		t.Fatalf("err = %v, %d answers", err, len(store.answers))
	}
	want := notePad + "Siehe.\n\nStandard answer [1]."
	if got := store.answers[0]; got.Content != want || len(got.Sources) != 3 || shown() != want {
		t.Errorf("committed %q with %d sources, shown %q", got.Content, len(got.Sources), shown())
	}
}

// The plain retry has no tools and must answer: it is not told to search on,
// and it does not think.
func TestPlainRetryAsksForTheAnswer(t *testing.T) {
	for _, lang := range []string{"de", "en"} {
		for notice, chunks := range map[string][]vector.SearchChunk{
			prompts.TopicAgentSearchAgainNotice(lang): foundChunks(3, ai.GradeIrrelevant),
			prompts.TopicAgentFewResultsNotice(lang):  foundChunks(1, ai.GradeRelevant),
		} {
			tw, fc, search := questionWiring(t, topicWiringOpts{settings: map[string]*string{"crag_enabled": strPtr("true")}}, emptyTurn(), agentTextTurn("Nichts gefunden."))
			search.chunks = chunks
			tw.send(t, sendMessageRequest{Message: simpleQuestion, Language: lang})
			reqs := fc.requests()
			if len(reqs) != 2 || !strings.Contains(systemMessage(t, reqs[0]), notice) {
				t.Fatalf("%d calls, or the first lacks %q", len(reqs), notice)
			}
			if strings.Contains(systemMessage(t, reqs[1]), notice) {
				t.Errorf("the retry still says %q", notice)
			}
		}
	}
	req := (&topicAgentRun{questions: true}).plainRetry(context.Background(), topicAgentParams{Question: "q"}, "I", &genai.GenerateContentConfig{})
	if tc := req.Config.ThinkingConfig; tc == nil || tc.ThinkingBudget == nil || *tc.ThinkingBudget != 0 {
		t.Errorf("thinking config = %+v", tc)
	}
}

// A normal answer that is empty, too, is no answer: the turn ends with an
// error and stores nothing, with or without a preamble on the screen.
func TestQuestionFallbackWithoutTextFails(t *testing.T) {
	preamble := append([]ai.StreamChunk{{Content: notePad}}, searchTurn()...)
	for name, turns := range map[string][][]ai.StreamChunk{
		"no preamble": {emptyTurn(), emptyTurn()},
		"preamble":    {preamble, emptyTurn(), emptyTurn()},
	} {
		for _, reply := range []string{"", `data: {"choices":[{"index":0,"delta":{"content":" \n"}}]}` + "\n\n"} {
			t.Run(fmt.Sprintf("%s, reply %d bytes", name, len(reply)), func(t *testing.T) {
				tw, _, _ := questionWiring(t, topicWiringOpts{reg: laterHits()}, turns...)
				tw.h.aiResolver = ai.NewConfigResolver(topicWiringConfig{baseURL: sseServer(t, reply+sseDone)})
				out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
				if n := len(storedAnswers(tw.h.store)); n != 0 || strings.Count(out, `"error":"failed to run AI stream"`) != 1 || !strings.HasSuffix(out, sseDone) {
					t.Errorf("%d answers stored:\n%s", n, out)
				}
			})
		}
	}
}
