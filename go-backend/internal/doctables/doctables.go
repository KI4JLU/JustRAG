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

// eachCell calls fn with the raw (unescaped, untrimmed-cell) text of every
// cell of a row line until fn returns false. It is the one scanner behind
// splitRow and countCells.
func eachCell(l string, fn func(cell string) bool) {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	if strings.HasSuffix(l, "|") && !strings.HasSuffix(l, `\|`) {
		l = strings.TrimSuffix(l, "|")
	}
	from := 0
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			i++
		case l[i] == '|':
			if !fn(l[from:i]) {
				return
			}
			from = i + 1
		}
	}
	fn(l[from:])
}

// splitRow returns at most limit cells of a row line, so the allocation is
// bounded by limit however long the line is.
func splitRow(l string, limit int) []string {
	var cells []string
	eachCell(l, func(c string) bool {
		cells = append(cells, strings.TrimSpace(strings.ReplaceAll(c, `\|`, "|")))
		return len(cells) < limit
	})
	return cells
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

// Limits that keep a hostile attachment from amplifying memory: a header with
// many columns padded across many rows would allocate width x rows cells.
const (
	MaxColumns = 256
	MaxCells   = 2_000_000 // per Extract call, over all kept tables
)

// countCells is the cell count of a row line, without allocating the cells.
func countCells(l string) int {
	n := 0
	eachCell(l, func(string) bool { n++; return true })
	return n
}

// Extract returns the markdown tables of the text in document order; see
// ExtractWithSkipped.
func Extract(markdown string) []Table {
	t, _ := ExtractWithSkipped(markdown)
	return t
}

// ExtractWithSkipped returns the markdown tables of the text in document
// order and the number of tables left out because they are wider than
// MaxColumns or would push the text past MaxCells. A table whose header
// repeats the previous table's (or that has the same width), with only blank
// lines between, is the continuation of a page-split table and is merged.
func ExtractWithSkipped(markdown string) (tables []Table, skipped int) {
	lines := strings.Split(markdown, "\n")
	var out []Table
	prevEnd := -1 // index after the last line of the previous table
	prevKept := false
	cells := 0
	for i := 0; i < len(lines); {
		if !isTableLine(lines[i]) || i+1 >= len(lines) || !isSeparator(lines[i+1]) {
			i++
			continue
		}
		start := i
		j := i + 2
		for j < len(lines) && isTableLine(lines[j]) {
			j++
		}
		width := countCells(lines[start])
		nrows := j - start - 2
		adjacent := prevEnd >= 0 && prevKept
		for k := prevEnd; adjacent && k < start; k++ {
			adjacent = isGap(lines[k])
		}
		lower := max(prevEnd, 0)
		prevEnd = j
		i = j
		if width > MaxColumns || cells+width*(nrows+1) > MaxCells {
			skipped++
			prevKept = false
			continue
		}
		header := splitRow(lines[start], width)
		rows := make([][]string, 0, nrows)
		for k := start + 2; k < j; k++ {
			rows = append(rows, fitRow(splitRow(lines[k], width), width))
		}
		prevKept = true
		n := len(out)
		switch {
		case n > 0 && adjacent && slices.Equal(out[n-1].Header, header):
			// the header repeats on the next page
			out[n-1].Rows = append(out[n-1].Rows, rows...)
			cells += width * nrows
		case n > 0 && adjacent && len(out[n-1].Header) == width:
			// no repeated header: Docling took the continuation's first data
			// row as its header, so it is data
			out[n-1].Rows = append(out[n-1].Rows, header)
			out[n-1].Rows = append(out[n-1].Rows, rows...)
			cells += width * (nrows + 1)
		default:
			out = append(out, Table{N: n + 1, Header: header, Rows: rows, Caption: caption(lines, lower, start)})
			cells += width * (nrows + 1)
		}
	}
	return out, skipped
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
func Index(name string, tables []Table) []byte { return IndexWithSkipped(name, tables, 0) }

// IndexWithSkipped is Index plus the number of tables left out by the limits;
// the "skipped" key is omitted when it is 0.
func IndexWithSkipped(name string, tables []Table, skipped int) []byte {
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
		File    string  `json:"file"`
		Tables  []entry `json:"tables"`
		Skipped int     `json:"skipped,omitempty"`
	}{name, entries, skipped})
	return b
}
