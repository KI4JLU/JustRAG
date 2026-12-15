package ai

import (
	"context"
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
