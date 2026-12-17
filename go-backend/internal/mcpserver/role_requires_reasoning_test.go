package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
)

type rolePrompts struct {
	required bool
	err      error
}

func (rolePrompts) GetKBSystemPrompt(context.Context, string) (*string, error) { return nil, nil }
func (p rolePrompts) ChatRoleRequiresReasoning(context.Context, string, string) (bool, error) {
	return p.required, p.err
}

type roleModelConfig struct{ baseURL string }

func (c roleModelConfig) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p1", Name: "test", APIKey: "k", BaseURL: c.baseURL}, nil
}
func (roleModelConfig) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model", IsDefault: true}}, nil
}

// Oracle: ask_kb answers in the KB's active role, so a role that requires
// reasoning has its answer think; another role, or a failed read, does not.
func TestAnswer_RoleRequiresReasoning(t *testing.T) {
	for _, c := range []struct {
		prompts rolePrompts
		want    string
	}{
		{rolePrompts{required: true}, "medium"},
		{rolePrompts{}, ""},
		{rolePrompts{required: true, err: errors.New("db down")}, ""},
	} {
		got := "no request"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Stream          bool   `json:"stream"`
				ReasoningEffort string `json:"reasoning_effort"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			got = req.ReasoningEffort
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Antwort.\"}}]}\n\ndata: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Antwort."}}]}`)
		}))
		p := &pipelineAnswerer{aiResolver: ai.NewConfigResolver(roleModelConfig{baseURL: srv.URL + "/v1/"}), promptStore: c.prompts}
		res, err := p.generate(context.Background(), "kb-1", "Frage", "System")
		srv.Close()
		if err != nil || res.Content != "Antwort." {
			t.Fatalf("%+v: %+v, %v", c.prompts, res, err)
		}
		if got != c.want {
			t.Errorf("%+v: reasoning_effort = %q, want %q", c.prompts, got, c.want)
		}
	}
}
