package admineval

import (
	"context"
	"testing"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
)

// The other outcomes need Postgres: worker_integration_test.go.
func TestHandleRun_BadPayload(t *testing.T) {
	w := NewWorker(nil, nil, nil)
	if err := w.HandleRun(context.Background(), asynq.NewTask(jobs.TypeEvalRun, []byte("not-json"))); err == nil {
		t.Fatal("expected error for bad payload; got nil")
	}
}
