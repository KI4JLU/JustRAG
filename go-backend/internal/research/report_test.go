package research

import (
	"strings"
	"testing"
)

func TestCitedSources_DistinctWebPagesInOrder(t *testing.T) {
	findings := []Finding{
		{Sources: []SourceRef{{FileName: "A", URL: "https://a.example/1"}, {FileName: "kb.pdf"}}},
		{Sources: []SourceRef{{URL: "https://b.example/"}, {FileName: "A again", URL: "https://a.example/1"}}},
	}
	got := CitedSources(findings)
	want := []ReportSource{{Title: "A", URL: "https://a.example/1"}, {Title: "https://b.example/", URL: "https://b.example/"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if urls := SourceURLs(got); len(urls) != 2 || urls[1] != "https://b.example/" {
		t.Fatalf("urls = %v", urls)
	}
}

func TestReportMarkdown(t *testing.T) {
	src := []ReportSource{
		{Title: "Seite [1]", URL: "https://x.example/a"},
		{Title: "Wiki", URL: "https://de.wikipedia.org/wiki/Foo_(Bar)"},
	}
	got := string(ReportMarkdown("  Klima\nwandel ", "de", "Der Bericht.", src))
	want := "# Klima wandel\n\nDer Bericht.\n\n## Quellen\n\n" +
		"1. [Seite (1)](https://x.example/a)\n" +
		"2. [Wiki](<https://de.wikipedia.org/wiki/Foo_(Bar)>)\n"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}

	// A report with its own heading gets no second title; English heading;
	// no sources, no list.
	got = string(ReportMarkdown("Goal", "en", "# Own title\n\nText", nil))
	if got != "# Own title\n\nText\n" {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(string(ReportMarkdown("g", "en", "r", src[:1])), "## Sources") == false {
		t.Fatal("English reference heading missing")
	}
}

// Oracle: CommonMark — "\]" is an escaped bracket, so a title ending in a
// backslash would leave the link unclosed; the backslash is escaped.
func TestReportMarkdown_TrailingBackslashKeepsTheLink(t *testing.T) {
	got := string(ReportMarkdown("G", "en", "R", []ReportSource{{Title: `C:\`, URL: "https://x.example/"}}))
	if !strings.Contains(got, "1. [C:\\\\](https://x.example/)\n") {
		t.Fatalf("got %q", got)
	}
}
