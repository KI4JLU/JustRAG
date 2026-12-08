package ai

import (
	"context"
	"time"
)

// defaultRetryBaseDelay is the wait before the first retry of a completion or
// embedding call; it doubles with every further attempt.
const defaultRetryBaseDelay = 2 * time.Second

type retryBaseDelayKey struct{}

// retryBaseDelay returns the base delay for calls made with ctx. Only tests
// set another one (WithRetryBaseDelay). It is per call, not
// a package variable, so the tests that assert "no backoff" keep the real
// delay to measure against.
func retryBaseDelay(ctx context.Context) time.Duration {
	if d, ok := ctx.Value(retryBaseDelayKey{}).(time.Duration); ok {
		return d
	}
	return defaultRetryBaseDelay
}

// WithRetryBaseDelay shortens the retry backoff of calls made with ctx. For
// tests, those of other packages included.
func WithRetryBaseDelay(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, retryBaseDelayKey{}, d)
}
