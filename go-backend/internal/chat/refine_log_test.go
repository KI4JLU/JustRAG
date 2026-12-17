package chat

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

// A provider's error body may echo the answer that was sent for correction:
// the failure of the refine round is logged by class, never by text.
func TestRefineFailureLogCarriesNoProviderText(t *testing.T) {
	const canary = "CANARY-ECHOED-ANSWER-4711"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"cannot process ` + canary + `"}`))
	}))
	defer srv.Close()
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })

	h := &Handler{aiResolver: ai.NewConfigResolver(topicWiringConfig{baseURL: srv.URL})}
	claims := []ai.FlaggedClaim{{ClaimText: "x", Reason: "unsupported"}}
	refined, _, _ := h.runRefineGate(context.Background(), nil, "Frage", "Antwort", "Kontext", "kb1", "de", "m1", claims, claims, false)
	logged := logs.String()
	if refined != "" || !strings.Contains(logged, "factuality refine failed") {
		t.Fatalf("refined = %q, log: %s", refined, logged)
	}
	if strings.Contains(logged, canary) || !strings.Contains(logged, "failure=") {
		t.Errorf("the refine failure log: %s", logged)
	}
}
