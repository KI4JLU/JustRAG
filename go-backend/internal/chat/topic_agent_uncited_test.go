package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
)

// runUncited runs a turn that has a first search's source (or none).
func runUncited(t *testing.T, ctx context.Context, client adkbridge.ChatClient, questions, sources bool) (string, error) {
	t.Helper()
	p := topicAgentTestParams(false)
	p.Questions = questions
	if sources {
		p.FirstSources = []ChatSource{{Index: 1, FileName: "a.pdf", Content: "Der Wert ist 5."}}
	}
	var rec topicRecorder
	_, err := topicAgentHandler(client, topicAgentRegistry(t)).runTopicAgent(ctx, p, rec.onContent, rec.onStep)
	return strings.Join(rec.content, ""), err
}

const noteReply = "Die Frage enthält zwei Annahmen, die ich zuerst prüfen muss."

// A short reply without a citation, on a turn with sources, is asked for once
// more; the retry's answer is shown, the note is not.
func TestQuestionUncitedReplyIsAskedAgain(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply), agentTextTurn("Der Wert ist 5 [1].")}}
	got, err := runUncited(t, context.Background(), fc, true, true)
	if err != nil || got != "Der Wert ist 5 [1]." || len(fc.requests()) != 2 {
		t.Fatalf("err = %v, content = %q, %d calls", err, got, len(fc.requests()))
	}
	if len(fc.requests()[1].Tools) != 0 {
		t.Error("the retry offers tools")
	}
}

// Without an answer from the retry, the held reply is the answer.
func TestQuestionUncitedReplyIsKept(t *testing.T) {
	empty := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply), emptyTurn()}}
	if got, err := runUncited(t, context.Background(), empty, true, true); err != nil || got != noteReply {
		t.Errorf("empty retry: err = %v, content = %q", err, got)
	}
	// The retry's call fails before any text.
	failing := failingAgentClient{&agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply)}}}
	if got, err := runUncited(t, context.Background(), failing, true, true); err != nil || got != noteReply {
		t.Errorf("failing retry: err = %v, content = %q", err, got)
	}
	// Whitespace only is no text of the retry.
	blank := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply), agentTextTurn(" \n")}}
	if got, err := runUncited(t, context.Background(), blank, true, true); err != nil || got != noteReply {
		t.Errorf("blank retry: err = %v, content = %q", err, got)
	}
}

// A retry that wrote text and then failed is an error as today; the held
// reply is not added.
func TestQuestionUncitedRetryFailsAfterText(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply),
		{{Content: "Der Wert"}, {Done: true, Err: errors.New("connection reset")}}}}
	got, err := runUncited(t, context.Background(), fc, true, true)
	if err == nil || errors.Is(err, errTopicAgentEmpty) || errors.Is(err, errTopicAgentNoAnswer) || got != "Der Wert" {
		t.Fatalf("err = %v, content = %q", err, got)
	}
}

// No retry: no sources, a citation, a long reply, a document turn.
func TestQuestionRepliesThatAreNotAskedAgain(t *testing.T) {
	long := strings.Repeat("Der Wert ist fünf, weil die Quelle es so sagt. ", 12)
	for name, c := range map[string]struct {
		reply             string
		questions, source bool
	}{
		"no sources":    {noteReply, true, false},
		"cited":         {"Der Wert ist 5 [1].", true, true},
		"cited, two":    {"Der Wert ist 5 [1, 2].", true, true},
		"long":          {long, true, true},
		"document turn": {noteReply, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(c.reply), agentTextTurn("zweite")}}
			got, err := runUncited(t, context.Background(), fc, c.questions, c.source)
			if err != nil || got != c.reply || len(fc.requests()) != 1 {
				t.Fatalf("err = %v, content = %d bytes, %d calls", err, len(got), len(fc.requests()))
			}
		})
	}
}

// cancelOnDone cancels the turn as the first reply ends.
type cancelOnDone struct {
	*agentFakeClient
	cancel context.CancelFunc
}

func (c cancelOnDone) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	in, err := c.agentFakeClient.StreamChatCompletion(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make(chan ai.StreamChunk)
	go func() {
		defer close(out)
		for ch := range in {
			out <- ch
			if ch.Done {
				time.Sleep(20 * time.Millisecond) // the reply is processed
				c.cancel()
			}
		}
	}()
	return out, nil
}

// A cancelled turn is not asked again.
func TestQuestionUncitedReplyOfACancelledTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fc := cancelOnDone{&agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply), agentTextTurn("zweite")}}, cancel}
	got, err := runUncited(t, ctx, fc, true, true)
	if n := len(fc.requests()); n != 1 || strings.Contains(got, "zweite") || err == nil {
		t.Fatalf("%d model calls, content %q, err %v; want 1 call and an error", n, got, err)
	}
}
