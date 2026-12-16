package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

func answerResolver(t *testing.T, s *answerServer) *ConfigResolver {
	t.Helper()
	return resolverWithModel(buildChatServer(t, s.handler).URL, "qwen-answer", true)
}

// Oracle: docs/api-contracts/role-requires-reasoning.md — an answer that is
// not streamed reasons as the toggle does. The request must carry the switch
// (gemma-4 does not think without it).
func TestGenerateAnswer_WithEffortAsksForReasoning(t *testing.T) {
	s := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, map[string]string{"reasoning_content": "denke "}, map[string]string{"reasoning_content": "nach"},
			map[string]string{"content": "Die "}, map[string]string{"content": "Antwort."})
	}}
	res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "medium")
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Die Antwort." || res.Reasoning != "denke nach" {
		t.Errorf("got content %q reasoning %q", res.Content, res.Reasoning)
	}
	reqs := s.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	kw, _ := kwargs(reqs[0]).(map[string]any)
	if reqs[0]["reasoning_effort"] != "medium" || kw["enable_thinking"] != true {
		t.Errorf("request does not ask for reasoning: %v", reqs[0])
	}
}

// Oracle: the thinking budget holds for an answer that is not streamed.
func TestGenerateAnswer_ThinkingBudget(t *testing.T) {
	withBudget(t, 5)
	s := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			writeSSE(w, r, thinkingDeltas(200)...)
			return
		}
		writeSSE(w, r, map[string]string{"content": "Antwort."})
	}}
	res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "medium")
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Antwort." {
		t.Errorf("content = %q", res.Content)
	}
	if n := len(s.requests()); n != 2 {
		t.Errorf("%d requests, want 2 (the cut and the continuation)", n)
	}
}

// Oracle: without an effort the request is the unary one, as before.
func TestGenerateAnswer_WithoutEffortStaysUnary(t *testing.T) {
	s := &answerServer{reply: func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Antwort."}}]}`)
	}}
	res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "")
	if err != nil {
		t.Fatal(err)
	}
	req := s.requests()[0]
	if res.Content != "Antwort." || req["stream"] == true || req["reasoning_effort"] != nil || kwargs(req) != nil {
		t.Errorf("content %q, request %v", res.Content, req)
	}
}

// Oracle: the unary completions' retry rule — 5xx is retried, a 4xx is not,
// and an aborted stream never yields its truncated text.
func TestGenerateAnswer_Retries(t *testing.T) {
	ctx := WithRetryBaseDelay(context.Background(), time.Millisecond)
	ok := func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, map[string]string{"content": "Antwort."})
	}
	cases := []struct {
		name     string
		reply    func(n int, w http.ResponseWriter, r *http.Request)
		requests int
		wantErr  bool
	}{
		{"503 then answer", func(n int, w http.ResponseWriter, r *http.Request) {
			if n == 0 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			ok(w, r)
		}, 2, false},
		{"empty stream then answer", func(n int, w http.ResponseWriter, r *http.Request) {
			if n == 0 {
				writeSSE(w, r)
				return
			}
			ok(w, r)
		}, 2, false},
		{"aborted stream then answer", func(n int, w http.ResponseWriter, r *http.Request) {
			if n == 0 {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"abgeschn\"}}]}\n\n")
				_ = http.NewResponseController(w).Flush()
				panic(http.ErrAbortHandler)
			}
			ok(w, r)
		}, 2, false},
		{"always 503", func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}, 3, true},
		{"401", func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}, 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &answerServer{reply: c.reply}
			res, err := GenerateAnswer(ctx, answerResolver(t, s), nil, "q", "s", "", "medium")
			if (err != nil) != c.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, c.wantErr)
			}
			if err == nil && res.Content != "Antwort." {
				t.Errorf("content = %q", res.Content)
			}
			if n := len(s.requests()); n != c.requests {
				t.Errorf("%d requests, want %d", n, c.requests)
			}
		})
	}
}

// Oracle: a caller that goes away gets its context error, not a truncated
// answer.
func TestGenerateAnswer_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"abgeschn\"}}]}\n\n")
		_ = http.NewResponseController(w).Flush()
		cancel()
		<-r.Context().Done()
	}}
	res, err := GenerateAnswer(ctx, answerResolver(t, s), nil, "q", "s", "", "medium")
	if !errors.Is(err, context.Canceled) || res != nil {
		t.Errorf("got %v, %v; want context.Canceled", res, err)
	}
	if n := len(s.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// Oracle: an attempt is bounded as a unary completion is. A provider that
// keeps the stream open cannot hold the request: the attempt ends, is
// retried, and the caller gets an error rather than the truncated text.
func TestGenerateAnswer_HangingStreamTimesOut(t *testing.T) {
	old := collectAnswerTimeout
	collectAnswerTimeout = 50 * time.Millisecond
	t.Cleanup(func() { collectAnswerTimeout = old })
	// The guard only ends the test should the limit be missing.
	ctx, cancel := context.WithTimeout(WithRetryBaseDelay(context.Background(), time.Millisecond), 10*time.Second)
	defer cancel()
	s := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"abgeschn\"}}]}\n\n")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}}
	res, err := GenerateAnswer(ctx, answerResolver(t, s), nil, "q", "s", "", "medium")
	if !errors.Is(err, context.DeadlineExceeded) || res != nil {
		t.Errorf("got %v, %v; want context.DeadlineExceeded", res, err)
	}
	if ctx.Err() != nil {
		t.Error("only the caller's deadline ended the stream")
	}
	if n := len(s.requests()); n != 3 {
		t.Errorf("%d requests, want 3", n)
	}
}

// Oracle: the collected answer is the model's text. A trailing "<" is no tag,
// and the first line keeps the indentation of a code block; only the blank
// lines after the thinking go.
func TestGenerateAnswer_KeepsText(t *testing.T) {
	for in, want := range map[string]string{
		"Use <":                                "Use <",
		"\n\n    if ready:\n        run()\n":   "    if ready:\n        run()",
		"<think>x</think>\n\n    code\n\ntext": "    code\n\ntext",
	} {
		s := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
			writeSSE(w, r, map[string]string{"content": in})
		}}
		res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "medium")
		if err != nil {
			t.Fatal(err)
		}
		if res.Content != want {
			t.Errorf("%q: content = %q, want %q", in, res.Content, want)
		}
	}
}

// Oracle: a connection closed cleanly before [DONE] or a finish_reason is a
// truncated answer and retried; a finish_reason alone completes it.
func TestGenerateAnswer_EOFWithoutDone(t *testing.T) {
	for _, c := range []struct {
		finish   string
		content  string
		requests int
	}{{"null", "Antwort.", 2}, {`"stop"`, "teil", 1}} {
		ctx := WithRetryBaseDelay(context.Background(), time.Millisecond)
		s := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
			if n > 0 {
				writeSSE(w, r, map[string]string{"content": "Antwort."})
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"teil"},"finish_reason":`+c.finish+"}]}\n\n")
		}}
		res, err := GenerateAnswer(ctx, answerResolver(t, s), nil, "q", "s", "", "medium")
		if err != nil {
			t.Fatal(err)
		}
		if n := len(s.requests()); res.Content != c.content || n != c.requests {
			t.Errorf("finish %s: content %q after %d requests, want %q after %d", c.finish, res.Content, n, c.content, c.requests)
		}
	}
}

// Oracle: the thinking budget also holds for thinking inline in the content,
// and the continuation is answer, not thinking. Thinking that closed in time
// is not cut.
func TestGenerateAnswer_InlineThinkingBudget(t *testing.T) {
	withBudget(t, 5)
	for _, c := range []struct {
		thoughts, requests int
	}{{200, 2}, {3, 1}} {
		s := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
			if n > 0 {
				writeSSE(w, r, map[string]string{"content": "Antwort."})
				return
			}
			deltas := []map[string]string{{"content": "<think>"}}
			for range c.thoughts {
				deltas = append(deltas, map[string]string{"content": "t "})
			}
			deltas = append(deltas, map[string]string{"content": "</think>"})
			for range 20 {
				deltas = append(deltas, map[string]string{"content": "\n"})
			}
			writeSSE(w, r, append(deltas, map[string]string{"content": "Antwort."})...)
		}}
		res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "medium")
		if err != nil {
			t.Fatal(err)
		}
		if n := len(s.requests()); res.Content != "Antwort." || res.Reasoning == "" || n != c.requests {
			t.Errorf("%d thoughts: content %q, reasoning %q, %d requests; want %d", c.thoughts, res.Content, res.Reasoning, n, c.requests)
		}
	}
}

// Oracle: inline thinking that arrives closed in one delta is over, whatever
// its length: the answer that follows is not cut.
func TestGenerateAnswer_InlineThinkingInOneDelta(t *testing.T) {
	withBudget(t, 5)
	s := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, map[string]string{"content": "<think>ein langer Gedanke über die Frage</think>"},
			map[string]string{"content": "Antwort."})
	}}
	res, err := GenerateAnswer(context.Background(), answerResolver(t, s), nil, "q", "s", "", "medium")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(s.requests()); res.Content != "Antwort." || n != 1 {
		t.Errorf("content %q after %d requests, want the answer after 1", res.Content, n)
	}
}
