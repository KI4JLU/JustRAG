package vector

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/logctx"
)

// A failed query helper is logged by class with its extra fields, never with
// the error text; after a cancel it is not logged at all.
func TestLogHelperFailure(t *testing.T) {
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	err := &ai.APIError{StatusCode: 400, Body: "CANARY-ECHOED-QUESTION-1234"}

	logHelperFailure(context.Background(), "rag.stepback.failed", err, "duration_ms", int64(7))
	got := logs.String()
	if !strings.Contains(got, "rag.stepback.failed") || !strings.Contains(got, "duration_ms=7") || !strings.Contains(got, "upstream_status=400") || strings.Contains(got, "CANARY") {
		t.Errorf("log: %s", got)
	}

	logs.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	logHelperFailure(ctx, "rag.stepback.failed", context.Canceled)
	logHelperFailure(ctx, "rag.multi_query.failed", errors.New("x"))
	if logs.Len() != 0 {
		t.Errorf("a cancelled turn logged: %s", logs.String())
	}
}

// An expired turn deadline is a finding; only a cancel is silent.
func TestLogHelperFailureLogsAnExpiredDeadline(t *testing.T) {
	var logs bytes.Buffer
	logctx.SetBase(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { logctx.SetBase(nil) })
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	logHelperFailure(ctx, "rag.multi_query.failed", context.DeadlineExceeded)
	if !strings.Contains(logs.String(), "rag.multi_query.failed") {
		t.Errorf("nothing logged after a deadline")
	}
}
