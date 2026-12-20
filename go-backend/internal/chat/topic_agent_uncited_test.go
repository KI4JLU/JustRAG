package chat

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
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

// captureLogs returns what the turn logs.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	return &logs
}

const noteReply = "Die Frage enthält zwei Annahmen, die ich zuerst prüfen muss."

// A short reply without a citation, on a turn with sources, is asked for once
// more; the retry's answer is shown, the note is not.
func TestQuestionUncitedReplyIsAskedAgain(t *testing.T) {
	logs := captureLogs(t)
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply), agentTextTurn("Der Wert ist 5 [1].")}}
	got, err := runUncited(t, context.Background(), fc, true, true)
	if err != nil || got != "Der Wert ist 5 [1]." || len(fc.requests()) != 2 {
		t.Fatalf("err = %v, content = %q, %d calls", err, got, len(fc.requests()))
	}
	if len(fc.requests()[1].Tools) != 0 {
		t.Error("the retry offers tools")
	}
	if !strings.Contains(logs.String(), "outcome=answered") {
		t.Errorf("log: %s", logs)
	}
}

// Without an answer from the retry, the held reply is the answer.
func TestQuestionUncitedReplyIsKept(t *testing.T) {
	logs := captureLogs(t)
	defer func() {
		if n := strings.Count(logs.String(), "outcome=kept"); n != 3 {
			t.Errorf("%d kept outcomes logged: %s", n, logs)
		}
	}()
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
	logs := captureLogs(t)
	defer func() {
		if !strings.Contains(logs.String(), "outcome=failed") || strings.Contains(logs.String(), "Der Wert") {
			t.Errorf("log: %s", logs)
		}
	}()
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

// blockAfterFirst serves its scripted turns, then holds every call until the
// turn's context ends.
type blockAfterFirst struct{ *agentFakeClient }

func (c blockAfterFirst) StreamChatCompletion(ctx context.Context, req ai.ChatRequest) (<-chan ai.StreamChunk, error) {
	c.mu.Lock()
	done := len(c.turns) == 0
	c.mu.Unlock()
	if !done {
		return c.agentFakeClient.StreamChatCompletion(ctx, req)
	}
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.mu.Unlock()
	ch := make(chan ai.StreamChunk)
	go func() {
		defer close(ch)
		<-ctx.Done()
	}()
	return ch, nil
}

// When the turn's time runs out during the retry, the held reply is the
// answer; a cancel shows nothing more. (A synchronous turn saves with its own
// context, not the timed one; an async turn is ended by the runner's timer,
// which cancels the work, so the answer is not saved from there.)
func TestQuestionUncitedReplyWhenTheTimeRunsOut(t *testing.T) {
	run := func(end func(context.Context) (context.Context, context.CancelFunc)) (string, error) {
		ctx, cancel := end(context.Background())
		defer cancel()
		fc := blockAfterFirst{&agentFakeClient{turns: [][]ai.StreamChunk{agentTextTurn(noteReply)}}}
		return runUncited(t, ctx, fc, true, true)
	}
	got, err := run(func(c context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(c, 150*time.Millisecond)
	})
	if err != nil || got != noteReply {
		t.Errorf("deadline: err = %v, content = %q", err, got)
	}
	got, err = run(func(c context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(c)
		time.AfterFunc(150*time.Millisecond, cancel)
		return ctx, cancel
	})
	if err == nil || got != "" {
		t.Errorf("cancel: err = %v, content = %q", err, got)
	}
}

// Sources found by a later search count; an earlier long preamble stays on
// the screen and the kept reply follows it after one blank line.
func TestQuestionUncitedReplyAfterALaterSearch(t *testing.T) {
	fc := &agentFakeClient{turns: [][]ai.StreamChunk{
		preambleToolTurn("call-1", notePad), agentTextTurn(noteReply), emptyTurn()}}
	p := topicAgentTestParams(false)
	p.Questions = true
	var rec topicRecorder
	_, err := topicAgentHandler(fc, laterHits()).runTopicAgent(context.Background(), p, rec.onContent, rec.onStep)
	if want := notePad + "\n\n" + noteReply; err != nil || strings.Join(rec.content, "") != want || len(fc.requests()) != 3 {
		t.Fatalf("err = %v, content = %q, %d calls", err, rec.content, len(fc.requests()))
	}
}

// Through the whole send: the stored answer is what was shown, and the
// normal answer does not take over.
func TestQuestionUncitedReplyIsSavedAsShown(t *testing.T) {
	tw, _, _ := questionWiring(t, topicWiringOpts{}, agentTextTurn(noteReply), emptyTurn())
	out := tw.send(t, sendMessageRequest{Message: simpleQuestion})
	ans := storedAnswer(t, tw.h.store)
	if ans.Content != noteReply || shownText(t, out) != noteReply || tw.answers.Load() != 0 || strings.Contains(out, `"error"`) {
		t.Errorf("stored %q, shown %q, %d normal answers:\n%s", ans.Content, shownText(t, out), tw.answers.Load(), out)
	}
}
