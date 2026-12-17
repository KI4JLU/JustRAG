package research

import (
	"fmt"
	"strings"
)

// ReportSource is one web page a report's findings cite.
type ReportSource struct {
	Title string
	URL   string
}

// CitedSources returns the distinct web pages the findings cite, in the
// order they first appear. KB documents (no URL) are left out: they are
// sources of the topic already.
func CitedSources(findings []Finding) []ReportSource {
	seen := map[string]bool{}
	var out []ReportSource
	for _, f := range findings {
		for _, s := range f.Sources {
			u := strings.TrimSpace(s.URL)
			if u == "" || seen[u] {
				continue
			}
			seen[u] = true
			title := strings.TrimSpace(s.FileName)
			if title == "" {
				title = u
			}
			out = append(out, ReportSource{Title: title, URL: u})
		}
	}
	return out
}

// SourceURLs returns the addresses of sources.
func SourceURLs(sources []ReportSource) []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		out = append(out, s.URL)
	}
	return out
}

// ReportMarkdown is the library file of a finished run: the goal as its
// title, the report, then the cited pages as a numbered reference list (in
// the run's language), so the ingest indexes them and a chat can cite them.
func ReportMarkdown(goal, language, report string, sources []ReportSource) []byte {
	var sb strings.Builder
	title := strings.Join(strings.Fields(goal), " ")
	report = strings.TrimSpace(report)
	// The report usually opens with its own heading; a second title on top
	// would repeat the goal.
	if !strings.HasPrefix(report, "# ") {
		fmt.Fprintf(&sb, "# %s\n\n", title)
	}
	sb.WriteString(report)
	sb.WriteString("\n")
	if len(sources) > 0 {
		heading := "Sources"
		if strings.HasPrefix(strings.ToLower(language), "de") {
			heading = "Quellen"
		}
		fmt.Fprintf(&sb, "\n## %s\n\n", heading)
		for i, s := range sources {
			fmt.Fprintf(&sb, "%d. [%s](%s)\n", i+1, markdownLinkText(s.Title), markdownLinkTarget(s.URL))
		}
	}
	return []byte(sb.String())
}

// markdownLinkText keeps a page title from breaking the link syntax: no
// brackets, and a backslash escaped (a trailing one would escape the "]").
func markdownLinkText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("[", "(", "]", ")", `\`, `\\`).Replace(s)
}

// markdownLinkTarget wraps an address with spaces or parentheses in angle
// brackets (CommonMark), so it stays one link.
func markdownLinkTarget(u string) string {
	if strings.ContainsAny(u, " ()<>") {
		return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(u) + ">"
	}
	return u
}
