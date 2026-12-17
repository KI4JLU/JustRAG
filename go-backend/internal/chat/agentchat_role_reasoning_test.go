package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"google.golang.org/adk/v2/model"
	"google.golang.org/genai"

	"github.com/justrag/go-backend/internal/ai"
)

// flaggedModelConfig serves one model flagged as reasoning; the ADK bridge
// asks no other for reasoning.
type flaggedModelConfig struct{ baseURL string }

func (c flaggedModelConfig) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p1", Name: "test", APIKey: "k", BaseURL: c.baseURL}, nil
}
func (flaggedModelConfig) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "fake-model", IsReasoning: true, IsDefault: true}}, nil
}

// Oracle: the agent chat answers with the prompt of the KB's active role, so
// a role that requires reasoning has its model think when the turn asked for
// none. A level the turn asked for stays; a failed read changes nothing.
func TestAgentChatModel_RoleRequiresReasoning(t *testing.T) {
	for _, c := range []struct {
		requested string
		required  bool
		err       error
		want      string
	}{
		{"", true, nil, "medium"},
		{"", false, nil, ""},
		{"high", true, nil, "high"},
		{"", true, errors.New("db down"), ""},
	} {
		var (
			mu  sync.Mutex
			got = "no request"
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				ReasoningEffort string `json:"reasoning_effort"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			got = req.ReasoningEffort
			mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
		}))
		h := NewAgentChatHandler(AgentChatDeps{
			AI:                    ai.NewConfigResolver(flaggedModelConfig{baseURL: srv.URL + "/v1/"}),
			roleRequiresReasoning: func(context.Context, string, string) (bool, error) { return c.required, c.err },
		})
		m, err := h.model(context.Background(), "kb1", c.requested)
		if err != nil {
			t.Fatal(err)
		}
		req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("Frage", genai.RoleUser)}}
		for range m.GenerateContent(context.Background(), req, true) { //nolint:revive // drained for its request
		}
		srv.Close()
		mu.Lock()
		if got != c.want {
			t.Errorf("%+v: reasoning_effort = %q, want %q", c, got, c.want)
		}
		mu.Unlock()
	}
}
