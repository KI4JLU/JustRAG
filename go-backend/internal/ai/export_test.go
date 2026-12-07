package ai

import (
	"context"
	"time"
)

// WithRetryBaseDelay shortens the retry backoff of calls made with ctx.
func WithRetryBaseDelay(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, retryBaseDelayKey{}, d)
}
