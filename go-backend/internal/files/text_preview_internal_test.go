package files

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Oracle: the response contract — text past textPreviewMaxText is cut on a
// rune boundary and flagged; shorter text passes unchanged.
func TestCapPreviewText(t *testing.T) {
	short := "kurz"
	if got, cut := capPreviewText(short); got != short || cut {
		t.Errorf("short text: got %q, %v", got, cut)
	}
	long := strings.Repeat("a", textPreviewMaxText-1) + "äöü"
	got, cut := capPreviewText(long)
	if !cut {
		t.Fatal("long text not flagged as truncated")
	}
	if len(got) > textPreviewMaxText || !utf8.ValidString(got) {
		t.Errorf("cut text: %d bytes, valid UTF-8 %v", len(got), utf8.ValidString(got))
	}
	// The cut keeps the whole ASCII prefix and drops the multi-byte rune
	// that straddles the limit.
	if want := long[:textPreviewMaxText-1]; got != want {
		t.Errorf("cut text is %d bytes, want the %d-byte prefix", len(got), len(want))
	}
	exact := strings.Repeat("b", textPreviewMaxText)
	if got, cut := capPreviewText(exact); cut || got != exact {
		t.Error("text of exactly the limit must pass unchanged")
	}
}
