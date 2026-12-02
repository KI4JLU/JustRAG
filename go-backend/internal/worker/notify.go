package worker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/logctx"
)

// FileFinishedFunc is told that a file's ingest task ended for good. It
// reads the file's final status itself (completed, partial, error, or still
// pending when nothing happened) and decides what to report.
type FileFinishedFunc func(ctx context.Context, fileID string)

// notifyTimeout bounds the notification work after a task: it runs on a
// context detached from the task's, which may already be cancelled.
const notifyTimeout = 15 * time.Second

// NotifyOnFinish wraps an ingest handler (file, text and URL processing,
// whose payloads all carry "fileId") so finished is called once the task
// ends for good: on success, and on a failure asynq will not retry
// (retries exhausted, or SkipRetry). A failure that will be retried calls
// nothing, so a retry that succeeds reports success only. Wrap it outside
// MarkErrorOnExhaustion, so the error status is written before finished
// reads it. A nil finished returns h unchanged.
func NotifyOnFinish(h asynq.HandlerFunc, finished FileFinishedFunc) asynq.HandlerFunc {
	if finished == nil {
		return h
	}
	return func(ctx context.Context, task *asynq.Task) error {
		err := h(ctx, task)
		if err != nil && !errors.Is(err, asynq.SkipRetry) {
			retried, _ := getRetryCount(ctx)
			maxRetry, _ := getMaxRetry(ctx)
			if retried < maxRetry {
				return err
			}
		}
		var p struct {
			FileID string `json:"fileId"`
		}
		if json.Unmarshal(task.Payload(), &p) != nil || p.FileID == "" {
			return err
		}
		nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
		defer cancel()
		func() {
			// A notification bug must not turn a finished ingest into a
			// failed task.
			defer func() {
				if r := recover(); r != nil {
					logctx.From(nctx).Error("worker: file-finished notification panicked", "fileId", p.FileID, "panic", r)
				}
			}()
			finished(nctx, p.FileID)
		}()
		return err
	}
}

// NotifyOnUserRetry is NotifyOnFinish for the re-embedding task, which both
// the user's retry and bulk re-embeds enqueue: only a payload with
// NotifyUser set (the retry) reports how it ended, so a re-embed of a whole
// KB never floods the uploaders' feeds.
func NotifyOnUserRetry(h asynq.HandlerFunc, finished FileFinishedFunc) asynq.HandlerFunc {
	notifying := NotifyOnFinish(h, finished)
	return func(ctx context.Context, task *asynq.Task) error {
		var p struct {
			NotifyUser bool `json:"notifyUser"`
		}
		if json.Unmarshal(task.Payload(), &p) == nil && p.NotifyUser {
			return notifying(ctx, task)
		}
		return h(ctx, task)
	}
}
