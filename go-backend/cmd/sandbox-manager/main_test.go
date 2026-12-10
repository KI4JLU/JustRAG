package main

import (
	"strings"
	"testing"
)

// Whitespace around the token does not count: the app sends it trimmed.
func TestTokenIsTrimmed(t *testing.T) {
	t.Setenv("SANDBOX_RUNNER_IMAGE", "")
	for token, want := range map[string]string{
		strings.Repeat("x", 31) + "\n":       "SANDBOX_TOKEN",
		" " + strings.Repeat("x", 32) + "\n": "SANDBOX_RUNNER_IMAGE", // the next check
	} {
		t.Setenv("SANDBOX_TOKEN", token)
		if err := run(); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("token %q: err = %v, want %s", token, err, want)
		}
	}
}
