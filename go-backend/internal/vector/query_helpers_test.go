package vector

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
)

type oneProvider struct{ url string }

func (p oneProvider) GetActiveAIProvider(context.Context) (*ai.AIProviderInfo, error) {
	return &ai.AIProviderInfo{ID: "p", Name: "Test", APIKey: "k", BaseURL: p.url}, nil
}

func (p oneProvider) GetAIModelsByProvider(context.Context, string) ([]ai.AIModelInfo, error) {
	return []ai.AIModelInfo{{Name: "m", IsReasoning: true}}, nil
}

// A failed helper leaves the search with the question itself, and the log says
// what kind of failure it was but not what the provider answered: that may
// repeat the question.
func TestHypotheticalOrFailureKeepsTheQueryOutOfTheLog(t *testing.T) {
	const query = "CANARY-USER-TEXT-4711"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"cannot parse ` + query + `"}`))
	}))
	t.Cleanup(srv.Close)
	var buf bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	s := &SearchService{aiResolver: ai.NewConfigResolver(oneProvider{srv.URL})}

	if got := s.hypotheticalOr(t.Context(), query, "", "de", SearchOptions{HyDE: true}); got != query {
		t.Errorf("text = %q, want the query", got)
	}
	logged := buf.String()
	if !strings.Contains(logged, "rag.hyde.failed") || !strings.Contains(logged, "upstream_status=400") {
		t.Errorf("want a log line with the upstream status, got: %s", logged)
	}
	if strings.Contains(logged, query) {
		t.Errorf("the provider's body reached the log: %s", logged)
	}
}
