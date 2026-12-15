package gitrepo

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestStripHTMLComments(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"no comment", "# a\ntext\n", "# a\ntext\n"},
		{"own line dropped", "# a\n<!-- OFFEN: prüfen -->\ntext\n", "# a\ntext\n"},
		{"indented own line dropped", "a\n   <!-- x -->  \nb\n", "a\nb\n"},
		{"inline", "Frist <!-- TODO prüfen: Datum --> ist März.\n", "Frist  ist März.\n"},
		{"trailing", "Text. <!-- QUELLE: x -->\n", "Text.\n"},
		{"multi-line", "a\n<!-- OFFEN:\n- eins\n- zwei\n-->\nb\n", "a\nb\n"},
		{"multi-line with text around", "a <!-- x\ny --> b\n", "a  b\n"},
		{"multi-line inline, crlf kept", "a <!-- note\r\ncontinued --> b\r\nc\r\n", "a  b\r\nc\r\n"},
		{"inline opener closing in a later paragraph is literal", "Delimiter is <!--\n\n## Install\n-->\n", "Delimiter is <!--\n\n## Install\n-->\n"},
		{"inline opener closing later in its paragraph", "a <!-- x\ny -->\n\nb\n", "a\n\nb\n"},
		{"block opener runs across paragraphs", "a\n\n<!-- note\n\nstill note\n-->\nb\n", "a\n\nb\n"},
		{"block opener swallows fences", "<!--\n```\n-->\nb\n", "b\n"},
		{"hard break kept", "a<!-- note -->b  \r\nc\r\n", "ab  \r\nc\r\n"},
		{"front matter value with opener", "---\ntitle: \"Using <!-- in templates\"\n---\nBody\n", "---\ntitle: \"Using <!-- in templates\"\n---\nBody\n"},
		{"front matter paired comment kept", "---\nt: \"<!-- x -->\"\n---\n<!-- y -->\nB\n", "---\nt: \"<!-- x -->\"\n---\nB\n"},
		{"code span across lines", "Use `a <!--\nexample -->` here\n", "Use `a <!--\nexample -->` here\n"},
		{"comment line interrupts a code span's paragraph", "Use `a\n<!-- note -->` here\n", "Use `a\n` here\n"},
		{"escaped backtick", "\\` a <!-- x --> b `\n", "\\` a  b `\n"},
		{"escaped opener", "\\<!-- not a comment -->\n", "\\<!-- not a comment -->\n"},
		{"fence inside block quote", "> ```html\n> <!-- example -->\n> ```\n<!-- gone -->\n", "> ```html\n> <!-- example -->\n> ```\n"},
		{"stray backtick does not reach into a fence", "Press ` key\n```sh\necho `x`\n```\n<!-- gone -->\n", "Press ` key\n```sh\necho `x`\n```\n"},
		{"two on one line", "a<!--1-->b<!--2-->c\n", "abc\n"},
		{"empty comments", "a<!---->b<!-->c<!--->d\n", "abcd\n"},
		{"unclosed runs to end", "a\n<!-- never closed\nb\nc\n", "a\n"},
		{"crlf", "a\r\n<!-- x -->\r\nb <!-- y -->\r\n", "a\r\nb\r\n"},
		{"front matter kept", "---\ntitle: T\nkeywords: [a]\n---\n<!-- x -->\n# T\n", "---\ntitle: T\nkeywords: [a]\n---\n# T\n"},
		{"fenced code kept", "```html\n<!-- shown -->\n```\n<!-- gone -->\n", "```html\n<!-- shown -->\n```\n"},
		{"tilde fence kept", "~~~\n<!-- shown -->\n~~~\n", "~~~\n<!-- shown -->\n~~~\n"},
		{"longer closing fence", "````\n```\n<!-- shown -->\n````\n<!-- gone -->x\n", "````\n```\n<!-- shown -->\n````\nx\n"},
		{"inline code kept", "Use `<!-- x -->` here <!-- y -->\n", "Use `<!-- x -->` here\n"},
		{"double backtick code", "``a ` <!-- x -->`` b\n", "``a ` <!-- x -->`` b\n"},
		{"unmatched backtick", "a ` b <!-- x --> c\n", "a ` b  c\n"},
		{"no trailing newline", "a\n<!-- x -->", "a\n"},
		{"unclosed inline opener at the end of the document", "a <!-- b", "a <!-- b"},
		{"block comment over a blank line, then an inline one", "<!-- first\n\n--> text <!-- second -->\n", " text\n"},
		{"quoted fence line inside a fence is code", "~~~text\n> ~~~\n<!-- example -->\n~~~\n<!-- gone -->\n", "~~~text\n> ~~~\n<!-- example -->\n~~~\n"},
		{"heading ends the paragraph", "Delimiter is <!--\n# Install\nVersion 3 --> ready\n", "Delimiter is <!--\n# Install\nVersion 3 --> ready\n"},
		{"fence opening a list item", "- ```html\n  <!-- example -->\n  ```\n\n<!-- note -->\nB\n", "- ```html\n  <!-- example -->\n  ```\n\nB\n"},
		{"fence in a nested list item closes at its indent", "- a\n  - ```sh\n    <!-- shown -->\n    ```\n\n<!-- gone -->\nB\n", "- a\n  - ```sh\n    <!-- shown -->\n    ```\n\nB\n"},
		{"fence in a two-digit list item closes at its indent", "10. ```sh\n    code\n    ```\n\n<!-- gone -->\nB\n", "10. ```sh\n    code\n    ```\n\nB\n"},
		{"fence in a list item closes at a tab indent", "1.\t```sh\n\tcode\n\t```\n\n<!-- gone -->\nB\n", "1.\t```sh\n\tcode\n\t```\n\nB\n"},
		{"fence in a quoted nested list item closes", "> - a\n>   - ```sh\n>     code\n>     ```\n\n<!-- gone -->\nB\n", "> - a\n>   - ```sh\n>     code\n>     ```\n\nB\n"},
		{"deeper indented fence line in a plain fence is code", "```\n    ```\n<!-- shown -->\n```\n<!-- gone -->\n", "```\n    ```\n<!-- shown -->\n```\n"},
		{"quoted fence ends with the quote", "> ~~~\n> sample\n\n<!-- note -->\nB\n", "> ~~~\n> sample\n\nB\n"},
		{"heading backtick does not pair into the body", "# Press the ` key\nBody <!-- internal --> uses `x`.\n", "# Press the ` key\nBody  uses `x`.\n"},
		{"list item ends the inline lookahead", "A <!-- in prose\n- first\n- end --> after\n", "A <!-- in prose\n- first\n- end --> after\n"},
		{"indent kept when text follows", "- a\n  <!-- note -->- child\n", "- a\n  - child\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(StripHTMLComments([]byte(c.in))); got != c.want {
				t.Fatalf("StripHTMLComments(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

func TestStripHTMLCommentsLeavesNoCommentText(t *testing.T) {
	in := strings.Repeat("Absatz <!-- OFFEN: geheim -->\n<!-- TODO prüfen:\ngeheim\n-->\n", 50)
	got := string(StripHTMLComments([]byte(in)))
	if strings.Contains(got, "geheim") || strings.Contains(got, "<!--") || strings.Contains(got, "-->") {
		t.Fatalf("comment text left: %q", got)
	}
}

// A 1 MiB paragraph of unmatched openers and backticks must stay linear: the
// per-paragraph memo stops each failed search from rescanning the paragraph.
func TestStripHTMLCommentsPathologicalInputIsFast(t *testing.T) {
	in := []byte(strings.Repeat("` <!-- ", GitRepoMaxFileBytes/7))
	start := time.Now()
	out := StripHTMLComments(in)
	if !bytes.Equal(out, in) {
		t.Fatal("unmatched openers and backticks must stay literal")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("took %v", d)
	}
}
