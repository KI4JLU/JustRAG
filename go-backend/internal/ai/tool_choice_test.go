package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// streamForced streams one request that must call a tool and returns the
// content.
func streamForced(t *testing.T, r *ConfigResolver, effort string) string {
	t.Helper()
	cfg, err := r.Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	model := cfg.ReasoningModels[0]
	ch, err := StreamAnswer(context.Background(), cfg, ChatRequest{
		Model: model, Messages: []ChatMessage{{Role: "user", Content: "q"}},
		Tools:              []ChatTool{{Type: "function", Function: ChatToolFunction{Name: "calculator"}}},
		ToolChoice:         "required",
		ReasoningEffort:    effort,
		ChatTemplateKwargs: cfg.AnswerThinkingKwargs(model, effort),
	})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for c := range ch {
		if c.Err != nil {
			t.Fatal(c.Err)
		}
		b.WriteString(c.Content)
	}
	return b.String()
}

// A 400 does not say which field it is about. tool_choice goes first, and the
// thinking switch is remembered as rejected only when the request without
// tool_choice was refused because of it.
func TestStreamAnswer_ToolChoiceRejected(t *testing.T) {
	const tc, kw = "tool_choice", "chat_template_kwargs"
	for _, c := range []struct {
		name    string
		rejects func(has func(string) bool) bool
		want    []string // the two fields of each request
		kwargs  bool     // the next call still sends the thinking switch
	}{
		{"tool choice", func(has func(string) bool) bool { return has(tc) }, []string{tc + kw, kw}, true},
		{"only both together", func(has func(string) bool) bool { return has(tc) && has(kw) }, []string{tc + kw, kw}, true},
		{"thinking switch", func(has func(string) bool) bool { return has(kw) }, []string{tc + kw, kw, ""}, false},
		{"each", func(has func(string) bool) bool { return has(tc) || has(kw) }, []string{tc + kw, kw, ""}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := &answerServer{}
			fake.reply = func(n int, w http.ResponseWriter, r *http.Request) {
				body := fake.requests()[n]
				if c.rejects(func(k string) bool { return body[k] != nil }) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				writeSSE(w, r, map[string]string{"content": "answer"})
			}
			srv := buildChatServer(t, fake.handler)
			resolver := resolverWithModel(srv.URL, "qwen-tools", true)
			if got := streamForced(t, resolver, ""); got != "answer" {
				t.Errorf("content = %q", got)
			}
			var got []string
			for _, b := range fake.requests() {
				s := ""
				for _, k := range []string{tc, kw} {
					if b[k] != nil {
						s += k
					}
				}
				got = append(got, s)
			}
			if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", c.want) {
				t.Errorf("requests = %q, want %q", got, c.want)
			}
			cfg, err := resolver.Resolve(context.Background(), "")
			if err != nil {
				t.Fatal(err)
			}
			if sends := cfg.AnswerThinkingKwargs("qwen-tools", "") != nil; sends != c.kwargs {
				t.Errorf("next call sends the thinking switch = %v, want %v", sends, c.kwargs)
			}
		})
	}
}

// Past the thinking budget a call that must use a tool is asked again with
// thinking off and tool_choice kept, never with a prefilled message.
func TestStreamAnswer_BudgetCutKeepsToolChoice(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		t.Run(fmt.Sprintf("rejected=%v", rejected), func(t *testing.T) {
			withBudget(t, 5)
			fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
				switch {
				case n == 0:
					writeSSE(w, r, thinkingDeltas(500)...)
				case n == 1 && rejected:
					w.WriteHeader(http.StatusBadRequest)
				default:
					writeSSE(w, r, map[string]string{"content": "answer"})
				}
			}}
			srv := buildChatServer(t, fake.handler)
			if got := streamForced(t, resolverWithModel(srv.URL, "Qwen3-forced", true), "medium"); got != "answer" {
				t.Errorf("content = %q", got)
			}
			reqs := fake.requests()
			if want := map[bool]int{false: 2, true: 3}[rejected]; len(reqs) != want {
				t.Fatalf("requests = %d, want %d", len(reqs), want)
			}
			fb := reqs[1]
			if fb["tool_choice"] != "required" || fb["continue_final_message"] != nil || fmt.Sprint(kwargs(fb)) != "map[enable_thinking:false]" {
				t.Errorf("second request = %v", fb)
			}
			if rejected && reqs[2]["tool_choice"] != nil {
				t.Errorf("third request still has tool_choice")
			}
		})
	}
}

// Only a refused request is asked again without tool_choice.
func TestStreamAnswer_OtherErrorsKeepToolChoice(t *testing.T) {
	fake := &answerServer{reply: func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }}
	srv := buildChatServer(t, fake.handler)
	cfg, err := resolverWithModel(srv.URL, "qwen-401", true).Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StreamAnswer(context.Background(), cfg, ChatRequest{Model: "qwen-401", ToolChoice: "required"}); err == nil {
		t.Fatal("no error")
	}
	for i, b := range fake.requests() {
		if b["tool_choice"] != "required" {
			t.Errorf("request %d has no tool_choice", i)
		}
	}
}

// rawDelta is one SSE frame with delta (JSON) and finish ("" = none).
func rawDelta(w http.ResponseWriter, delta, finish string) {
	reason := "null"
	if finish != "" {
		reason = `"` + finish + `"`
	}
	fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, reason)
}

// A stream that thinks and then only calls a tool is complete without any
// text. Like an answer it needs a completion marker. The call ends the
// thinking: neither its arguments nor reasoning after it use up the budget.
func TestStreamAnswer_ToolCallWithoutText(t *testing.T) {
	withBudget(t, 5)
	const open, args = `{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"calculator","arguments":""}}]}`,
		`{"tool_calls":[{"index":0,"function":{"arguments":"1234567890"}}]}`
	for _, c := range []struct {
		name, thought, finish string
		wantErr               error
		after                 int // reasoning deltas between the call's deltas
	}{
		{"reasoning_content", `{"reasoning_content":"t"}`, "tool_calls", nil, 0},
		{"reasoning after the call", `{"reasoning_content":"t"}`, "tool_calls", nil, 20},
		{"inline thinking", `{"content":"<think>t</think>"}`, "tool_calls", nil, 0},
		{"no thinking", `{"content":""}`, "tool_calls", nil, 0},
		{"cut off in the arguments", `{"reasoning_content":"t"}`, "", errStreamIncomplete, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := &answerServer{reply: func(_ int, w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				rawDelta(w, c.thought, "")
				rawDelta(w, open, "")
				for range c.after {
					rawDelta(w, c.thought, "")
				}
				for range 20 {
					rawDelta(w, args, "")
				}
				if c.finish != "" {
					rawDelta(w, `{}`, c.finish) // and no [DONE]
				}
			}}
			srv := buildChatServer(t, fake.handler)
			got, err := forcedCall(t, resolverWithModel(srv.URL, "Qwen3-calls", true))
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("stream error = %v, want %v", err, c.wantErr)
			}
			if want := "calculator:" + strings.Repeat("1234567890", 20); got.call != want {
				t.Errorf("call = %q, want %q", got.call, want)
			}
			if n := len(fake.requests()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
		})
	}
}

// Inline thinking past the budget is closed for the consumer, and the forced
// call is asked again with thinking off, without a prefilled message.
func TestStreamAnswer_InlineBudgetCutKeepsToolChoice(t *testing.T) {
	withBudget(t, 5)
	fake := &answerServer{reply: func(n int, w http.ResponseWriter, r *http.Request) {
		if n == 0 {
			deltas := []map[string]string{{"content": "<think>"}}
			for range 500 {
				deltas = append(deltas, map[string]string{"content": "t "})
			}
			writeSSE(w, r, deltas...)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		rawDelta(w, `{"tool_calls":[{"index":0,"id":"c1","function":{"name":"calculator","arguments":"{}"}}]}`, "tool_calls")
	}}
	srv := buildChatServer(t, fake.handler)
	got, err := forcedCall(t, resolverWithModel(srv.URL, "Qwen3-inline", true))
	if err != nil {
		t.Fatal(err)
	}
	if got.call != "calculator:{}" || got.text != "" || !strings.HasPrefix(got.thought, "t t ") {
		t.Errorf("call %q, text %q, thought %q", got.call, got.text, got.thought)
	}
	reqs := fake.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if fb := reqs[1]; fb["tool_choice"] != "required" || fb["continue_final_message"] != nil || fmt.Sprint(kwargs(fb)) != "map[enable_thinking:false]" {
		t.Errorf("second request = %v", fb)
	}
}

type forcedResult struct{ call, text, thought string }

// forcedCall streams one request with reasoning on that must call a tool and
// reads it as a consumer does.
func forcedCall(t *testing.T, r *ConfigResolver) (forcedResult, error) {
	t.Helper()
	cfg, err := r.Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	model := cfg.ReasoningModels[0]
	ch, err := StreamAnswer(context.Background(), cfg, ChatRequest{
		Model: model, Messages: []ChatMessage{{Role: "user", Content: "q"}},
		Tools:              []ChatTool{{Type: "function", Function: ChatToolFunction{Name: "calculator"}}},
		ToolChoice:         "required",
		ReasoningEffort:    "medium",
		ChatTemplateKwargs: cfg.AnswerThinkingKwargs(model, "medium"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var (
		out    forcedResult
		filter ThinkTagFilter
		last   error
	)
	for c := range ch {
		out.thought += c.ReasoningContent
		for _, seg := range filter.Process(c.Content) {
			out.thought += seg.Reasoning
			out.text += seg.Content
		}
		for _, d := range c.ToolCallDeltas {
			if d.Name != "" {
				out.call += d.Name + ":"
			}
			out.call += d.Arguments
		}
		if c.Err != nil {
			last = c.Err
		}
	}
	return out, last
}
