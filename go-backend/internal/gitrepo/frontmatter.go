package gitrepo

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// frontMatterLabels are the reader-facing labels of well-known front-matter
// keys. A key not listed here keeps its own name.
var frontMatterLabels = map[string]string{
	"category":     "Kategorie",
	"categories":   "Kategorien",
	"keywords":     "Stichwörter",
	"tags":         "Schlagwörter",
	"description":  "Beschreibung",
	"summary":      "Zusammenfassung",
	"author":       "Autor",
	"authors":      "Autoren",
	"date":         "Datum",
	"lastmod":      "Aktualisiert",
	"updated":      "Aktualisiert",
	"last_updated": "Aktualisiert",
	"audience":     "Zielgruppe",
	"source":       "Quelle",
	"sources":      "Quellen",
	"language":     "Sprache",
	"lang":         "Sprache",
	"folder":       "Ordner",
}

// frontMatterSkip are site-generator keys that steer a page's layout and say
// nothing about its content.
var frontMatterSkip = map[string]bool{
	"layout": true, "permalink": true, "slug": true, "weight": true, "draft": true,
	"aliases": true, "sidebar_position": true, "sidebar_label": true, "nav_order": true,
	"toc": true, "id": true, "template": true, "type": true, "url": true,
}

// FormatFrontMatter rewrites a leading YAML front-matter block of a Markdown
// file as text a reader understands, so citations and previews show
// a short list ("- Kategorie: …", "- Stichwörter: a, b") instead of raw YAML
// while the words stay in the indexed text. The web app recognises that list
// at the start of a passage and shows it as a metadata header with keyword
// chips (web/src/utils/sourceMetadata.ts) — keep both in step:
//   - title becomes "# <title>", unless the body opens with a heading of the
//     same text, which makes it redundant;
//   - folder is dropped when it repeats category;
//   - the other fields become one list item each, lists comma-separated,
//     well-known keys with a German label (frontMatterLabels), layout keys
//     (frontMatterSkip) and nested maps left out.
//
// src is returned unchanged (same slice) unless it starts with a "---" line,
// has a closing "---" or "..." line within maxFrontMatterBytes and the block
// is a single YAML document holding a flat-enough map without duplicate keys
// or aliases (repo content is untrusted: aliases could expand a small file
// into gigabytes).
func FormatFrontMatter(src []byte) []byte {
	block, body, eol, ok := splitFrontMatter(src)
	if !ok || len(block) > maxFrontMatterBytes {
		return src
	}
	fields, ok := parseFrontMatterMap(block)
	if !ok {
		return src
	}

	var title, category string
	type field struct{ key, value string }
	var rest []field
	for i := 0; i+1 < len(fields); i += 2 {
		key := strings.TrimSpace(fields[i].Value)
		value := yamlValueText(fields[i+1])
		lower := strings.ToLower(key)
		switch {
		case value == "" || frontMatterSkip[lower]:
		case lower == "title":
			title = value
		default:
			if lower == "category" {
				category = value
			}
			rest = append(rest, field{key, value})
		}
	}

	var parts []string
	for _, f := range rest {
		lower := strings.ToLower(f.key)
		if lower == "folder" && strings.EqualFold(f.value, category) {
			continue
		}
		label, ok := frontMatterLabels[lower]
		if !ok {
			label = f.key
		}
		parts = append(parts, "- "+label+": "+f.value)
	}

	body = trimLeadingBlankLines(body)
	var head []string
	// The heading check looks past comments, which are stripped later.
	if title != "" && !strings.EqualFold(firstHeadingText(trimLeadingBlankLines(StripHTMLComments(body))), title) {
		head = append(head, "# "+title)
	}
	if len(parts) > 0 {
		head = append(head, strings.Join(parts, eol))
	}
	if len(head) == 0 {
		return body
	}
	out := []byte(strings.Join(head, eol+eol))
	if len(body) > 0 {
		out = append(out, eol+eol...)
		out = append(out, body...)
	} else {
		out = append(out, eol...)
	}
	return out
}

// maxFrontMatterBytes caps the block FormatFrontMatter rewrites; real front
// matter is a few hundred bytes.
const maxFrontMatterBytes = 16 << 10

// parseFrontMatterMap decodes block as exactly one YAML document whose root is
// a map with unique keys and no aliases anywhere, returning its key/value
// nodes.
func parseFrontMatterMap(block []byte) ([]*yaml.Node, bool) {
	dec := yaml.NewDecoder(bytes.NewReader(block))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, false // a second document, or trailing garbage
	}
	if hasAlias(&doc) {
		return nil, false
	}
	fields := doc.Content[0].Content
	seen := map[string]bool{}
	for i := 0; i+1 < len(fields); i += 2 {
		k := fields[i].Value
		if seen[k] {
			return nil, false // a duplicate key is invalid YAML
		}
		seen[k] = true
	}
	return fields, true
}

// hasAlias reports whether n or anything below it is an alias.
func hasAlias(n *yaml.Node) bool {
	if n.Kind == yaml.AliasNode {
		return true
	}
	for _, c := range n.Content {
		if hasAlias(c) {
			return true
		}
	}
	return false
}

// splitFrontMatter cuts a leading "---" … "---"/"..." block off src. block is
// the YAML between the delimiters, body what follows the closing line, eol
// the line ending of the opening line.
func splitFrontMatter(src []byte) (block, body []byte, eol string, ok bool) {
	src = bytes.TrimPrefix(src, []byte("\xEF\xBB\xBF"))
	first, rest := cutLine(src)
	eol = "\n"
	if bytes.HasSuffix(first, []byte("\r\n")) {
		eol = "\r\n"
	}
	if string(bytes.TrimRight(first, "\r\n")) != "---" {
		return nil, nil, "", false
	}
	pos := len(first)
	for len(rest) > 0 {
		line, next := cutLine(rest)
		if t := string(bytes.TrimRight(line, " \t\r\n")); t == "---" || t == "..." {
			return src[len(first):pos], next, eol, true
		}
		pos += len(line)
		rest = next
	}
	return nil, nil, "", false
}

// yamlValueText renders a front-matter value as one line of text: a scalar as
// it is (whitespace collapsed), a list of scalars comma-separated. Nested
// maps and lists of maps give "".
func yamlValueText(n *yaml.Node) string {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return ""
		}
		return strings.Join(strings.Fields(n.Value), " ")
	case yaml.SequenceNode:
		var items []string
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return ""
			}
			if v := strings.Join(strings.Fields(c.Value), " "); v != "" {
				items = append(items, v)
			}
		}
		return strings.Join(items, ", ")
	}
	return ""
}

// firstHeadingText returns the text of the heading body opens with — an ATX
// heading (up to three spaces of indent; four make it code) or a Setext one
// (a line underlined with "=" or "-") — or "".
func firstHeadingText(body []byte) string {
	line, rest := cutLine(body)
	raw := strings.TrimRight(string(line), "\r\n")
	if strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t") {
		return "" // indented code
	}
	if next, _ := cutLine(rest); strings.TrimSpace(raw) != "" {
		u := strings.TrimSpace(string(next))
		if u != "" && (strings.Trim(u, "=") == "" || strings.Trim(u, "-") == "") && !strings.HasPrefix(strings.TrimSpace(raw), "#") {
			return strings.TrimSpace(raw)
		}
	}
	t := strings.TrimSpace(raw)
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || (n < len(t) && t[n] != ' ' && t[n] != '\t') {
		return ""
	}
	text := strings.TrimSpace(t[n:])
	// An optional closing sequence: spaces, then only '#'.
	if i := strings.LastIndexAny(text, " \t"); i >= 0 && strings.Trim(text[i+1:], "#") == "" {
		text = strings.TrimSpace(text[:i])
	} else if strings.Trim(text, "#") == "" {
		text = ""
	}
	return text
}

// trimLeadingBlankLines drops blank lines at the start of b.
func trimLeadingBlankLines(b []byte) []byte {
	for len(b) > 0 {
		line, rest := cutLine(b)
		if len(bytes.TrimSpace(line)) > 0 {
			return b
		}
		b = rest
	}
	return b
}
