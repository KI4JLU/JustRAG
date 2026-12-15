package openaicompat_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/openaicompat"
)

// effortRecorder is a fake model that answers every call and records the
// reasoning_effort of each streamed one.
func effortRecorder(t *testing.T) (*ai.ConfigResolver, func() []string) {
	t.Helper()
	var (
		mu      sync.Mutex
		efforts []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream          bool   `json:"stream"`
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Stream {
			mu.Lock()
			efforts = append(efforts, req.ReasoningEffort)
			mu.Unlock()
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
	return ai.NewConfigResolver(fakeAIConfig{baseURL: srv.URL + "/v1/"}), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), efforts...)
	}
}

// Oracle: developer ruling 14.12.2026 — this surface asks for no reasoning,
// except in a KB whose role requires it: then the answer, streamed or
// not, asks for "medium".
func TestChatCompletions_RoleRequiresReasoning(t *testing.T) {
	for _, c := range []struct{ required, stream bool }{{true, true}, {false, true}, {true, false}, {false, false}} {
		required := c.required
		store := &mockStore{kbByID: &kbaccess.KnowledgeBase{ID: testKBID}, kbRole: kbaccess.RoleView, requiresReasoning: required}
		resolver, efforts := effortRecorder(t)
		h := openaicompat.NewHandler(store, resolver, oneChunkSearcher{})
		req := newRequest(http.MethodPost, "/openai/v1/chat/completions", map[string]any{
			"model":    "kb-" + testKBID,
			"stream":   c.stream,
			"messages": []map[string]string{{"role": "user", "content": "Frist?"}},
		})
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: testUserID, Role: "user"}))
		rr := httptest.NewRecorder()
		h.ChatCompletions(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
		}
		want := []string{""}
		switch {
		case required:
			want = []string{"medium"}
		case !c.stream:
			want = nil // the unary request
		}
		if got := efforts(); !slices.Equal(got, want) {
			t.Errorf("%+v: streamed reasoning_effort = %q, want %q", c, got, want)
		}
		if !strings.Contains(rr.Body.String(), "Antwort.") {
			t.Errorf("%+v: no answer in %s", c, rr.Body.String())
		}
	}
}
