package chat

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/ai"
)

// runHeld runs a question turn (or a document turn) on scripted model turns.
func runHeld(t *testing.T, questions bool, turns ...[]ai.StreamChunk) (*topicRecorder, *agentFakeClient, error) {
	t.Helper()
	fc := &agentFakeClient{turns: turns}
	p := topicAgentTestParams(false)
	p.Questions = questions
	rec := &topicRecorder{}
	_, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	return rec, fc, err
}

// Text before a call is held and dropped, in one response or several, and it
// owes no blank line before the answer.
func TestQuestionPreambleBeforeACallIsDropped(t *testing.T) {
	rec, _, err := runHeld(t, true,
		preambleToolTurn("call-1", "Ich prüfe kurz die Quellen."),
		preambleToolTurn("call-2", "Noch eine Notiz."),
		topicToolTurn("call-3", "kb_search", `{"query":"y"}`),
		agentTextTurn("Die Summe beträgt 84."))
	if got := strings.Join(rec.content, ""); err != nil || got != "Die Summe beträgt 84." {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// Past the limit the text is no preamble any more: it streams, and the
// blank line before the next text is owed as before.
func TestQuestionLongTextBeforeACallStays(t *testing.T) {
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", notePad), agentTextTurn("Antwort."))
	if want := []string{notePad, "\n\n", "Antwort."}; err != nil || !slices.Equal(rec.content, want) {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// A short answer without a call is written at the end of its response.
func TestQuestionShortAnswerIsShown(t *testing.T) {
	rec, _, err := runHeld(t, true, agentTextTurn("Ja."))
	if err != nil || !slices.Equal(rec.content, []string{"Ja."}) {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// Text streams from the chunk that passes the limit on, not later.
func TestQuestionHoldEndsAtTheLimit(t *testing.T) {
	chunk := strings.Repeat("ä", 100)
	var chunks []ai.StreamChunk
	for range 6 {
		chunks = append(chunks, ai.StreamChunk{Content: chunk})
	}
	chunks = append(chunks, ai.StreamChunk{FinishReason: "stop", Done: true})
	rec, _, err := runHeld(t, true, chunks)
	// Four chunks are exactly the limit and stay held; the fifth passes it.
	if want := []string{strings.Repeat("ä", 500), chunk}; err != nil || !slices.Equal(rec.content, want) {
		t.Fatalf("err = %v, content lengths = %d", err, len(rec.content))
	}
	if topicAgentPreambleLimit != 400 {
		t.Errorf("the test assumes a limit of 400, got %d", topicAgentPreambleLimit)
	}
}

// Whitespace stays empty, held or not, also next to a call.
func TestQuestionHeldWhitespace(t *testing.T) {
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", " \n"), agentTextTurn("Antwort."))
	if got := strings.Join(rec.content, ""); err != nil || got != "Antwort." {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
	rec, _, err = runHeld(t, true, agentTextTurn(" \n"), agentTextTurn(" "))
	if !errors.Is(err, errTopicAgentEmpty) || len(rec.content) != 0 {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// A preamble alone is no answer: the plain retry follows, and when the model
// answers nothing again the turn is empty (the normal answer follows).
func TestQuestionPreambleAloneIsNoAnswer(t *testing.T) {
	rec, fc, err := runHeld(t, true, preambleToolTurn("call-1", "Ich rechne."), emptyTurn(), emptyTurn())
	if !errors.Is(err, errTopicAgentEmpty) || !errors.Is(err, errTopicAgentNoAnswer) || len(rec.content) != 0 || len(fc.requests()) != 3 {
		t.Fatalf("err = %v, content = %q, %d calls", err, rec.content, len(fc.requests()))
	}
}

// In the final retry the calls are ignored, so text next to one is the answer.
func TestQuestionRetryKeepsTextNextToACall(t *testing.T) {
	rec, _, err := runHeld(t, true, emptyTurn(), preambleToolTurn("call-9", "Antwort."))
	if err != nil || !slices.Equal(rec.content, []string{"Antwort."}) {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// What happens to held text when the run fails.
func TestQuestionHeldTextOnErrors(t *testing.T) {
	t.Run("model error after a short reply: dropped, the normal answer may follow", func(t *testing.T) {
		// The reply streams its text, then the stream breaks.
		fc := failingAgentClient{&agentFakeClient{turns: [][]ai.StreamChunk{
			{{Content: "Der Satz"}, {Done: true, Err: errors.New("connection reset")}}}}}
		p := topicAgentTestParams(false)
		p.Questions = true
		var rec topicRecorder
		_, err := topicAgentHandler(fc, topicAgentRegistry(t)).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if !errors.Is(err, errTopicAgentEmpty) || !errors.Is(err, errTopicAgentNoAnswer) || len(rec.content) != 0 {
			t.Fatalf("err = %v, content = %q", err, rec.content)
		}
	})
	t.Run("cut in its answer while held: dropped, plain retry answers", func(t *testing.T) {
		thought := ai.StreamChunk{ReasoningContent: "x"}
		client := &loopClient{first: []ai.StreamChunk{{Content: "Der Satz beträgt"}}, loop: &thought,
			agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Antwort.")}}}
		p := topicAgentTestParams(false)
		p.Questions = true
		h := topicAgentHandler(client, topicAgentRegistry(t))
		h.topicAgent.noTextLimit, h.topicAgent.totalLimit = 300*time.Millisecond, 5*time.Second
		var rec topicRecorder
		_, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if err != nil || strings.Join(rec.content, "") != "Antwort." || client.calls.Load() != 2 {
			t.Fatalf("err = %v, content = %q, %d calls", err, rec.content, client.calls.Load())
		}
	})
	t.Run("cut in its answer after it streamed: the turn fails", func(t *testing.T) {
		thought := ai.StreamChunk{ReasoningContent: "x"}
		client := &loopClient{first: []ai.StreamChunk{{Content: notePad}}, loop: &thought}
		p := topicAgentTestParams(false)
		p.Questions = true
		h := topicAgentHandler(client, topicAgentRegistry(t))
		h.topicAgent.noTextLimit, h.topicAgent.totalLimit = 300*time.Millisecond, 5*time.Second
		var rec topicRecorder
		_, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if err == nil || errors.Is(err, errTopicAgentNoAnswer) || strings.Join(rec.content, "") != notePad || client.calls.Load() != 1 {
			t.Fatalf("err = %v, content = %d bytes, %d calls", err, len(strings.Join(rec.content, "")), client.calls.Load())
		}
	})
	t.Run("cut in a call after a preamble: dropped, plain retry answers", func(t *testing.T) {
		arg := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: " "}}}
		client := &loopClient{first: []ai.StreamChunk{{Content: "Ich suche weiter."}}, loop: &arg,
			agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn("Antwort.")}}}
		p := topicAgentTestParams(false)
		p.Questions = true
		h := topicAgentHandler(client, topicAgentRegistry(t))
		h.topicAgent.noTextLimit, h.topicAgent.totalLimit = 300*time.Millisecond, 5*time.Second
		var rec topicRecorder
		_, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
		if err != nil || strings.Join(rec.content, "") != "Antwort." {
			t.Fatalf("err = %v, content = %q", err, rec.content)
		}
	})
}

// A document turn writes at once and keeps its preamble.
func TestDocumentTurnPreambleIsNotHeld(t *testing.T) {
	rec, _, err := runHeld(t, false, preambleToolTurn("call-1", "Ich suche."), agentTextTurn("Antwort."))
	if want := []string{"Ich suche.", "\n\n", "Antwort."}; err != nil || !slices.Equal(rec.content, want) {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// The limit counts from the first word: blank lines before a short note do
// not push it past the limit.
func TestQuestionHoldCountsFromTheFirstWord(t *testing.T) {
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", strings.Repeat(" \n", 300)+"Ich prüfe."), agentTextTurn("Antwort."))
	if got := strings.Join(rec.content, ""); err != nil || got != "Antwort." {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// afterEmptyClient serves one empty reply, then plays first and loop until the
// call is cut: the final retry is the one that goes wrong.
type afterEmptyClient struct {
	agentFakeClient
	first []ai.StreamChunk
	loop  ai.StreamChunk
	calls int
}

func (c *afterEmptyClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	c.calls++
	if c.calls == 1 {
		return c.agentFakeClient.StreamChatCompletion(ctx, req)
	}
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		next := slices.Clone(c.first)
		for {
			chunk := c.loop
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

// The final retry streams at once: its text is the answer, whatever ends it.
func TestQuestionRetryStreamsAtOnce(t *testing.T) {
	huge := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: strings.Repeat("x", topicAgentMaxToolArgBytes+1)}}}
	thought := ai.StreamChunk{ReasoningContent: "x"}
	for name, c := range map[string]struct {
		first   []ai.StreamChunk
		loop    ai.StreamChunk
		content string
		fails   bool
	}{
		"cut in a call": {[]ai.StreamChunk{{Content: "Antwort."}, huge}, huge, "Antwort.", false},
		"silence":       {[]ai.StreamChunk{{Content: "Antwort"}}, thought, "Antwort", true},
		"transport":     {[]ai.StreamChunk{{Content: "Antwort"}, {Done: true, Err: errors.New("connection reset")}}, thought, "Antwort", true},
	} {
		t.Run(name, func(t *testing.T) {
			client := &afterEmptyClient{agentFakeClient: agentFakeClient{turns: [][]ai.StreamChunk{emptyTurn()}}, first: c.first, loop: c.loop}
			p := topicAgentTestParams(false)
			p.Questions = true
			h := topicAgentHandler(client, topicAgentRegistry(t))
			h.topicAgent.noTextLimit, h.topicAgent.totalLimit = 300*time.Millisecond, 5*time.Second
			var rec topicRecorder
			_, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
			if got := strings.Join(rec.content, ""); got != c.content || (err != nil) != c.fails || errors.Is(err, errTopicAgentEmpty) || errors.Is(err, errTopicAgentNoAnswer) {
				t.Fatalf("err = %v, content = %q", err, got)
			}
		})
	}
}
