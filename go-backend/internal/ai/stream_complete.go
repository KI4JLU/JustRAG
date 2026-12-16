package ai

import (
	"context"
	"errors"
)

type completeStreamKey struct{}

// errStreamCutOff ends a stream that closed without a finish reason or [DONE].
var errStreamCutOff = errors.New("ai: stream ended without a finish reason")

// WithCompleteStream makes a stream that closes without a finish reason or
// [DONE] end with an error, for a caller that can repeat the call. Without it
// such a stream counts as complete, as some providers send neither.
func WithCompleteStream(ctx context.Context) context.Context {
	return context.WithValue(ctx, completeStreamKey{}, true)
}

func requiresCompleteStream(ctx context.Context) bool {
	v, _ := ctx.Value(completeStreamKey{}).(bool)
	return v
}
