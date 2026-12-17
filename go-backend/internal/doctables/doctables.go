// Package doctables turns the markdown tables of a parsed document into CSV
// files a sandbox can read, so a model computes on the cells instead of
// retyping numbers. Stdlib only.
package doctables

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const maxCaptionRunes = 200

// Table is one table of a document, from markdown or from aligned text lines.
type Table struct {
	N      int // 1-based, document order after merging
	Header []string
	Rows   [][]string
	// HeaderMayBeRow: the header holds a number or a date and is not certainly
	// names of columns (see holdsValue).
	HeaderMayBeRow bool
	File           string // the name its CSV is mounted under; "" = FileName
	Caption        string // nearest non-empty, non-table line above, trimmed, at most 200 runes

	// Only for a table from ExtractTextLines:
	Source    string // SourceTextLines
	LeftOut   int    // lines among the records that are no row
	CheckRows []int  // 1-based rows that may be a total, not a booking
	// Names of the columns that hold nothing but signs ("-", "S", "H"): the
	// amounts next to them are written without theirs.
	SignColumns []string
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

// caption is the nearest non-blank line directly above start. The scan never
// passes lower (the end of the previous table) and stops at a table line, so
// a table right after another one has no caption and the total work stays
// linear in the text.
func caption(lines []string, lower, start int) string {
	for i := start - 1; i >= lower; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if isTableLine(t) {
			return ""
		}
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
// MaxColumns or would push the text past MaxCells. A table with only blank
// lines between it and the previous one is the continuation of a page-split
// table, and merged, if its header repeats the previous table's, or if it has
// the same width and no header of its own (headerIsData, or a blank one).
// Anything else is a table of its own: another header read as a row would mix
// two tables. A header that is certainly a row (isBooking) becomes one, under
// the names column_1, column_2, …; one that may be a row is marked.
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
		case n > 0 && adjacent && len(out[n-1].Header) == width && isBlankRow(header):
			out[n-1].Rows = append(out[n-1].Rows, rows...)
			cells += width * nrows
		case n > 0 && adjacent && len(out[n-1].Header) == width && out[n-1].headerIsData(header):
			// Docling took the continuation's first row as its header
			out[n-1].Rows = append(out[n-1].Rows, header)
			out[n-1].Rows = append(out[n-1].Rows, rows...)
			cells += width * (nrows + 1)
		default:
			t := Table{N: n + 1, Header: header, Rows: rows, Caption: caption(lines, lower, start)}
			if isBooking(header) {
				t.Rows = slices.Insert(rows, 0, header)
				t.Header = make([]string, width)
				for c := range t.Header {
					t.Header[c] = columnName(c)
				}
				cells += width
			} else {
				t.HeaderMayBeRow = slices.ContainsFunc(header, holdsValue)
			}
			out = append(out, t)
			cells += width * (nrows + 1)
		}
	}
	return out, skipped
}

func isBlankRow(cells []string) bool {
	return !slices.ContainsFunc(cells, func(c string) bool { return c != "" })
}

// columnName is the name of column i of a table without a header.
func columnName(i int) string { return fmt.Sprintf("column_%d", i+1) }

// isBooking reports a header that is a row of data: it has a cell with nothing
// but a date and one with nothing but an amount.
func isBooking(header []string) bool {
	date, amount := false, false
	for _, c := range header {
		switch kindOf(c) {
		case kindDate:
			date = true
		case kindNumber:
			amount = amount || len(decimals(c, true)) > 0
		}
	}
	return date && amount
}

// holdsValue reports a cell that is a number or date, or has an amount or a
// full date in its text.
func holdsValue(cell string) bool {
	k := kindOf(cell)
	return k == kindNumber || k == kindDate || len(decimals(cell, true)) > 0 || fullDateRe.MatchString(cell)
}

// cellKind is what a cell holds, as far as it tells a row from a header.
type cellKind int

const (
	kindBlank cellKind = iota
	kindText
	kindNumber
	kindDate
	kindYear // a bare year names a column as often as it is a value
)

var (
	// With an optional mark for debit or credit.
	numberCellRe = regexp.MustCompile(`^[-+−–(]?\s*\d[\d.,'’ ]*[-+−–)]?\s*(?:[SHCD]|[CD]R\.?)?$`)
	fullDateRe   = regexp.MustCompile(`\b(?:\d{1,2}\.\d{1,2}\.\d{4}|\d{4}-\d{2}-\d{2}|\d{1,2}/\d{1,2}/\d{4})\b`)
	yearCellRe   = regexp.MustCompile(`^(?:19|20)\d\d$`)
	unitRe       = regexp.MustCompile(`€|EUR|%|\pZ+$|^\pZ+`)
)

func kindOf(cell string) cellKind {
	c := strings.TrimSpace(unitRe.ReplaceAllString(cell, ""))
	switch {
	case c == "" && strings.TrimSpace(cell) != "": // only a unit: a label
		return kindText
	case strings.Trim(c, "-−–—") == "": // a dash stands for no value
		return kindBlank
	case yearCellRe.MatchString(c):
		return kindYear
	case dayDotRe.MatchString(c), dateRe.MatchString(c):
		return kindDate
	case numberCellRe.MatchString(c):
		return kindNumber
	}
	return kindText
}

// headerIsData reports whether the header of a table of the same width reads
// as a row of t: a number or date where t has such values below a label, and
// nothing that does not fit a column of numbers or dates. A date and a number
// that both fit outweigh a cell that does not ("A1003" among numbers). Without
// rows in t, the labels alone decide.
func (t Table) headerIsData(header []string) bool {
	const sample = 50 // rows; keeps many continuations linear
	rows := t.Rows[:min(len(t.Rows), sample)]
	var fits [kindYear + 1]bool
	misfit := false
	for i, h := range header {
		kind := kindOf(h)
		if kind == kindBlank || kind == kindYear {
			continue
		}
		var has [kindYear + 1]bool
		for _, r := range rows {
			has[kindOf(r[i])] = true
		}
		for _, only := range []cellKind{kindNumber, kindDate} {
			other := kindNumber + kindDate - only
			if has[only] && !has[kindText] && !has[other] && kind != only {
				misfit = true
			}
		}
		if kind != kindText && kindOf(t.Header[i]) != kind && (len(rows) == 0 || has[kind]) {
			fits[kind] = true
		}
	}
	return fits[kindNumber] && fits[kindDate] || !misfit && (fits[kindNumber] || fits[kindDate])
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
	return IndexWithNotes(name, tables, IndexNotes{Skipped: skipped})
}

// IndexNotes is what the index says about the whole document; zero values are
// omitted.
type IndexNotes struct {
	Skipped            int // tables over the limits
	AmountLinesOutside int // see ExtractTextLines
}

// IndexWithNotes is Index with notes. The entry of a table from text lines also
// has "source", "lines_left_out" and "check_rows".
func IndexWithNotes(name string, tables []Table, notes IndexNotes) []byte {
	type entry struct {
		N         int        `json:"n"`
		File      string     `json:"file"`
		Caption   string     `json:"caption"`
		HeaderRow bool       `json:"header_may_be_row,omitempty"`
		Source    string     `json:"source,omitempty"`
		LeftOut   *int       `json:"lines_left_out,omitempty"`
		CheckRows []int      `json:"check_rows,omitempty"`
		Signs     []string   `json:"columns_with_amount_signs,omitempty"`
		Header    []string   `json:"header"`
		Rows      [][]string `json:"rows"`
	}
	entries := make([]entry, 0, len(tables))
	for _, t := range tables {
		rows := t.Rows
		if rows == nil {
			rows = [][]string{}
		}
		e := entry{N: t.N, File: cmp.Or(t.File, FileName(name, t.N)), Caption: t.Caption, HeaderRow: t.HeaderMayBeRow, Header: t.Header, Rows: rows}
		if t.Source != "" {
			e.Source, e.LeftOut, e.CheckRows, e.Signs = t.Source, &t.LeftOut, t.CheckRows, t.SignColumns
		}
		entries = append(entries, e)
	}
	b, _ := json.Marshal(struct {
		File    string  `json:"file"`
		Tables  []entry `json:"tables"`
		Skipped int     `json:"skipped,omitempty"`
		Outside int     `json:"amount_lines_in_no_table,omitempty"`
	}{name, entries, notes.Skipped, notes.AmountLinesOutside})
	return b
}
