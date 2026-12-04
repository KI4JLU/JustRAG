package files

import (
	"strings"
	"testing"
	"time"
)

// Oracle: the backfill's rule — the start address of a crawl is the scheme,
// host and leading path segments all its pages share; pages on several hosts
// (a web search) have none.
func TestCommonStartURL(t *testing.T) {
	for _, c := range []struct {
		urls []string
		want string
	}{
		{[]string{"https://www.uni-giessen.de/plone/hilfe/a", "https://www.uni-giessen.de/plone/hilfe/b", "https://www.uni-giessen.de/plone/kurse"}, "https://www.uni-giessen.de/plone"},
		{[]string{"https://example.org/docs/page"}, "https://example.org/docs/page"},
		{[]string{"https://Example.org/a/x", "https://example.org/a/y?q=1#f"}, "https://example.org/a"},
		{[]string{"https://example.org/", "https://example.org/a"}, "https://example.org/"},
		{[]string{"https://example.org/a", "https://other.org/a"}, ""},
		{[]string{"not a url", "ftp://example.org/a"}, ""},
		{nil, ""},
		{[]string{"junk", "https://example.org/a/b"}, "https://example.org/a/b"},
	} {
		if got := commonStartURL(c.urls); got != c.want {
			t.Errorf("commonStartURL(%q) = %q, want %q", c.urls, got, c.want)
		}
	}
}

// Oracle: add-sources writes "# title", then "Source: <url>".
func TestSourceLine(t *testing.T) {
	if got := sourceLine(strings.NewReader("# Rechtevergabe\nSource: https://example.org/r\n\nText")); got != "https://example.org/r" {
		t.Fatalf("got %q", got)
	}
	if got := sourceLine(strings.NewReader("# T\n\nno source here\nSource: late\n\n\n\nSource: x")); got != "late" {
		t.Fatalf("got %q, want the first Source line in the head", got)
	}
	if got := sourceLine(strings.NewReader("# T\n\n1\n2\n3\nSource: https://too-late")); got != "" {
		t.Fatalf("got %q, want none past the head", got)
	}
}

// Oracle: one add-sources call inserts its pages within seconds; another topic,
// importer or a gap of minutes starts another call.
func TestGroupLegacyPages(t *testing.T) {
	t0 := time.Date(2026, 9, 28, 13, 1, 42, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	pages := []legacyPage{
		{ID: "1", KBID: "a", UploadedBy: "u", CreatedAt: at(0)},
		{ID: "2", KBID: "a", UploadedBy: "u", CreatedAt: at(time.Second)},
		{ID: "3", KBID: "a", UploadedBy: "u", CreatedAt: at(2 * time.Hour)},
		{ID: "4", KBID: "a", UploadedBy: "v", CreatedAt: at(2*time.Hour + time.Second)},
		{ID: "5", KBID: "b", UploadedBy: "v", CreatedAt: at(2*time.Hour + 2*time.Second)},
	}
	got := groupLegacyPages(pages)
	var sizes []int
	for _, g := range got {
		sizes = append(sizes, len(g))
	}
	if len(got) != 4 || sizes[0] != 2 || sizes[1] != 1 || sizes[2] != 1 || sizes[3] != 1 {
		t.Fatalf("groups %v, want [2 1 1 1]", sizes)
	}
}
