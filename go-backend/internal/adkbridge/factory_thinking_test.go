package adkbridge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
)

// thinkingServer records every request body and answers a stream; with
// rejectKwargs it answers 400 to a body that carries chat_template_kwargs.
func thinkingServer(t *testing.T, rejectKwargs bool) (string, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if _, has := body["chat_template_kwargs"]; has && rejectKwargs {
			http.Error(w, `{"error":"unknown field chat_template_kwargs"}`, http.StatusBadRequest)
			return
		}
		if stream, _ := body["stream"].(bool); !stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1/", func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
}

func runFactoryModel(t *testing.T, baseURL, modelName, effort string, reasoning []string) {
	t.Helper()
	runFactoryModelMode(t, baseURL, modelName, effort, reasoning, true)
}

func runFactoryModelMode(t *testing.T, baseURL, modelName, effort string, reasoning []string, stream bool) {
	t.Helper()
	cfg := &ai.ResolvedConfig{BaseURL: baseURL, APIKey: "k", ChatModel: modelName, ChatModels: []string{modelName}, ReasoningModels: reasoning}
	m, err := NewModelFactory(&stubResolver{cfg: cfg}).For(context.Background(), "kb", "", effort)
	if err != nil {
		t.Fatal(err)
	}
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)}}
	for _, err := range m.GenerateContent(context.Background(), req, stream) {
		if err != nil {
			t.Fatalf("GenerateContent: %v", err)
		}
	}
}

// Oracle: the answer-generation thinking contract (CLAUDE.md "Model tier
// resolution") on the agent path: effort off → a reasoning-flagged model
// gets enable_thinking=false; effort on → enable_thinking=true; an
// unflagged model's request carries no kwargs at all.
func TestFactoryModelThinkingFollowsAnswerContract(t *testing.T) {
	cases := []struct {
		name, model, effort string
		reasoning           []string
		want                any // nil = field absent
	}{
		{"flagged, toggle off", "qwen-a", "", []string{"qwen-a"}, map[string]any{"enable_thinking": false}},
		{"flagged, toggle on", "qwen-b", "medium", []string{"qwen-b"}, map[string]any{"enable_thinking": true}},
		{"unflagged, toggle off", "plain-c", "", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url, bodies := thinkingServer(t, false)
			runFactoryModel(t, url, tc.model, tc.effort, tc.reasoning)
			got := bodies()
			if len(got) != 1 {
				t.Fatalf("requests = %d", len(got))
			}
			kw, has := got[0]["chat_template_kwargs"]
			if tc.want == nil {
				if has {
					t.Fatalf("unflagged model got chat_template_kwargs %v", kw)
				}
				return
			}
			raw, _ := json.Marshal(kw)
			want, _ := json.Marshal(tc.want)
			if string(raw) != string(want) {
				t.Fatalf("chat_template_kwargs = %s, want %s", raw, want)
			}
		})
	}
}

// An endpoint that rejects the field is asked again without it (the ai
// package's retry), and the next call skips it.
func TestFactoryModelRetriesWithoutRejectedKwargs(t *testing.T) {
	url, bodies := thinkingServer(t, true)
	runFactoryModel(t, url, "qwen-reject", "", []string{"qwen-reject"})
	runFactoryModel(t, url, "qwen-reject", "", []string{"qwen-reject"})
	got := bodies()
	if len(got) != 3 {
		t.Fatalf("requests = %d, want 3 (rejected, retried, remembered)", len(got))
	}
	for i, has := range []bool{true, false, false} {
		if _, ok := got[i]["chat_template_kwargs"]; ok != has {
			t.Fatalf("request %d carries kwargs = %v, want %v", i, ok, has)
		}
	}
}

// The unary path carries the same kwargs and the same retry.
func TestFactoryModelUnaryRetriesWithoutRejectedKwargs(t *testing.T) {
	url, bodies := thinkingServer(t, true)
	runFactoryModelMode(t, url, "qwen-unary", "", []string{"qwen-unary"}, false)
	got := bodies()
	if len(got) != 2 {
		t.Fatalf("requests = %d, want 2 (rejected, retried)", len(got))
	}
	kw, _ := json.Marshal(got[0]["chat_template_kwargs"])
	if string(kw) != `{"enable_thinking":false}` {
		t.Fatalf("first request kwargs = %s", kw)
	}
	if _, ok := got[1]["chat_template_kwargs"]; ok {
		t.Fatal("retry still carries kwargs")
	}
}

// A request with a thinking budget of 0 switches thinking off for a flagged
// model whatever the turn's toggle says, and adds no field for any other.
func TestZeroThinkingBudget(t *testing.T) {
	for name, c := range map[string]struct {
		reasoning []string
		want      string
	}{
		"flagged":   {[]string{"qwen-z"}, `{"enable_thinking":false}`},
		"unflagged": {nil, "null"},
	} {
		t.Run(name, func(t *testing.T) {
			url, bodies := thinkingServer(t, false)
			cfg := &ai.ResolvedConfig{BaseURL: url, APIKey: "k", ChatModel: "qwen-z", ChatModels: []string{"qwen-z"}, ReasoningModels: c.reasoning}
			m, err := NewModelFactory(&stubResolver{cfg: cfg}).For(context.Background(), "kb", "", "medium")
			if err != nil {
				t.Fatal(err)
			}
			req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("hi", genai.RoleUser)},
				Config: &genai.GenerateContentConfig{ThinkingConfig: &genai.ThinkingConfig{ThinkingBudget: genai.Ptr(int32(0))}}}
			for _, err := range m.GenerateContent(context.Background(), req, true) {
				if err != nil {
					t.Fatal(err)
				}
			}
			body := bodies()[0]
			if kw, _ := json.Marshal(body["chat_template_kwargs"]); string(kw) != c.want {
				t.Errorf("chat_template_kwargs = %s, want %s", kw, c.want)
			}
			if _, has := body["reasoning_effort"]; has || len(bodies()) != 1 {
				t.Errorf("%d requests, body = %v", len(bodies()), body)
			}
		})
	}
}
