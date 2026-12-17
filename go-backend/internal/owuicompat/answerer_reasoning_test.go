package owuicompat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
)

type reasoningPrompts struct{ required bool }

func (reasoningPrompts) GetKBSystemPrompt(context.Context, string) (*string, error) { return nil, nil }
func (p reasoningPrompts) KBRoleRequiresReasoning(context.Context, string) (bool, error) {
	return p.required, nil
}

type reasoningModelConfig struct{ baseURL string }

func (c reasoningModelConfig) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p1", Name: "test", APIKey: "k", BaseURL: c.baseURL}, nil
}

// The model is flagged reasoning, so a call without thinking carries
// chat_template_kwargs.enable_thinking=false.
func (reasoningModelConfig) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "qwen-fake", IsReasoning: true, IsDefault: true}}, nil
}

type modelCall struct {
	stream         bool
	effort         string
	enableThinking *bool
}

func recordingModel(t *testing.T) (*ai.ConfigResolver, func() []modelCall) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []modelCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream             bool   `json:"stream"`
			ReasoningEffort    string `json:"reasoning_effort"`
			ChatTemplateKwargs struct {
				EnableThinking *bool `json:"enable_thinking"`
			} `json:"chat_template_kwargs"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		calls = append(calls, modelCall{req.Stream, req.ReasoningEffort, req.ChatTemplateKwargs.EnableThinking})
		mu.Unlock()
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": "Antwort."}}}})
			_, _ = w.Write([]byte("data: " + string(b) + "\n\ndata: [DONE]\n\n"))
			return
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "Antwort."}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return ai.NewConfigResolver(reasoningModelConfig{baseURL: srv.URL + "/v1/"}), func() []modelCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]modelCall(nil), calls...)
	}
}

// Oracle: developer ruling 14.12.2026 — the plugin asking for no reasoning,
// in a KB whose active role requires it, still gets a thinking answer: the
// streamed and the non-streamed answer ask for "medium" and switch thinking
// on. In a role that does not require it, both run without thinking.
func TestPipelineAnswerer_RoleRequiresReasoning(t *testing.T) {
	ctx := context.Background()
	for _, required := range []bool{true, false} {
		resolver, calls := recordingModel(t)
		a := NewPipelineAnswerer(resolver, nil, reasoningPrompts{required: required}, nil)
		ch, err := a.Stream(ctx, "kb-1", nil, "Frage", "System", "", 0.2)
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		for range ch {
		}
		if _, err := a.Generate(ctx, "kb-1", nil, "Frage", "System", ""); err != nil {
			t.Fatalf("generate: %v", err)
		}
		got := calls()
		if len(got) != 2 {
			t.Fatalf("required=%v: %d model calls, want 2: %+v", required, len(got), got)
		}
		stream, unary := got[0], got[1]
		if required {
			if stream.effort != "medium" || stream.enableThinking == nil || !*stream.enableThinking {
				t.Errorf("stream in a role that requires reasoning = %+v, want effort medium and thinking on", stream)
			}
			if unary.effort != "medium" || unary.enableThinking == nil || !*unary.enableThinking {
				t.Errorf("Generate in a role that requires reasoning = %+v, want effort medium and thinking on", unary)
			}
			continue
		}
		if stream.effort != "" || stream.enableThinking == nil || *stream.enableThinking {
			t.Errorf("stream without reasoning = %+v, want no effort and thinking off", stream)
		}
		if unary.enableThinking == nil || *unary.enableThinking {
			t.Errorf("unary call without reasoning = %+v, want thinking off", unary)
		}
	}
}
