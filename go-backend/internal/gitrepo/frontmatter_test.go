package gitrepo

import (
	"context"
	"strings"
	"testing"
)

func TestFormatFrontMatter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			"faq article: title repeats the heading, folder repeats the category",
			"---\ntitle: Neues Thema erstellen\ncategory: Einstieg & Knowledge Bases\nfolder: Einstieg & Knowledge Bases\nkeywords: [Thema, erstellen, neu, anlegen, RAG]\n---\n\n## Neues Thema erstellen\n\n1. Klicke …\n",
			"- Kategorie: Einstieg & Knowledge Bases\n- Stichwörter: Thema, erstellen, neu, anlegen, RAG\n\n## Neues Thema erstellen\n\n1. Klicke …\n",
		},
		{
			"title without a matching heading becomes one",
			"---\ntitle: Anmelden\ntags:\n  - login\n  - sso\n---\nText.\n",
			"# Anmelden\n\n- Schlagwörter: login, sso\n\nText.\n",
		},
		{
			"heading match ignores case and a closing sequence",
			"---\ntitle: Über uns\n---\n# über UNS ##\nText\n",
			"# über UNS ##\nText\n",
		},
		{
			"title ending in a hash is not cut",
			"---\ntitle: C#\n---\n## C#\nText\n",
			"## C#\nText\n",
		},
		{
			"folder kept when it differs",
			"---\ncategory: A\nfolder: B\n---\nx\n",
			"- Kategorie: A\n- Ordner: B\n\nx\n",
		},
		{
			"unknown keys keep their name, layout keys and nested maps are left out",
			"---\nlayout: page\npermalink: /x/\nowner: HRZ\nmeta:\n  a: 1\nreviewed: 2026-11-01\n---\nx\n",
			"- owner: HRZ\n- reviewed: 2026-11-01\n\nx\n",
		},
		{
			"block scalar collapsed",
			"---\ndescription: |\n  Erste Zeile\n  zweite Zeile\n---\nx\n",
			"- Beschreibung: Erste Zeile zweite Zeile\n\nx\n",
		},
		{
			"empty and null values dropped",
			"---\ntitle: T\ncategory:\nkeywords: []\n---\n# T\n",
			"# T\n",
		},
		{
			"crlf kept",
			"---\r\ncategory: A\r\n---\r\nx\r\n",
			"- Kategorie: A\r\n\r\nx\r\n",
		},
		{
			"dots close the block",
			"---\ncategory: A\n...\nx\n",
			"- Kategorie: A\n\nx\n",
		},
		{
			"indented code is not a heading",
			"---\ntitle: Setup\n---\n    # Setup\n",
			"# Setup\n\n    # Setup\n",
		},
		{
			"setext heading counts",
			"---\ntitle: Setup\n---\nSetup\n=====\nText\n",
			"Setup\n=====\nText\n",
		},
		{
			"front matter only",
			"---\ncategory: A\n---\n",
			"- Kategorie: A\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(FormatFrontMatter([]byte(c.in))); got != c.want {
				t.Fatalf("FormatFrontMatter(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

// Anything that is not a front-matter block parsing as a YAML map stays
// byte-identical, so other Git sources ingest exactly what they did before.
func TestFormatFrontMatterLeavesOtherFilesAlone(t *testing.T) {
	for _, in := range []string{
		"# Title\n\ntext\n",
		"---\n\nA thematic break, then text and no closing delimiter.\n",
		"---\njust: [unclosed\n---\nbody\n", // invalid YAML
		"---\n- a list\n- not a map\n---\nbody\n",
		"---\nplain scalar\n---\nbody\n",
		"text\n---\ncategory: A\n---\n",                          // not at the top
		"---\ntitle: First\ntitle: Second\n---\nbody\n",          // duplicate key
		"---\ncategory: A\n--- # second\nlayout: x\n...\nbody\n", // a second YAML document
		"---\nbase: &b [a, b]\nkeywords: *b\n---\nbody\n",        // alias
		"---\ncategory: &t Atlas\nkeywords: [*t, search]\n---\nbody\n",
		"---\n" + strings.Repeat("k: v\n", 5000) + "---\nbody\n", // over the size cap
		"",
	} {
		if got := string(FormatFrontMatter([]byte(in))); got != in {
			t.Fatalf("FormatFrontMatter(%q) = %q, want it unchanged", in, got)
		}
	}
}

// The sync stores the readable form, hashed as stored.
func TestCloneAndCollectFormatsFrontMatter(t *testing.T) {
	g := newGitFixture(t)
	g.commit(map[string]string{
		"einstieg/thema.md": "---\ntitle: Thema\ncategory: Einstieg\nkeywords: [a, b]\n---\n<!-- OFFEN: x -->\n## Thema\nText.\n",
		"notes.txt":         "---\ncategory: A\n---\n",
		// A removed comment must not make body text look like front matter.
		"docs/rule.md": "<!-- note -->\n---\nlayout: page\n---\nx\n",
	})
	res, err := CloneAndCollect(context.Background(), CloneOptions{URL: g.url()})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range res.Files {
		got[f.Path] = string(f.Content)
	}
	if want := "- Kategorie: Einstieg\n- Stichwörter: a, b\n\n## Thema\nText.\n"; got["einstieg/thema.md"] != want {
		t.Fatalf("markdown = %q, want %q", got["einstieg/thema.md"], want)
	}
	if want := "---\nlayout: page\n---\nx\n"; got["docs/rule.md"] != want {
		t.Fatalf("comment-led file = %q, want %q", got["docs/rule.md"], want)
	}
	if !strings.HasPrefix(got["notes.txt"], "---\n") {
		t.Fatalf("a non-Markdown file was rewritten: %q", got["notes.txt"])
	}
}
