package gitrepo

import (
	"bytes"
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
// "Kategorie: … · Stichwörter: …" instead of raw YAML while the words stay in
// the indexed text:
//   - title becomes "# <title>", unless the body opens with a heading of the
//     same text, which makes it redundant;
//   - folder is dropped when it repeats category;
//   - the other fields are joined into one line, lists comma-separated,
//     well-known keys with a German label (frontMatterLabels), layout keys
//     (frontMatterSkip) and nested maps left out.
//
// src is returned unchanged (same slice) unless it starts with a "---" line,
// has a closing "---" or "..." line and the block parses as a YAML map.
func FormatFrontMatter(src []byte) []byte {
	block, body, eol, ok := splitFrontMatter(src)
	if !ok {
		return src
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(block, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return src
	}
	fields := doc.Content[0].Content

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
		parts = append(parts, label+": "+f.value)
	}

	body = trimLeadingBlankLines(body)
	var head []string
	if title != "" && !strings.EqualFold(firstHeadingText(body), title) {
		head = append(head, "# "+title)
	}
	if len(parts) > 0 {
		head = append(head, strings.Join(parts, " · "))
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
	case yaml.AliasNode:
		if n.Alias != nil {
			return yamlValueText(n.Alias)
		}
	}
	return ""
}

// firstHeadingText returns the text of the ATX heading on the first line of
// body, or "".
func firstHeadingText(body []byte) string {
	line, _ := cutLine(body)
	t := strings.TrimSpace(string(line))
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
