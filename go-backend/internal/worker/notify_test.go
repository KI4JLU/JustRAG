package worker

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/jobs"
)

// Oracle: asynq's retry contract — a task ends for good on success, on
// SkipRetry, or when the retry count reached the maximum; only then is the
// file reported, exactly once, and the handler's error passes through.
func TestNotifyOnFinish(t *testing.T) {
	origRetryCount, origMaxRetry := getRetryCount, getMaxRetry
	t.Cleanup(func() { getRetryCount, getMaxRetry = origRetryCount, origMaxRetry })

	fail := errors.New("boom")
	cases := []struct {
		name    string
		err     error
		retried int
		want    bool
	}{
		{"success", nil, 0, true},
		{"failure that will be retried", fail, 1, false},
		{"failure on the last attempt", fail, 3, true},
		{"skip retry", fmt.Errorf("bad input: %w", asynq.SkipRetry), 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			getRetryCount = func(context.Context) (int, bool) { return c.retried, true }
			getMaxRetry = func(context.Context) (int, bool) { return 3, true }
			var got []string
			h := NotifyOnFinish(func(context.Context, *asynq.Task) error { return c.err },
				func(_ context.Context, fileID string) { got = append(got, fileID) })
			err := h(context.Background(), asynq.NewTask(jobs.TypeFileProcessing,
				mustMarshalFilePayload(t, jobs.FileProcessingPayload{FileID: "f1"})))
			if !errors.Is(err, c.err) {
				t.Fatalf("error = %v, want %v", err, c.err)
			}
			if (len(got) == 1 && got[0] == "f1") != c.want || len(got) > 1 {
				t.Fatalf("reported %v, want reported=%v", got, c.want)
			}
		})
	}
}

// Oracle: a panicking notifier must not turn a finished ingest into a failed
// task; a payload without a file id reports nothing.
func TestNotifyOnFinishIsolated(t *testing.T) {
	h := NotifyOnFinish(func(context.Context, *asynq.Task) error { return nil },
		func(context.Context, string) { panic("notifier bug") })
	if err := h(context.Background(), asynq.NewTask(jobs.TypeFileProcessing,
		mustMarshalFilePayload(t, jobs.FileProcessingPayload{FileID: "f1"}))); err != nil {
		t.Fatalf("panic leaked into the task result: %v", err)
	}
	called := false
	h = NotifyOnFinish(func(context.Context, *asynq.Task) error { return nil },
		func(context.Context, string) { called = true })
	_ = h(context.Background(), asynq.NewTask(jobs.TypeFileProcessing, []byte(`{}`)))
	if called {
		t.Fatal("reported a task without a file id")
	}
	if NotifyOnFinish(nil, nil) != nil {
		t.Fatal("nil finished must return the handler unchanged")
	}
}

// Oracle: the re-embedding task is enqueued by the user's retry (NotifyUser
// set) and by bulk re-embeds (unset); only the retry reports its file.
func TestNotifyOnUserRetry(t *testing.T) {
	for _, c := range []struct {
		name   string
		notify bool
	}{{"user retry", true}, {"bulk re-embed", false}} {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			h := NotifyOnUserRetry(func(context.Context, *asynq.Task) error { return nil },
				func(_ context.Context, fileID string) { got = append(got, fileID) })
			if err := h(context.Background(), asynq.NewTask(jobs.TypeReEmbedding,
				mustMarshalFilePayload(t, jobs.FileProcessingPayload{FileID: "f1", NotifyUser: c.notify}))); err != nil {
				t.Fatal(err)
			}
			if (len(got) == 1) != c.notify || len(got) > 1 {
				t.Fatalf("reported %v, want reported=%v", got, c.notify)
			}
		})
	}
}
