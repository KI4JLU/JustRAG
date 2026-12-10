package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// answerServer is a streaming chat endpoint whose n-th request (from 0) is
// answered by reply; it records every request body.
type answerServer struct {
	mu     sync.Mutex
	bodies []map[string]any
	reply  func(n int, w http.ResponseWriter, r *http.Request)
}

func (s *answerServer) handler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	s.mu.Lock()
	n := len(s.bodies)
	s.bodies = append(s.bodies, body)
	s.mu.Unlock()
	s.reply(n, w, r)
}

func (s *answerServer) requests() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.bodies...)
}

// writeSSE streams deltas (each a "content" or "reasoning_content" map) and
// [DONE]; it stops early when the client goes away.
func writeSSE(w http.ResponseWriter, r *http.Request, deltas ...map[string]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fl := w.(http.Flusher)
	for _, d := range deltas {
		if r.Context().Err() != nil {
			return
		}
		b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"index": 0, "delta": d}}})
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	fl.Flush()
}

func thinkingDeltas(n int) []map[string]string {
	out := make([]map[string]string, n)
	for i := range out {
		out[i] = map[string]string{"reasoning_content": fmt.Sprintf("t%d ", i)}
	}
	return out
}

func withBudget(t *testing.T, n int) {
	t.Helper()
	old := answerThinkingBudget
	answerThinkingBudget = n
	t.Cleanup(func() { answerThinkingBudget = old })
}

func streamAnswerText(t *testing.T, resolver *ConfigResolver, effort string) (reasoning, content string) {
	t.Helper()
	ch, err := StreamCompletion(context.Background(), resolver, "q", "sys", "", effort, 0.2)
	if err != nil {
		t.Fatalf("StreamCompletion: %v", err)
	}
	var r, c strings.Builder
	done := false
	for e := range ch {
		if e.Done {
			if e.Err != nil {
				t.Fatalf("stream ended with error: %v", e.Err)
			}
			done = true
		}
		r.WriteString(e.Reasoning)
		c.WriteString(e.Content)
	}
	if !done {
		t.Fatal("no Done event")
	}
	return r.String(), c.String()
}

func kwargs(body map[string]any) any { return body["chat_template_kwargs"] }

// Reasoning off must switch thinking off for a reasoning-flagged model (it
// thinks by default) and leave other models' requests as they were.
func TestStreamAnswer_ReasoningOffSwitchesThinkingOff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reasoning bool
		want      any
	}{
		{"flagged model", true, map[string]any{"enable_thinking": false}},
		{"unflagged model", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
				writeSSE(w, r, map[string]string{"content": "answer"})
			}}
			srv := buildChatServer(t, fake.handler)
			_, content := streamAnswerText(t, resolverWithModel(srv.URL, "qwen-off", tc.reasoning), "")
			if content != "answer" {
				t.Errorf("content = %q", content)
			}
			reqs := fake.requests()
			if len(reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(reqs))
			}
			if got := kwargs(reqs[0]); fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("chat_template_kwargs = %v, want %v", got, tc.want)
			}
		})
	}
}

// An endpoint that rejects chat_template_kwargs gets the stream request once
// more without them, and later ones without asking.
func TestStreamAnswer_KwargsRejectedRetriesWithout(t *testing.T) {
	fake := &answerServer{}
	fake.reply = func(_ int, w http.ResponseWriter, r *http.Request) {
		if kwargs(fake.requests()[len(fake.requests())-1]) != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unknown field chat_template_kwargs"}`))
			return
		}
		writeSSE(w, r, map[string]string{"content": "answer"})
	}
	srv := buildChatServer(t, fake.handler)
	resolver := resolverWithModel(srv.URL, "qwen-rejecting", true)

	if _, content := streamAnswerText(t, resolver, ""); content != "answer" {
		t.Fatalf("content = %q", content)
	}
	if got := len(fake.requests()); got != 2 {
		t.Fatalf("requests = %d, want 2 (rejected, retry)", got)
	}
	if _, content := streamAnswerText(t, resolver, ""); content != "answer" {
		t.Fatalf("second content = %q", content)
	}
	reqs := fake.requests()
	if len(reqs) != 3 || kwargs(reqs[2]) != nil {
		t.Errorf("second call: %d requests, last kwargs %v; want 3 and none", len(reqs), kwargs(reqs[len(reqs)-1]))
	}
}

// Thinking that ends within the budget is one request, passed through.
func TestStreamAnswer_ThinkingWithinBudget(t *testing.T) {
	withBudget(t, 100)
	fake := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, append(thinkingDeltas(3), map[string]string{"content": "answer"})...)
	}}
	srv := buildChatServer(t, fake.handler)
	reasoning, content := streamAnswerText(t, resolverWithModel(srv.URL, "qwen-short", true), "medium")
	if reasoning != "t0 t1 t2 " || content != "answer" {
		t.Errorf("reasoning %q, content %q", reasoning, content)
	}
	reqs := fake.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	if got := fmt.Sprint(kwargs(reqs[0])); got != "map[enable_thinking:true]" {
		t.Errorf("chat_template_kwargs = %s", got)
	}
}

// Past the budget the first stream is cut and the assistant message is
// continued with the thinking so far, closed; the answer comes from there.
func TestStreamAnswer_BudgetCutContinuesTheMessage(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			writeSSE(w, r, thinkingDeltas(500)...)
			return
		}
		// A reasoning parser that does not know the thinking was closed
		// labels the answer reasoning: it must reach the caller as content.
		writeSSE(w, r, map[string]string{"reasoning_content": "ans"}, map[string]string{"content": "wer"})
	}}
	srv := buildChatServer(t, fake.handler)
	reasoning, content := streamAnswerText(t, resolverWithModel(srv.URL, "Qwen3-budget", true), "medium")

	if reasoning != "t0 t1 t2 t3 t4 " {
		t.Errorf("reasoning = %q, want the five chunks before the cut", reasoning)
	}
	if content != "answer" {
		t.Errorf("content = %q, want %q", content, "answer")
	}
	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	cont := reqs[1]
	if cont["continue_final_message"] != true || cont["add_generation_prompt"] != false {
		t.Errorf("continuation flags: continue_final_message=%v add_generation_prompt=%v", cont["continue_final_message"], cont["add_generation_prompt"])
	}
	if _, ok := cont["reasoning_effort"]; ok {
		t.Error("continuation must not ask for reasoning again")
	}
	if got := fmt.Sprint(kwargs(cont)); got != "map[enable_thinking:false]" {
		t.Errorf("continuation chat_template_kwargs = %s", got)
	}
	msgs, _ := cont["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	want := "<think>\nt0 t1 t2 t3 t4\n\n" + thinkingBudgetCloser + "\n</think>\n\n"
	if last["role"] != "assistant" || last["content"] != want {
		t.Errorf("last message = %v, want assistant %q", last, want)
	}
	if len(msgs) != 3 {
		t.Errorf("continuation messages = %d, want system, user, assistant", len(msgs))
	}
}

// When the endpoint refuses the continuation, the turn is answered with
// thinking off instead of failing.
func TestStreamAnswer_BudgetCutFallsBackToThinkingOff(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		switch n {
		case 0:
			writeSSE(w, r, thinkingDeltas(500)...)
		case 1:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"continue_final_message not supported"}`))
		default:
			writeSSE(w, r, map[string]string{"content": "answer"})
		}
	}}
	srv := buildChatServer(t, fake.handler)
	_, content := streamAnswerText(t, resolverWithModel(srv.URL, "qwen-fallback", true), "medium")
	if content != "answer" {
		t.Errorf("content = %q", content)
	}
	reqs := fake.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (thinking, refused continuation, fallback)", len(reqs))
	}
	fb := reqs[2]
	if _, ok := fb["continue_final_message"]; ok {
		t.Error("fallback must be a plain request")
	}
	if got := fmt.Sprint(kwargs(fb)); got != "map[enable_thinking:false]" {
		t.Errorf("fallback chat_template_kwargs = %s", got)
	}
	msgs, _ := fb["messages"].([]any)
	if len(msgs) != 2 {
		t.Errorf("fallback messages = %d, want the original two", len(msgs))
	}
}

// A model whose template is not Qwen's gets no continuation: straight to
// thinking off.
func TestStreamAnswer_BudgetCutNonQwenGoesStraightToThinkingOff(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			writeSSE(w, r, thinkingDeltas(500)...)
			return
		}
		writeSSE(w, r, map[string]string{"content": "answer"})
	}}
	srv := buildChatServer(t, fake.handler)
	_, content := streamAnswerText(t, resolverWithModel(srv.URL, "gemma-thinker", true), "medium")
	if content != "answer" {
		t.Errorf("content = %q", content)
	}
	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if _, ok := reqs[1]["continue_final_message"]; ok {
		t.Error("a non-Qwen model must not get the continuation")
	}
}

// A model not flagged as reasoning has no budget, even with reasoning on.
func TestStreamAnswer_NoBudgetForUnflaggedModel(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, append(thinkingDeltas(20), map[string]string{"content": "answer"})...)
	}}
	srv := buildChatServer(t, fake.handler)
	reasoning, content := streamAnswerText(t, resolverWithModel(srv.URL, "qwen-unflagged", false), "medium")
	if content != "answer" || strings.Count(reasoning, "t") != 20 {
		t.Errorf("reasoning %q, content %q", reasoning, content)
	}
	if got := len(fake.requests()); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
}

func TestReasoningTokens(t *testing.T) {
	if got := reasoningTokens(10, 8); got != 10 {
		t.Errorf("chunks dominate: %d", got)
	}
	if got := reasoningTokens(2, 400); got != 100 {
		t.Errorf("runes dominate: %d", got)
	}
}

// When the fallback runs on an endpoint that thinks despite the switch, its
// reasoning stays reasoning: only the prefill's output is answer by definition.
func TestStreamAnswer_FallbackReasoningStaysReasoning(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			writeSSE(w, r, thinkingDeltas(500)...)
			return
		}
		writeSSE(w, r, map[string]string{"reasoning_content": "still thinking"}, map[string]string{"content": "answer"})
	}}
	srv := buildChatServer(t, fake.handler)
	reasoning, content := streamAnswerText(t, resolverWithModel(srv.URL, "gemma-fallback-thinks", true), "medium")
	if content != "answer" {
		t.Errorf("content = %q, want only the answer", content)
	}
	if !strings.HasSuffix(reasoning, "still thinking") {
		t.Errorf("reasoning = %q, want the fallback's reasoning kept as reasoning", reasoning)
	}
}

// A consumer that stops reading, has its context cancelled and then drains the
// stream must end on an error, not on a closed channel that looks finished.
func TestStreamAnswer_CancelLeavesTerminalError(t *testing.T) {
	withBudget(t, 100000)
	fake := &answerServer{reply: func(_ int, w http.ResponseWriter, r *http.Request) {
		writeSSE(w, r, thinkingDeltas(500)...)
	}}
	srv := buildChatServer(t, fake.handler)
	resolver := resolverWithModel(srv.URL, "qwen-cancel", true)
	config, err := resolver.Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := StreamAnswer(ctx, config, ChatRequest{Model: "qwen-cancel", ReasoningEffort: "medium",
		Messages: []ChatMessage{{Role: "user", Content: "q"}}})
	if err != nil {
		t.Fatal(err)
	}
	<-ch
	time.Sleep(50 * time.Millisecond) // the stream goroutine blocks on a full channel
	cancel()
	time.Sleep(50 * time.Millisecond)
	var last StreamChunk
	for c := range ch {
		last = c
	}
	if !last.Done || last.Err == nil {
		t.Errorf("last chunk = %+v, want Done with an error", last)
	}
}
