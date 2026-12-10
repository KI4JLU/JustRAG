package ai

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAcquireProviderSlotDisabledIsNoop pins the critical contract: with the
// cap unset (the default — AI_MAX_CONCURRENT_REQUESTS is not set in the test
// env), acquireProviderSlot must never block and must return a callable
// release, so the unary path behaves exactly as it did before the cap existed.
func TestAcquireProviderSlotDisabledIsNoop(t *testing.T) {
	if got := maxConcurrentRequests(); got != 0 {
		t.Skipf("AI_MAX_CONCURRENT_REQUESTS set in env (limit=%d); skipping no-op assertion", got)
	}
	// Far more acquisitions than any real semaphore would allow without a
	// matching release — if the disabled path blocked, this would deadlock.
	for range 1000 {
		release, err := acquireProviderSlot(context.Background(), "http://example/")
		if err != nil {
			t.Fatalf("disabled cap returned error: %v", err)
		}
		if release == nil {
			t.Fatal("disabled cap returned nil release")
		}
		release()
	}
}

// TestAcquireProviderSlotBoundsPerEndpoint: at the limit a further call waits
// until its context ends, another endpoint has its own budget, and a release
// frees the slot.
func TestAcquireProviderSlotBoundsPerEndpoint(t *testing.T) {
	old := maxConcurrentRequests
	maxConcurrentRequests = func() int64 { return 2 }
	t.Cleanup(func() { maxConcurrentRequests = old })

	const full, other = "http://slot-test-full/", "http://slot-test-other/"
	t.Cleanup(func() { providerSems.Delete(full); providerSems.Delete(other) })
	acquire := func(url string) (func(), error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		return acquireProviderSlot(ctx, url)
	}

	release, err := acquire(full)
	if err != nil {
		t.Fatalf("first slot: %v", err)
	}
	if _, err := acquire(full); err != nil {
		t.Fatalf("second slot: %v", err)
	}
	if _, err := acquire(full); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("third slot: err = %v, want deadline exceeded", err)
	}
	if _, err := acquire(other); err != nil {
		t.Fatalf("other endpoint must have its own slots: %v", err)
	}
	release()
	if _, err := acquire(full); err != nil {
		t.Fatalf("slot after release: %v", err)
	}
}
