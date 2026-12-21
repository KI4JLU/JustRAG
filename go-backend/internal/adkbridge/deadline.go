package adkbridge

import (
	"context"
	"errors"
	"time"
)

// ErrModelSilent ends a streamed model call that sent nothing for
// ModelSilence.
var ErrModelSilent = errors.New("adkbridge: the model sent nothing for too long")

// ModelSilence is how long a streamed call may send nothing: no text, no
// reasoning and no part of a tool call. It covers the wait for the first
// token, which is long for a busy server or a long prompt, and servers that
// send a tool call's arguments (a whole file) only once they are complete.
const ModelSilence = 5 * time.Minute

// AnswerReserve is the end of a run's time kept for writing the answer.
const AnswerReserve = 3 * time.Minute

// DefaultToolTimeout bounds a tool call whose ToolSpec names no Timeout.
const DefaultToolTimeout = 2 * time.Minute

// WorkTime is how long work started now may take: limit, but never into the
// AnswerReserve of ctx's deadline. Close to the deadline it is at most half a
// minute, so that writing and handing over a file still works.
func WorkTime(ctx context.Context, limit time.Duration) time.Duration {
	end, ok := ctx.Deadline()
	if !ok {
		return limit
	}
	left := time.Until(end)
	return min(limit, max(left-AnswerReserve, min(left/2, 30*time.Second)))
}
