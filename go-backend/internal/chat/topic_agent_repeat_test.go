package chat

import (
	"slices"
	"strings"
	"testing"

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
