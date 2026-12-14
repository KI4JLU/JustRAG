// Package doctables turns the markdown tables of a parsed document into CSV
// files a sandbox can read, so a model computes on the cells instead of
// retyping numbers. Stdlib only.
package doctables

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const maxCaptionRunes = 200

// Table is one markdown table of a document.
type Table struct {
	N       int // 1-based, document order after merging
	Header  []string
	Rows    [][]string
	Caption string // nearest non-empty, non-table line above, trimmed, at most 200 runes
}

var separatorRe = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)

func isTableLine(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), "|") }

func isSeparator(l string) bool {
	l = strings.TrimSpace(l)
	return strings.Contains(l, "|") && separatorRe.MatchString(l)
}

// isGap reports a line that may lie between the two halves of a table split
// by a page break. Docling joins pages with a blank line and carries no page
// marker; \f (pdftotext, pptx) is tolerated as well.
func isGap(l string) bool { return strings.Trim(l, " \t\r\f") == "" }

func splitRow(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	if strings.HasSuffix(l, "|") && !strings.HasSuffix(l, `\|`) {
		l = strings.TrimSuffix(l, "|")
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			cur.WriteByte('|')
			i++
		case l[i] == '|':
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(l[i])
		}
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

// captionLines bounds the backward caption scan.
const captionLines = 5

// caption is the nearest non-blank line directly above start. The scan never
// passes lower (the end of the previous table) and stops at a table line, so
// a table right after another one has no caption and the total work stays
// linear in the text.
func caption(lines []string, lower, start int) string {
	seen := 0
	for i := start - 1; i >= lower && seen < captionLines; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if isTableLine(t) {
			return ""
		}
		seen++
		if r := []rune(t); len(r) > maxCaptionRunes {
			t = string(r[:maxCaptionRunes])
		}
		return t
	}
	return ""
}

func fitRow(r []string, n int) []string {
	if len(r) == n {
		return r
	}
	out := make([]string, n)
	copy(out, r)
	return out
}

// Extract returns the markdown tables of the text in document order. A table
// whose header repeats the previous table's, with only blank lines between,
// is the continuation of a page-split table and is merged into it.
func Extract(markdown string) []Table {
	lines := strings.Split(markdown, "\n")
	var out []Table
	prevEnd := -1 // index after the last line of the previous table
	for i := 0; i < len(lines); {
		if !isTableLine(lines[i]) || i+1 >= len(lines) || !isSeparator(lines[i+1]) {
			i++
			continue
		}
		start := i
		header := splitRow(lines[i])
		j := i + 2
		var rows [][]string
		for ; j < len(lines) && isTableLine(lines[j]); j++ {
			rows = append(rows, splitRow(lines[j]))
		}
		adjacent := prevEnd >= 0
		for k := prevEnd; adjacent && k < start; k++ {
			adjacent = isGap(lines[k])
		}
		n := len(out)
		switch {
		case n > 0 && adjacent && slices.Equal(out[n-1].Header, header):
			// the header repeats on the next page
			out[n-1].Rows = append(out[n-1].Rows, rows...)
		case n > 0 && adjacent && len(out[n-1].Header) == len(header):
			// no repeated header: Docling took the continuation's first data
			// row as its header, so it is data
			out[n-1].Rows = append(out[n-1].Rows, header)
			out[n-1].Rows = append(out[n-1].Rows, rows...)
		default:
			lower := prevEnd
			if lower < 0 {
				lower = 0
			}
			out = append(out, Table{N: n + 1, Header: header, Rows: rows, Caption: caption(lines, lower, start)})
		}
		prevEnd = j
		i = j
	}
	for k := range out {
		w := len(out[k].Header)
		for r := range out[k].Rows {
			out[k].Rows[r] = fitRow(out[k].Rows[r], w)
		}
	}
	return out
}

// CSV renders the table as RFC 4180 CSV, header first.
func (t Table) CSV() []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(t.Header)
	_ = w.WriteAll(t.Rows) // WriteAll flushes; a bytes.Buffer cannot fail
	return buf.Bytes()
}

// FileName is the sandbox file name of table n of doc.
func FileName(doc string, n int) string { return fmt.Sprintf("%s__table_%02d.csv", doc, n) }

// IndexName is the sandbox file name of the table index of doc.
func IndexName(doc string) string { return doc + "__tables.json" }

// Index renders the JSON index that maps tables to their CSV files.
func Index(name string, tables []Table) []byte {
	type entry struct {
		N       int        `json:"n"`
		File    string     `json:"file"`
		Caption string     `json:"caption"`
		Header  []string   `json:"header"`
		Rows    [][]string `json:"rows"`
	}
	entries := make([]entry, 0, len(tables))
	for _, t := range tables {
		rows := t.Rows
		if rows == nil {
			rows = [][]string{}
		}
		entries = append(entries, entry{t.N, FileName(name, t.N), t.Caption, t.Header, rows})
	}
	b, _ := json.Marshal(struct {
		File   string  `json:"file"`
		Tables []entry `json:"tables"`
	}{name, entries})
	return b
}
