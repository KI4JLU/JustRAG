package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/ai"
)

// longAnswer passes the hold limit, so it streams before the call that follows.
var longAnswer = strings.Repeat("Der Antrag ist bis zum 15.03. beim Prüfungsamt einzureichen [1]. ", 8)

// chunked splits text into n stream chunks and ends the response.
func chunked(text string, n int) []ai.StreamChunk {
	runes := []rune(text)
	var out []ai.StreamChunk
	for i := range n {
		out = append(out, ai.StreamChunk{Content: string(runes[i*len(runes)/n : (i+1)*len(runes)/n])})
	}
	return append(out, ai.StreamChunk{FinishReason: "stop", Done: true})
}

// A model that answers, calls a tool to check, and writes the same answer
// again shows it once; the repeat is the turn's answer, nothing is asked again.
func TestQuestionRepeatedAnswerAfterACallIsShownOnce(t *testing.T) {
	for _, repeat := range [][]ai.StreamChunk{
		agentTextTurn(longAnswer),
		chunked(longAnswer, 5),
		agentTextTurn("\n" + longAnswer + "\n\n"),
		chunked(longAnswer[:200], 2), // stopped inside the repeat
	} {
		rec, fc, err := runHeld(t, true, preambleToolTurn("call-1", longAnswer), repeat)
		if got := strings.Join(rec.content, ""); err != nil || got != longAnswer {
			t.Fatalf("err = %v, content = %q", err, got)
		}
		if n := len(fc.requests()); n != 2 {
			t.Errorf("%d model calls, want 2", n)
		}
	}
}

// What follows the repeat is new and is shown after a blank line.
func TestQuestionRepeatedAnswerKeepsItsAddition(t *testing.T) {
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", longAnswer), chunked(longAnswer+"\n\nZusatz [2].", 4))
	if got := strings.Join(rec.content, ""); err != nil || got != longAnswer+"\n\nZusatz [2]." {
		t.Fatalf("err = %v, content = %q", err, got)
	}
}

// A different answer after the call is no repeat: both stay, as before.
func TestQuestionDifferentAnswerAfterACallStays(t *testing.T) {
	other := "Der Antrag ist bis zum 31.03. einzureichen [2]."
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", longAnswer), agentTextTurn(other))
	if want := []string{longAnswer, "\n\n", other}; err != nil || !slices.Equal(rec.content, want) {
		t.Fatalf("err = %v, content = %q", err, rec.content)
	}
}

// runWithSources runs a question turn with a first search's source on
// scripted model turns.
func runWithSources(t *testing.T, turns ...[]ai.StreamChunk) (string, *agentFakeClient, error) {
	t.Helper()
	fc := &agentFakeClient{turns: turns}
	got, err := runUncited(t, context.Background(), fc, true, true)
	return got, fc, err
}

// A response cut in its call after it repeated the answer (or part of it)
// leaves no echo behind: the retry's repeat is not shown again.
func TestQuestionRepeatCutInACallIsShownOnce(t *testing.T) {
	huge := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: strings.Repeat("x", topicAgentMaxToolArgBytes+1)}}}
	for name, cut := range map[string]string{"whole repeat": longAnswer, "part of it": longAnswer[:200]} {
		t.Run(name, func(t *testing.T) {
			rec, _, err := runHeld(t, true,
				preambleToolTurn("call-1", longAnswer),
				[]ai.StreamChunk{{Content: cut}, huge},
				agentTextTurn(longAnswer))
			if got := strings.Join(rec.content, ""); err != nil || got != longAnswer {
				t.Fatalf("err = %v, content = %q", err, got)
			}
		})
	}
}

// A short tail without a citation after a repeat is part of a cited answer:
// it is shown, and nothing is asked again.
func TestQuestionRepeatWithAnUncitedTailIsAnswered(t *testing.T) {
	tail := "Weitere Angaben habe ich nicht gefunden."
	logs := captureLogs(t)
	got, fc, err := runWithSources(t, preambleToolTurn("call-1", longAnswer), agentTextTurn(longAnswer+"\n\n"+tail))
	if err != nil || got != longAnswer+"\n\n"+tail || len(fc.requests()) != 2 {
		t.Fatalf("err = %v, %d calls, content = %q", err, len(fc.requests()), got)
	}
	if strings.Contains(logs.String(), "uncited_reply_retry") {
		t.Errorf("the tail was held for a retry: %s", logs)
	}
}

// A held note is replaced by a retry that repeats the shown answer: the note
// stays off the screen and the answer is shown once.
func TestQuestionNoteThenRepeatedRetryShowsTheAnswerOnce(t *testing.T) {
	logs := captureLogs(t)
	got, fc, err := runWithSources(t, preambleToolTurn("call-1", longAnswer), agentTextTurn(noteReply), agentTextTurn(longAnswer))
	if err != nil || got != longAnswer || len(fc.requests()) != 3 {
		t.Fatalf("err = %v, %d calls, content = %q", err, len(fc.requests()), got)
	}
	if !strings.Contains(logs.String(), "outcome=answered") {
		t.Errorf("log: %s", logs)
	}
}

// A rewrite of the shown answer after a call (a few words changed) is not
// shown a second time; it counts as the answer.
func TestQuestionRewrittenAnswerAfterACallIsDropped(t *testing.T) {
	logs := captureLogs(t)
	rewrite := strings.Replace(longAnswer, "beim Prüfungsamt", "im Prüfungsamt", 3)
	rec, fc, err := runHeld(t, true, preambleToolTurn("call-1", longAnswer), chunked(rewrite, 3))
	if got := strings.Join(rec.content, ""); err != nil || got != longAnswer || len(fc.requests()) != 2 {
		t.Fatalf("err = %v, %d calls, content = %q", err, len(fc.requests()), got)
	}
	if !strings.Contains(logs.String(), "rewrite_dropped") {
		t.Errorf("log: %s", logs)
	}
}

// A rewrite that corrects or adds a figure, or adds a paragraph, is new: it
// is shown after the first version.
func TestQuestionRewriteWithNewContentIsShown(t *testing.T) {
	for name, second := range map[string]string{
		"corrected date": strings.Replace(longAnswer, "15.03.", "31.03.", 1),
		"new paragraph": strings.Replace(longAnswer, "beim", "im", 3) +
			"\n\nDie Unterlagen können auch online über das Portal hochgeladen werden, eine Bestätigung kommt per E-Mail [2].",
	} {
		t.Run(name, func(t *testing.T) {
			rec, _, err := runHeld(t, true, preambleToolTurn("call-1", longAnswer), chunked(second, 3))
			if got := strings.Join(rec.content, ""); err != nil || got != longAnswer+"\n\n"+strings.TrimSpace(second) {
				t.Fatalf("err = %v, content = %q", err, got)
			}
		})
	}
}

// A different answer after a long shown note streams once its start shows that
// it is no rewrite; it is not held to its end.
func TestQuestionDifferentLongAnswerAfterANoteStreams(t *testing.T) {
	other := strings.Repeat("Die Bibliothek ist montags bis freitags von 8 bis 20 Uhr geöffnet [1]. ", 8)
	rec, _, err := runHeld(t, true, preambleToolTurn("call-1", notePad), chunked(other, 8))
	if got := strings.Join(rec.content, ""); err != nil || got != notePad+"\n\n"+other {
		t.Fatalf("err = %v, content = %q", err, got)
	}
	if len(rec.content) < 5 {
		t.Errorf("the answer did not stream: %d content frames", len(rec.content))
	}
}

func TestAddsNothing(t *testing.T) {
	a := "Der Antrag ist bis zum 15.03. beim Prüfungsamt einzureichen [1]. Zuständig ist Raum B 12 [2]. Das gilt nicht für Gasthörer."
	for _, c := range []struct {
		b    string
		want bool
	}{
		{a, true},
		{strings.Replace(a, "beim", "im", 1), true},
		{strings.Replace(a, "Raum B 12", "Raum B 14", 1), false}, // a corrected figure
		{strings.Replace(a, "[2]", "[3]", 1), false},             // another source
		{a + " Die Frist kann auf Antrag verlängert werden.", false},
		{strings.Replace(a, "beim Prüfungsamt", "beim Dekanat", 1), false}, // one new content word
		{strings.Replace(a, "einzureichen", "unzulässig einzureichen", 1), false},
		{strings.Replace(a, "ist bis", "ist nicht bis", 1), false}, // a negation, "nicht" is not new
		{strings.Replace(a, "ist bis", "ist nicht bis", 1) + " Das gilt nicht für Gasthörer.", false},
		{"", false},
	} {
		if got := addsNothing(c.b, a); got != c.want {
			t.Errorf("addsNothing(%q) = %v, want %v", c.b, got, c.want)
		}
	}
}

func TestSimilarStart(t *testing.T) {
	shown := strings.Repeat("Der Antrag ist bis zum 15.03. beim Prüfungsamt einzureichen [1]. ", 8)
	if !similarStart(strings.Replace(shown, "beim", "im", 2)[:420], shown) {
		t.Error("a reworded start is no rewrite")
	}
	if similarStart(strings.Repeat("Die Bibliothek öffnet um 8 Uhr [2]. ", 12), shown) {
		t.Error("another text counts as a rewrite")
	}
}

// stallClient plays scripted turns; a turn in stall goes silent after its
// chunks (thinking only), so the stream watch cuts it in its answer.
type stallClient struct {
	agentFakeClient
	stall   map[int]bool
	scripts [][]ai.StreamChunk
	n       int
}

func (c *stallClient) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	i := c.n
	c.n++
	var chunks []ai.StreamChunk
	if i < len(c.scripts) {
		chunks = c.scripts[i]
	}
	if !c.stall[i] {
		ch := make(chan ai.StreamChunk, len(chunks)+1)
		for _, chunk := range chunks {
			ch <- chunk
		}
		if len(chunks) == 0 {
			ch <- ai.StreamChunk{FinishReason: "stop", Done: true}
		}
		close(ch)
		return ch, nil
	}
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		for _, chunk := range chunks {
			select {
			case ch <- chunk:
			case <-ctx.Done():
				return
			}
		}
		for {
			select {
			case ch <- ai.StreamChunk{ReasoningContent: "x"}:
				time.Sleep(time.Millisecond)
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func runStall(t *testing.T, stall map[int]bool, turns ...[]ai.StreamChunk) (string, *stallClient, error) {
	t.Helper()
	client := &stallClient{stall: stall, scripts: turns}
	p := topicAgentTestParams(false)
	p.Questions = true
	h := topicAgentHandler(client, topicAgentRegistry(t))
	h.topicAgent.noTextLimit, h.topicAgent.totalLimit = 300*time.Millisecond, 5*time.Second
	var rec topicRecorder
	_, err := h.runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	return strings.Join(rec.content, ""), client, err
}

// A response cut in its answer after it repeated the whole shown answer adds
// nothing: the shown answer is the turn's answer, no retry, no normal answer.
func TestQuestionRepeatCutInItsAnswerIsAnswered(t *testing.T) {
	got, client, err := runStall(t, map[int]bool{1: true},
		preambleToolTurn("call-1", longAnswer),
		[]ai.StreamChunk{{Content: longAnswer}})
	if err != nil || got != longAnswer || client.n != 2 {
		t.Fatalf("err = %v, %d calls, content = %q", err, client.n, got)
	}
}

// The final retry cut after a repeat counts as answered; a different short
// text it still held is shown.
func TestQuestionRetryCutAfterARepeat(t *testing.T) {
	huge := ai.StreamChunk{ToolCallDeltas: []ai.ToolCallDelta{{Index: 0, ID: "c", Name: "kb_search", Arguments: strings.Repeat("x", topicAgentMaxToolArgBytes+1)}}}
	for name, c := range map[string]struct {
		retry []ai.StreamChunk
		stall bool
		want  string
	}{
		"repeat, cut in a call":     {[]ai.StreamChunk{{Content: longAnswer}, huge}, false, longAnswer},
		"repeat, cut in its answer": {[]ai.StreamChunk{{Content: longAnswer}}, true, longAnswer},
		"short text, cut in a call": {[]ai.StreamChunk{{Content: "Kurz gesagt: bis Mitte März [1]."}, huge}, false, longAnswer + "\n\nKurz gesagt: bis Mitte März [1]."},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := runStall(t, map[int]bool{2: c.stall},
				preambleToolTurn("call-1", longAnswer), emptyTurn(), c.retry)
			if err != nil || got != c.want {
				t.Fatalf("err = %v, content = %q", err, got)
			}
		})
	}
}
