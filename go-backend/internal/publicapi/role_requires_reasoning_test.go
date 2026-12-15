package publicapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/publicapi"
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

// Oracle: developer ruling 14.12.2026 — a request without reasoning, in a KB
// whose role requires reasoning, streams an answer that asks for "medium";
// in a role that does not, for none. The non-streaming answer collects the
// same stream, so it asks for the same.
func TestSendMessage_RoleRequiresReasoning(t *testing.T) {
	for _, c := range []struct{ required, stream bool }{{true, true}, {false, true}, {true, false}, {false, false}} {
		required := c.required
		chatRow := makeChat("chat-1", "kb-1", "user-1")
		store := &recordingStore{mockStore: mockStore{chatRow: &chatRow, requiresReasoning: required}}
		resolver, efforts := effortRecorder(t)
		h := publicapi.NewHandler(store, resolver, oneChunkSearcher{})
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/kb/kb-1/chat?stream=%t", c.stream), strings.NewReader(`{"message":"Frist?"}`))
		req.SetPathValue("id", "kb-1")
		rr := httptest.NewRecorder()
		h.SendMessage(rr, withAccess(req, kbaccess.RoleView, kbaccess.SourcePermissions{}))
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
