package chat

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// The second-pass verifier of the refine round and the verifier of the legacy
// post-response path log the class of a failure, never the provider's text.
func TestVerifierFailureLogsCarryNoProviderText(t *testing.T) {
	const canary = "CANARY-ECHOED-ANSWER-4711"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 { // the rewrite succeeds, the verifier after it fails
			parityReply(w, "Eine neue Antwort.")
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"cannot process ` + canary + `"}`))
	}))
	defer srv.Close()
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })

	h := &Handler{aiResolver: ai.NewConfigResolver(topicWiringConfig{baseURL: srv.URL})}
	claims := []ai.FlaggedClaim{{ClaimText: "x", Reason: "unsupported"}}
	turn := withPostResponseContext(context.Background(), context.Background()) // no store to persist to
	h.runRefineGate(turn, nil, "Frage", "Antwort", "Kontext", "kb1", "de", "m1", claims, claims, false)
	if !strings.Contains(logs.String(), "second-pass verifier failed") {
		t.Fatalf("no second-pass log: %s", logs.String())
	}

	h.siteConfigReader = &fakeSiteConfigReader{values: map[string]*string{
		"chat_factuality_verifier_enabled": strPtr("true"), "chat_factuality_verifier_always_run": strPtr("true")}}
	h.runPostResponseTasks(turn, "Frage", "Antwort", "Kontext", "kb1", "de", "m2", nil, nil, nil)
	h.siteConfigReader = &fakeSiteConfigReader{values: map[string]*string{"chat_self_rag_enabled": strPtr("true"), "chat_factuality_verifier_always_run": strPtr("true")}}
	h.runPostResponseTasks(turn, "Frage", "Antwort", "Kontext", "kb1", "de", "m3", nil, nil, nil)
	logged := logs.String()
	if !strings.Contains(logged, "factuality verifier failed") || !strings.Contains(logged, "self_rag failed") {
		t.Fatalf("no verifier log: %s", logged)
	}
	if strings.Contains(logged, canary) {
		t.Errorf("the provider text reached the log: %s", logged)
	}
}
