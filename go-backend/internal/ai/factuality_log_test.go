package ai

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/prompts"
)

// The failure of the factuality helpers is logged by class: a provider's error
// body may echo the answer.
func TestFactualityFailureLogsCarryNoProviderText(t *testing.T) {
	const canary = "CANARY-ECHOED-ANSWER-4711"
	fail := func(context.Context, *ConfigResolver, string, string, string, string) (*CompletionResult, error) {
		return nil, &APIError{StatusCode: 400, Body: `{"error":"cannot process ` + canary + `"}`}
	}
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	r := newTestResolverWithCompletion(t, fail)

	_, _ = RefineFlaggedClaims(context.Background(), r, "q", "a", "src", []FlaggedClaim{{ClaimText: "x", Reason: "unsupported"}}, prompts.RefineModeSurgical, "kb", "de", "")
	_, _ = VerifyFactuality(context.Background(), r, "q", "a", "src", "kb", "de", "")
	_, _ = VerifySelfRAG(context.Background(), r, "q", "a", "src", "kb", "de", "")
	logged := logs.String()
	for _, want := range []string{"factuality_refine: completion failed", "factuality_verifier: completion failed", "self_rag: completion failed", "upstream_status=400"} {
		if !strings.Contains(logged, want) {
			t.Errorf("log lacks %q: %s", want, logged)
		}
	}
	if strings.Contains(logged, canary) {
		t.Errorf("the provider text reached the log: %s", logged)
	}
}

// An empty answer is no transport failure.
func TestFactualityEmptyAnswerIsClassified(t *testing.T) {
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	_, err := RefineFlaggedClaims(context.Background(),
		newTestResolverWithCompletion(t, func(context.Context, *ConfigResolver, string, string, string, string) (*CompletionResult, error) {
			return &CompletionResult{Content: " "}, nil
		}), "q", "a", "src", []FlaggedClaim{{ClaimText: "x", Reason: "unsupported"}}, prompts.RefineModeSurgical, "kb", "de", "")
	if class, _ := FailureClass(err); class != FailureEmpty {
		t.Errorf("class of %v = %q", err, class)
	}
}

// A reply that is no valid JSON quotes the answer: only its length is logged.
func TestFactualityParseFailureLogsNoReplyText(t *testing.T) {
	const canary = "CANARY-QUOTED-CLAIM-4711"
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	r := newTestResolverWithCompletion(t, func(context.Context, *ConfigResolver, string, string, string, string) (*CompletionResult, error) {
		return &CompletionResult{Content: `{"claims": [{"claim": "` + canary}, nil
	})
	_, _ = VerifyFactuality(context.Background(), r, "q", "a", "src", "kb", "de", "")
	_, _ = VerifySelfRAG(context.Background(), r, "q", "a", "src", "kb", "de", "")
	logged := logs.String()
	if !strings.Contains(logged, "factuality_verifier: parse failed") || !strings.Contains(logged, "self_rag: parse failed") {
		t.Fatalf("no parse failure logged: %s", logged)
	}
	if strings.Contains(logged, canary) {
		t.Errorf("the reply reached the log: %s", logged)
	}
}
