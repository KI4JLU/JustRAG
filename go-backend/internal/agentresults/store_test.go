package agentresults

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Oracle: the saved text has the same words, no line the file tools would cut,
// never more than limit bytes, and says so when something is missing.
func TestFitKeepsTextReadable(t *testing.T) {
	long := strings.Repeat("wörd ", 2000)
	got := fit(long+"\nend", MaxResult)
	if strings.ReplaceAll(got, "\n", "") != long+"end" {
		t.Fatal("the text changed")
	}
	for line := range strings.Lines(got) {
		if len(line) > maxLineBytes+1 {
			t.Fatalf("line of %d bytes", len(line))
		}
	}
	if got := fit(strings.Repeat("ü", maxLineBytes*2), MaxResult); !utf8.ValidString(got) {
		t.Fatal("a character was split")
	}
	if got := fit("short\n\nlines", MaxResult); got != "short\n\nlines" {
		t.Fatalf("%q", got)
	}
	cut := fit(strings.Repeat("ü", 5000), 4000)
	if len(cut) > 4000 || !utf8.ValidString(cut) || !strings.HasSuffix(cut, "The complete result had 10000 bytes.]") {
		t.Fatalf("%d bytes, ends %q", len(cut), cut[len(cut)-60:])
	}
	// The line breaks do not push out the end of a text that fits.
	whole := strings.Repeat("x", 4*maxLineBytes-3) + "end"
	if got := fit(whole, len(whole)); strings.ReplaceAll(got, "\n", "") != whole {
		t.Fatalf("lost text, ends %q", got[len(got)-60:])
	}
	for _, limit := range []int{0, 1, 10} {
		if got := fit("üüüüüüüüüüüü", limit); len(got) > limit || !utf8.ValidString(got) {
			t.Fatalf("limit %d: %q", limit, got)
		}
	}
}

func TestFileName(t *testing.T) {
	const id = "0123abcd-4567-89ab-cdef-0123456789ab"
	for label, want := range map[string]string{
		"de.Wikipedia.org": "0123abcd4567-de.wikipedia.org.txt",
		"../../etc/x y":    "0123abcd4567-etc-x-y.txt",
		"":                 "0123abcd4567.txt",
		"///":              "0123abcd4567.txt",
	} {
		if got := fileName(id, label); got != want {
			t.Errorf("%q: %q, want %q", label, got, want)
		}
	}
}
