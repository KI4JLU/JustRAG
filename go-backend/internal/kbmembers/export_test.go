package kbmembers

import "context"

// RunRehomeInline makes the post-transfer snapshot move run before the
// handler returns; the returned func restores the background run.
func RunRehomeInline() func() {
	prev := runRehome
	runRehome = func(_ context.Context, fn func()) { fn() }
	return func() { runRehome = prev }
}
