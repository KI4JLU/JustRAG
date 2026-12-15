package doctables

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// SourceTextLines is the Source of a table read from aligned text lines.
const SourceTextLines = "text lines"

const (
	// minTextRows is the fewest rows that make aligned lines a table.
	minTextRows = 3
	// maxLineRunes: a longer line is no line of a printed ledger.
	maxLineRunes = 1000
	// maxHeaderGap is how many blank lines may separate a header from its
	// first record.
	maxHeaderGap = 3
	// edgeTolerance is how far the edges of one column's amounts may differ,
	// in characters: pdftotext rounds positions to its character grid.
	edgeTolerance = 2
)

// ExtractTextLines finds runs of record lines in layout-preserving text (a
// ledger printed without a grid: pdftotext -layout) and returns them as
// tables, numbered after known. known are the document's markdown tables; a
// run with a row of theirs is left out, so no row is in two CSVs. outside is
// the number of lines with an amount, or of a booking whose amount cannot be
// read, that are in no table of either kind.
//
// A run is returned only when its columns are certain; wrong rows are worse
// than no rows. The amounts are found first and have to line up. The text
// between them is split where every row is blank for two or more characters,
// and at a gap of one character only if the header names as many columns. Every
// row must hold each character of its line, each amount as a cell of its own
// (rowComplete); one line that does not fit refuses the whole run, and so does
// a line next to the run that looks like a record without an amount that can be
// read (refuseBroken). Lines that are no booking (wrapped text, page titles,
// totals without a date) are counted in LeftOut, rows that may be totals are
// listed in CheckRows.
func ExtractTextLines(text string, known []Table) (tables []Table, outside int) {
	s := scanner{lines: strings.Split(text, "\n")}
	s.lex()
	s.scan()
	s.refuseBroken()

	inKnown := numberWords(known)
	cells := 0
	for _, r := range s.runs {
		if r.refused {
			continue
		}
		t, ok := r.table(&cells)
		if !ok {
			continue
		}
		if overlaps(t, inKnown) {
			for _, i := range r.rowLines {
				s.info[i].inTable = allIn(digitWords(s.lines[i]), inKnown)
			}
			continue
		}
		t.N = len(known) + len(tables) + 1
		tables = append(tables, t)
		for _, i := range r.rowLines {
			s.info[i].inTable = true
		}
	}
	for i := range s.info {
		l := &s.info[i]
		if !l.hasAmount() && !l.broken || l.inTable {
			continue
		}
		// As in overlaps: a single number in known may be a coincidence.
		if words := digitWords(s.lines[i]); len(words) > 1 && allIn(words, inKnown) {
			continue
		}
		outside++
	}
	return tables, outside
}

// span is a range of characters of a line.
type span struct{ start, end int }

func (a span) overlap(b span) int { return min(a.end, b.end) - max(a.start, b.start) }

// amountSpan is an amount with its sign and currency; digits is the number
// alone.
type amountSpan struct {
	span
	digits span
}

// textLine is what the scan needs to know about one line.
type textLine struct {
	runes   []rune
	words   []span // blank-separated, all of them
	amounts []amountSpan
	// unclear: the line holds an amount whose extent is not certain (glued
	// to other text, a sign or a digit group set apart).
	unclear bool
	// tooLong: the line is not looked at; amount says whether it has one.
	tooLong, amount bool
	inTable         bool
	wrap            bool // counted as wrapped text of the record above
	broken          bool // see refuseBroken
}

func (l *textLine) hasAmount() bool   { return len(l.amounts) > 0 || l.unclear || l.amount }
func (l *textLine) blank() bool       { return len(l.words) == 0 && !l.tooLong }
func (l *textLine) cut(s span) string { return string(l.runes[s.start:s.end]) }

// segments joins words that only one blank separates.
func (l *textLine) segments() []span {
	var out []span
	for _, w := range l.words {
		if n := len(out); n > 0 && w.start-out[n-1].end == 1 {
			out[n-1].end = w.end
			continue
		}
		out = append(out, w)
	}
	return out
}

var (
	numberRe  = regexp.MustCompile(`\d[\d.,'’]*`)
	decimalRe = regexp.MustCompile(`[.,]\d{2}$`)
	germanRe  = regexp.MustCompile(`^(?:\d{1,3}(?:\.\d{3})+|\d+),\d{2}$`)
	englishRe = regexp.MustCompile(`^(?:\d{1,3}(?:,\d{3})+|\d+)\.\d{2}$`)
	dateRe    = regexp.MustCompile(`^(?:\d{1,2}\.\d{1,2}\.(?:\d{4}|\d{2})?|\d{4}-\d{2}-\d{2}|\d{1,2}/\d{1,2}/(?:\d{4}|\d{2}))(?:\D|$)`)
	dayDotRe  = regexp.MustCompile(`^\d{1,2}\.\d{1,2}\.\d{2,4}$`)
	dayMonRe  = regexp.MustCompile(`^(?:0?[1-9]|[12]\d|3[01])\.(?:0[1-9]|1[0-2])$`)
	totalRe   = regexp.MustCompile(`(?i)bertrag|vortrag|saldo|salden|summe|gesamt|kontostand|endbetrag|total|balance|carried|brought|opening|closing|bestand\b|ergebnis\b|(?:\b|end|anfangs|zwischen|kassen|tages|alt|neu)stand\b`)
	pageRe    = regexp.MustCompile(`(?i)\b(?:seite|page|blatt)\s*:?\s*\d+(?:\s*(?:von|of|/)\s*\d+)?`)
)

// decimals returns the numbers with two decimals in s, as byte ranges. Dates
// are none; "15.02" is one only when the text does not write decimals with a
// comma.
func decimals(s string, comma bool) [][]int {
	var out [][]int
	for _, m := range numberRe.FindAllStringIndex(s, -1) {
		n := strings.TrimRight(s[m[0]:m[1]], ".,'’")
		m[1] = m[0] + len(n)
		if !decimalRe.MatchString(n) || dayDotRe.MatchString(n) ||
			dayMonRe.MatchString(n) && (comma || strings.HasPrefix(s[m[1]:], ".")) {
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(s[m[1]:], " "), "%") {
			continue // a rate
		}
		out = append(out, m)
	}
	return out
}

type scanner struct {
	lines []string
	info  []textLine
	comma bool // the text writes decimals with a comma
	runs  []*textRun
}

func (s *scanner) lex() {
	for _, l := range s.lines {
		for _, m := range decimals(l, false) {
			if germanRe.MatchString(l[m[0]:m[1]]) {
				s.comma = true
			}
		}
		if s.comma {
			break
		}
	}
	s.info = make([]textLine, len(s.lines))
	for i, l := range s.lines {
		s.info[i] = lexLine(l, s.comma)
	}
}

func isDash(s string) bool { return s == "-" || s == "−" || s == "–" || s == "+" }

func signRune(r rune) bool { return isDash(string(r)) }

// signWord reports a word of signs or dashes alone, or with a currency or
// parentheses. It may be the sign of an amount, or stand for a missing one.
func signWord(s string) bool {
	sign := false
	for _, r := range strings.ReplaceAll(s, "EUR", "€") {
		switch {
		case unicode.Is(unicode.Pd, r), strings.ContainsRune("+±−⁺⁻₊₋﹢＋\u00ad", r):
			sign = true
		case !strings.ContainsRune("€()", r):
			return false
		}
	}
	return sign
}

func lexLine(line string, comma bool) textLine {
	found := decimals(line, comma)
	if len(line) > maxLineRunes*4 {
		return textLine{tooLong: true, amount: len(found) > 0}
	}
	l := textLine{runes: []rune(line)}
	if len(l.runes) > maxLineRunes {
		return textLine{tooLong: true, amount: len(found) > 0}
	}
	start := -1
	for i, r := range l.runes {
		switch blank := unicode.IsSpace(r); {
		case blank && start >= 0:
			l.words = append(l.words, span{start, i})
			start = -1
		case !blank && start < 0:
			start = i
		}
	}
	if start >= 0 {
		l.words = append(l.words, span{start, len(l.runes)})
	}
	at, pos := 0, 0 // pos is the character of byte at
	char := func(b int) int {
		pos += len([]rune(line[at:b]))
		at = b
		return pos
	}
	for _, m := range found {
		d := span{char(m[0]), 0}
		d.end = char(m[1])
		num := line[m[0]:m[1]]
		a, ok := l.amountAt(d)
		if !ok || !germanRe.MatchString(num) && !englishRe.MatchString(num) ||
			len(l.amounts) > 0 && l.amounts[len(l.amounts)-1].end >= a.start {
			l.unclear = true
			continue
		}
		l.amounts = append(l.amounts, a)
	}
	return l
}

// amountAt widens the number at d by its sign and currency. It reports false
// when text is glued to it or a neighbour may belong to it: a sign at any
// distance, or a group of digits ("19 777,97") one blank away.
func (l *textLine) amountAt(d span) (amountSpan, bool) {
	a := amountSpan{span: d, digits: d}
	r := l.runes
	if a.start > 0 && signRune(r[a.start-1]) {
		a.start--
	}
	if a.end < len(r) && signRune(r[a.end]) {
		a.end++
	}
	a.start, a.end = l.withCurrency(a.span)
	if a.start > 0 && !unicode.IsSpace(r[a.start-1]) || a.end < len(r) && !unicode.IsSpace(r[a.end]) {
		return a, false
	}
	// The nearest words, whatever the distance; a currency is none.
	before, after := -1, -1
	for i, w := range l.words {
		if word := l.cut(w); word == "€" || word == "EUR" {
			continue
		}
		if w.end <= a.start {
			before = i
		}
		if w.start >= a.end && after < 0 {
			after = i
		}
	}
	if after >= 0 && signWord(l.cut(l.words[after])) {
		return a, false
	}
	if before < 0 {
		return a, true
	}
	w := l.words[before]
	if signWord(l.cut(w)) {
		return a, false
	}
	if w.end == a.start-1 {
		group := strings.TrimLeft(l.cut(w), "+-−–")
		// The number starts with a full group of three digits.
		lead := strings.IndexAny(string(r[d.start:d.end]), ".,")
		if n, err := strconv.Atoi(group); err == nil && n < 1000 && len(group) <= 3 && lead == 3 {
			return a, false
		}
	}
	return a, true
}

var (
	currencyAfterRe  = regexp.MustCompile(`^\s?(?:€|EUR)(?:\s|$)`)
	currencyBeforeRe = regexp.MustCompile(`(?:^|\s)(?:€|EUR)\s?$`)
)

func (l *textLine) withCurrency(a span) (start, end int) {
	const reach = 5 // a blank, "EUR" and the blank around it
	start, end = a.start, a.end
	after := string(l.runes[end:min(len(l.runes), end+reach)])
	if m := currencyAfterRe.FindString(after); m != "" {
		end += len([]rune(strings.TrimRightFunc(m, unicode.IsSpace)))
	}
	before := string(l.runes[max(0, start-reach):start])
	if m := currencyBeforeRe.FindString(before); m != "" {
		start -= len([]rune(strings.TrimLeftFunc(m, unicode.IsSpace)))
	}
	return start, end
}

// prose reports a line with an amount that is a sentence, not a record: no
// gap wider than one blank, and text right after the amount.
func (l *textLine) prose() bool {
	if l.tooLong {
		return true
	}
	if len(l.segments()) != 1 {
		return false
	}
	return l.unclear || l.amounts[len(l.amounts)-1].end < l.words[len(l.words)-1].end
}

// block is the part of a run under one header line: one page, normally. Its
// lines share their columns.
type block struct {
	header  *textLine
	records []*textLine
	index   []int // line numbers of records
	wraps   []*textLine
}

type textRun struct {
	caption  string
	blocks   []*block
	leftOut  int
	above    []string // furnitureKey of the text lines between the run before and this one
	rowLines []int    // set by table

	first, last int  // line numbers of its first and last record
	refused     bool // see refuseBroken

	// What its records look like, totals aside: some start with a date, with a
	// digit; areas are the places of all its amounts, left to right.
	dates, digits bool
	areas         []span
}

// add appends a record to the run's last block.
func (r *textRun) add(i int, l *textLine) {
	b := r.blocks[len(r.blocks)-1]
	b.records, b.index = append(b.records, l), append(b.index, i)
	r.last = i
	if !l.total() {
		r.dates = r.dates || l.startsWithDate()
		r.digits = r.digits || l.startsWithDigit()
	}
	for _, a := range l.amounts {
		k, _ := slices.BinarySearchFunc(r.areas, a.start, func(s span, start int) int {
			if s.end <= start {
				return -1
			}
			return 1
		})
		to := a.span
		n := k
		for n < len(r.areas) && r.areas[n].start < to.end {
			to.start, to.end = min(to.start, r.areas[n].start), max(to.end, r.areas[n].end)
			n++
		}
		r.areas = slices.Replace(r.areas, k, n, to)
	}
}

func (s *scanner) scan() {
	var (
		run   *textRun
		above []string
		// header and caption for the next run
		header  *textLine
		caption string
		blanks  int // blank lines since the last other line
		// text lines since the run's last record, not yet known to be page
		// titles or the end of the run
		pending []int
		page    bool // a page number since the run's last record
	)
	note := func(i int) {
		header, caption = nil, ""
		if s.info[i].tooLong {
			return
		}
		caption = strings.TrimSpace(s.lines[i])
		if r := []rune(caption); len(r) > maxCaptionRunes {
			caption = string(r[:maxCaptionRunes])
		}
		above = append(above, furnitureKey(s.lines[i]))
	}
	closeRun := func() {
		if run != nil {
			s.runs = append(s.runs, run)
			run, above = nil, nil
		}
		for _, i := range pending {
			note(i)
		}
		pending, page = nil, false
	}
	// goOn decides at a record or a repeated header whether the run continues:
	// only if nothing but page titles came in between, which are the very
	// lines that stand directly above the run's first record. A heading that
	// merely occurs elsewhere ends the run.
	goOn := func(newPage bool) {
		if run == nil {
			return
		}
		n := len(pending)
		same := n == 0 || newPage && n <= len(run.above)
		for k := 0; same && k < n; k++ {
			same = furnitureKey(s.lines[pending[k]]) == run.above[len(run.above)-n+k]
		}
		if !same {
			closeRun()
			return
		}
		run.leftOut += n
		pending, page = nil, false
	}
	for i := range s.info {
		l := &s.info[i]
		if l.blank() {
			blanks++
			continue
		}
		gap := blanks
		blanks = 0
		switch {
		case l.hasAmount() && l.prose():
			closeRun()
			note(i)
		case l.hasAmount():
			goOn(page)
			if run == nil {
				run = &textRun{caption: caption, above: above, blocks: []*block{{}}, first: i}
				if gap <= maxHeaderGap {
					run.blocks[0].header = header
				}
				header, caption = nil, ""
			}
			run.add(i, l)
		case s.isHeader(i):
			if run != nil && run.blocks[0].header != nil && sameWords(run.blocks[0].header, l) {
				goOn(true)
			} else {
				closeRun()
			}
			if run != nil {
				run.blocks = append(run.blocks, &block{header: l})
				continue
			}
			header = l // keeps the caption above it
		case furnitureKey(s.lines[i]) == "":
			if run != nil {
				run.leftOut++
				page = true
			}
		case run != nil && gap == 0 && len(pending) == 0 && !page && l.indentedUnder(run) && !run.numberInAmounts(l):
			b := run.blocks[len(run.blocks)-1]
			b.wraps = append(b.wraps, l)
			l.wrap = true
			run.leftOut++
		case run != nil:
			pending = append(pending, i)
		default:
			note(i)
		}
	}
	closeRun()
}

// refuseBroken refuses the runs next to a line that looks like one of their
// records but has no amount that can be read ("20.000", "offen"): the booking
// would be missing from the table. The line at which a run ends, and the one
// right above its first record, is taken for a record if it starts like one
// or has a number under the amounts; any other line near it if it does both.
// The run after such a line is refused, too, unless a heading starts it.
func (s *scanner) refuseBroken() {
	var before *textRun // the run above, if a broken line ended it
	from := 0
	for k, run := range s.runs {
		to := len(s.info)
		if k+1 < len(s.runs) {
			to = s.runs[k+1].first
		}
		header := run.blocks[0].header

		for i, near := run.first-1, true; i >= from; i-- {
			l := &s.info[i]
			if l.blank() {
				near = false
				continue
			}
			if l == header || furnitureKey(s.lines[i]) == "" {
				continue
			}
			if s.recordLike(run, i, near && header == nil) {
				l.broken, run.refused = true, true
			}
			near = false
		}
		if before != nil && (header == nil ||
			before.blocks[0].header != nil && sameWords(before.blocks[0].header, header) && !s.headingBetween(before, run)) {
			run.refused = true
		}

		ended, broken := false, false
		for i := run.last + 1; i < to; i++ {
			l := &s.info[i]
			if l.blank() || l.wrap || furnitureKey(s.lines[i]) == "" {
				continue
			}
			if s.recordLike(run, i, !ended) {
				l.broken, run.refused, broken = true, true, true
			}
			ended = true
		}
		before = nil
		if broken {
			before = run
		}
		from = run.last + 1
	}
}

// recordLike reports whether line i starts like the run's records (a date or a
// digit) or has a number under their amounts; unless either is set, both.
func (s *scanner) recordLike(run *textRun, i int, either bool) bool {
	l := &s.info[i]
	if l.tooLong {
		return either
	}
	starts := run.dates && l.startsWithDate() || run.digits && !run.dates && l.startsWithDigit()
	if either {
		return starts || run.numberInAmounts(l)
	}
	return starts && run.numberInAmounts(l)
}

// headingBetween reports a line of text between two runs that is no record.
func (s *scanner) headingBetween(a, b *textRun) bool {
	for i := a.last + 1; i < b.first; i++ {
		l := &s.info[i]
		if l.blank() || l.tooLong || l.broken || l == b.blocks[0].header || furnitureKey(s.lines[i]) == "" {
			continue
		}
		if l.words[0].start <= s.info[a.last].words[0].start {
			return true
		}
	}
	return false
}

// numberInAmounts reports a number, page numbers aside, in a place where the
// run has amounts.
func (r *textRun) numberInAmounts(l *textLine) bool {
	if l.tooLong {
		return false
	}
	plain := l
	if pageRe.MatchString(string(l.runes)) {
		blanked := lexLine(pageRe.ReplaceAllStringFunc(string(l.runes), func(m string) string {
			return strings.Repeat(" ", len([]rune(m)))
		}), true)
		plain = &blanked
	}
	k := 0
	for _, w := range plain.words {
		for k < len(r.areas) && r.areas[k].end <= w.start {
			k++
		}
		if k == len(r.areas) {
			return false
		}
		if r.areas[k].overlap(w) > 0 && strings.ContainsFunc(plain.cut(w), unicode.IsDigit) {
			return true
		}
	}
	return false
}

// furnitureKey is a line without its page number: what a page repeats above
// and below its records. "" for a line that is only a page number.
func furnitureKey(line string) string {
	return strings.Join(strings.Fields(pageRe.ReplaceAllString(line, " ")), " ")
}

func sameWords(a, b *textLine) bool {
	return strings.Join(strings.Fields(string(a.runes)), " ") == strings.Join(strings.Fields(string(b.runes)), " ")
}

// indentedUnder reports a line that starts right of the record above it.
// Whether it is wrapped text is decided once the columns are known.
func (l *textLine) indentedUnder(run *textRun) bool {
	b := run.blocks[len(run.blocks)-1]
	if l.tooLong || len(b.records) == 0 {
		return false
	}
	return l.words[0].start > b.records[len(b.records)-1].words[0].start
}

// isHeader reports whether line i names the columns of the record below it: at
// least two labels without digits, one of them over each amount.
func (s *scanner) isHeader(i int) bool {
	l := &s.info[i]
	if l.tooLong || strings.ContainsFunc(string(l.runes), unicode.IsDigit) {
		return false
	}
	j := i + 1
	for j < len(s.info) && j <= i+maxHeaderGap && s.info[j].blank() {
		j++
	}
	if j == len(s.info) || len(s.info[j].amounts) == 0 || s.info[j].prose() {
		return false
	}
	labels := l.segments()
	if len(labels) < 2 {
		return false
	}
	k := 0
	for _, a := range s.info[j].amounts {
		for k < len(labels) && labels[k].end <= a.start {
			k++
		}
		if k == len(labels) || labels[k].overlap(a.span) <= 0 {
			return false
		}
	}
	return true
}

// column is one column of a block.
type column struct {
	span
	amount bool
	zone   int // number of amount columns left of it
	label  string
}

// table builds the run's table; false when anything about it is uncertain.
// cells counts the cells of the call against MaxCells.
func (r *textRun) table(cells *int) (Table, bool) {
	t := Table{Caption: r.caption, Source: SourceTextLines, LeftOut: r.leftOut}
	n := 0
	for _, b := range r.blocks {
		n += len(b.records)
	}
	if n < minTextRows {
		return t, false
	}
	for _, b := range r.blocks {
		if len(b.records) == 0 {
			continue
		}
		rows, lines, header, ok := b.rows(cells)
		if !ok {
			return t, false
		}
		t.LeftOut += len(b.records) - len(rows)
		if len(rows) == 0 {
			continue
		}
		if t.Header == nil {
			t.Header = header
		}
		if !slices.Equal(t.Header, header) {
			return t, false
		}
		t.Rows = append(t.Rows, rows...)
		r.rowLines = append(r.rowLines, lines...)
	}
	if len(t.Rows) < minTextRows {
		return t, false
	}
	t.CheckRows = checkRows(t)
	return t, true
}

// checkRows lists the rows (1-based) that may be no booking: a word like
// "Saldo" in them, or no text in a column that the first row fills.
func checkRows(t Table) []int {
	var out []int
	isText := make([]bool, len(t.Header))
	for _, r := range t.Rows {
		for i, c := range r {
			if c != "" && !isAmountCell(c) {
				isText[i] = true
			}
		}
	}
	for n, r := range t.Rows {
		check := false
		for i, c := range r {
			check = check || isText[i] && (totalRe.MatchString(c) || c == "" && t.Rows[0][i] != "")
		}
		if check {
			out = append(out, n+1)
		}
	}
	return out
}

func (l *textLine) total() bool { return totalRe.MatchString(string(l.runes)) }

// rows returns the block's rows, their line numbers and the column names.
// Totals that do not look like the other records are left out; everything
// else has to fit.
func (b *block) rows(cells *int) (rows [][]string, lines []int, header []string, ok bool) {
	var records []*textLine
	for _, l := range b.records {
		if !l.total() {
			records = append(records, l)
		}
	}
	if len(records) == 0 {
		return nil, nil, nil, true
	}
	for _, l := range records {
		if l.unclear {
			return nil, nil, nil, false
		}
	}
	amounts, ok := amountColumns(records)
	if !ok || len(records)*len(amounts) > MaxCells-*cells {
		return nil, nil, nil, false
	}
	cols, ok := b.columns(records, amounts)
	if !ok || len(cols) > MaxColumns || len(cols)*len(b.records) > MaxCells-*cells {
		return nil, nil, nil, false
	}
	if !wrapsFit(b.wraps, cols) {
		return nil, nil, nil, false
	}
	*cells += len(cols) * len(b.records)
	for i := range cols {
		header = append(header, cols[i].label)
	}

	dates, digits := 0, 0
	for _, l := range records {
		if l.startsWithDate() {
			dates++
		}
		if l.startsWithDigit() {
			digits++
		}
	}
	if dates > 0 && dates < len(records) {
		return nil, nil, nil, false // one of them is no booking, or no date is one
	}
	for i, l := range b.records {
		row, fits := place(l, amounts, cols)
		if l.total() {
			whole := fits && row[0] != "" && !slices.Contains(textCells(row, cols), "")
			if !whole || dates > 0 && !l.startsWithDate() {
				// Left out, unless it starts like a booking that does not fit.
				if !fits && digits == len(records) && l.startsWithDigit() {
					return nil, nil, nil, false
				}
				continue
			}
		}
		if !fits || row[0] == "" || !rowComplete(string(l.runes), row) {
			return nil, nil, nil, false
		}
		rows, lines = append(rows, row), append(lines, b.index[i])
	}
	return rows, lines, header, true
}

func (l *textLine) startsWithDigit() bool {
	return unicode.IsDigit(l.runes[l.words[0].start])
}

func (l *textLine) startsWithDate() bool {
	return dateRe.MatchString(string(l.runes[l.words[0].start:]))
}

func textCells(row []string, cols []column) []string {
	var out []string
	for i, c := range cols {
		if !c.amount && c.zone == 0 {
			out = append(out, row[i])
		}
	}
	return out
}

// amountColumns groups the records' amounts into columns. The amounts of a
// column overlap and share their left or their right edge; a record has at
// most one in each.
func amountColumns(records []*textLine) ([]span, bool) {
	var all []amountSpan
	for _, l := range records {
		all = append(all, l.amounts...)
	}
	slices.SortFunc(all, func(a, b amountSpan) int { return a.start - b.start })
	var cols []span
	var left, right span // ranges of the edges in the last column
	for _, a := range all {
		n := len(cols)
		if n == 0 || a.start >= cols[n-1].end {
			cols = append(cols, a.span)
			left, right = span{a.digits.start, a.digits.start}, span{a.digits.end, a.digits.end}
			continue
		}
		cols[n-1].end = max(cols[n-1].end, a.end)
		left = span{min(left.start, a.digits.start), max(left.end, a.digits.start)}
		right = span{min(right.start, a.digits.end), max(right.end, a.digits.end)}
		if left.end-left.start > edgeTolerance && right.end-right.start > edgeTolerance {
			return nil, false
		}
	}
	for _, l := range records {
		if _, ok := l.amountCols(cols); !ok {
			return nil, false
		}
	}
	return cols, len(cols) <= MaxColumns
}

// amountCols returns the column of each of the line's amounts; false when one
// is in none or two are in the same.
func (l *textLine) amountCols(cols []span) ([]int, bool) {
	var out []int
	k := 0
	for _, a := range l.amounts {
		for k < len(cols) && cols[k].end <= a.start {
			k++
		}
		if k == len(cols) || cols[k].start > a.start || cols[k].end < a.end {
			return nil, false
		}
		out = append(out, k)
		k++
	}
	return out, true
}

// zoned is a word that is no amount, with the number of amount columns left
// of it.
type zoned struct {
	span
	zone int
}

// textWords returns the line's words outside its amounts. A word may reach
// into an amount column only next to an amount of its own line; in an empty one
// it is not certain where it belongs.
func (l *textLine) textWords(amounts []span) ([]zoned, bool) {
	at, ok := l.amountCols(amounts)
	if !ok {
		return nil, false
	}
	var out []zoned
	zone, next := 0, 0
	for _, w := range l.words {
		for zone < len(amounts) {
			for next < len(at) && at[next] < zone {
				next++
			}
			edge := amounts[zone]
			if next < len(at) && at[next] == zone {
				edge = l.amounts[next].span
			}
			if w.start >= edge.end {
				zone++
				continue
			}
			if w.end > edge.start {
				if next < len(at) && at[next] == zone {
					zone = -zone - 1 // part of the amount
					break
				}
				return nil, false
			}
			break
		}
		if zone < 0 {
			zone = -zone - 1
			continue
		}
		out = append(out, zoned{w, zone})
	}
	return out, true
}

// columns finds the block's columns, left to right, with their names.
func (b *block) columns(records []*textLine, amounts []span) ([]column, bool) {
	var words []zoned
	for _, l := range records {
		ws, ok := l.textWords(amounts)
		if !ok {
			return nil, false
		}
		words = append(words, ws...)
		if b.header == nil && len(ws) > 0 && ws[0].zone == 0 {
			// Without a header only a clear gap tells a list from text.
			last := ws[0]
			for _, w := range ws {
				if w.zone == 0 {
					last = w
				}
			}
			if l.amounts[0].start-last.end < 2 {
				return nil, false
			}
		}
	}
	slices.SortFunc(words, func(a, b zoned) int {
		if a.zone != b.zone {
			return a.zone - b.zone
		}
		return a.start - b.start
	})
	starts := map[zoned]int{} // words that start at span.start, by zone
	for _, w := range words {
		starts[zoned{span{w.start, 0}, w.zone}]++
	}
	// Columns every row separates by two blanks; narrow are the places in them
	// that every row leaves blank once, with a word right after.
	var cols []column
	narrow := map[int][]int{} // by column start
	zone := 0
	for _, w := range words {
		for ; zone < w.zone; zone++ {
			cols = append(cols, column{span: amounts[zone], amount: true, zone: zone})
		}
		n := len(cols)
		if n == 0 || cols[n-1].amount || w.start-cols[n-1].end >= 2 {
			cols = append(cols, column{span: w.span, zone: w.zone})
			continue
		}
		last := &cols[n-1]
		if w.start-last.end == 1 && starts[zoned{span{w.start, 0}, w.zone}] == len(records) {
			narrow[last.start] = append(narrow[last.start], w.start)
		}
		last.end = max(last.end, w.end)
	}
	for ; zone < len(amounts); zone++ {
		cols = append(cols, column{span: amounts[zone], amount: true, zone: zone})
	}
	if b.header == nil {
		return unnamed(cols), true
	}
	return name(cols, narrow, b.header, records)
}

func unnamed(cols []column) []column {
	for i := range cols {
		if cols[i].label == "" {
			cols[i].label = "column_" + strconv.Itoa(i+1)
		}
	}
	return cols
}

// name gives the columns the header's labels and splits those that hold more
// than one label at their narrow gaps.
func name(cols []column, narrow map[int][]int, header *textLine, records []*textLine) ([]column, bool) {
	labels := make([][]span, len(cols))
	var unused []span
	for _, seg := range header.segments() {
		at, n := best(cols, seg)
		if n <= 1 {
			if at < 0 {
				unused = append(unused, seg)
			} else {
				labels[at] = append(labels[at], seg)
			}
			continue
		}
		// One label text over several columns ("Datum Beleg"): by word.
		from := -1
		for _, w := range header.words {
			if w.start < seg.start || w.end > seg.end {
				continue
			}
			at, n := best(cols, w)
			if n > 1 && tied(cols, w) {
				return nil, false
			}
			if at < 0 {
				if from < 0 {
					return nil, false
				}
				at = from // a second word of the label before
			}
			if at == from {
				labels[at][len(labels[at])-1].end = w.end
			} else {
				labels[at] = append(labels[at], w)
			}
			from = at
		}
	}

	var out []column
	missing := false
	for i, c := range cols {
		k := len(labels[i])
		switch {
		case k == 0:
			if c.amount {
				return nil, false
			}
			missing = true
			out = append(out, c)
		case k == 1:
			c.label = header.cut(labels[i][0])
			out = append(out, c)
		case c.amount || len(narrow[c.start]) < k-1:
			return nil, false
		default:
			cuts := narrow[c.start]
			if len(cuts) > k-1 {
				// More gaps than columns: in a few rows the words of a text can
				// line up, too. The first ones are columns if what is left of
				// them is a number in every row.
				cuts = cuts[:k-1]
				if !numbersUpTo(records, c.start, cuts) {
					return nil, false
				}
			}
			from := c.start
			for j, label := range labels[i] {
				part := c
				part.start, part.label = from, header.cut(label)
				if j < len(cuts) {
					part.end = cuts[j] - 1
					from = cuts[j]
				}
				if part.overlap(label) <= 0 {
					return nil, false
				}
				out = append(out, part)
			}
		}
	}
	// A label over nothing names a column without entries, like an empty
	// credit column. It may also be the label of a column without one, or of
	// a part of the text column left of it.
	for _, u := range unused {
		for i, c := range cols {
			if !c.amount && c.end <= u.start && len(narrow[c.start]) >= len(labels[i]) &&
				(i+1 == len(cols) || cols[i+1].start >= u.end) {
				return nil, false
			}
		}
		if missing {
			return nil, false
		}
		at := slices.IndexFunc(out, func(c column) bool { return c.start >= u.end })
		if at < 0 {
			at = len(out)
		}
		out = slices.Insert(out, at, column{span: u, label: header.cut(u), zone: -1})
	}
	return unnamed(out), true
}

// best returns the column that shares most characters with s (-1: none) and
// how many columns share any.
func best(cols []column, s span) (at, n int) {
	at = -1
	most := 0
	for i, c := range cols {
		if o := c.overlap(s); o > 0 {
			n++
			if o > most {
				at, most = i, o
			}
		}
	}
	return at, n
}

func tied(cols []column, s span) bool {
	most, twice := 0, false
	for _, c := range cols {
		switch o := c.overlap(s); {
		case o > most:
			most, twice = o, false
		case o > 0 && o == most:
			twice = true
		}
	}
	return twice
}

// numbersUpTo reports whether each column that ends at a cut is one word with
// a digit in every record.
func numbersUpTo(records []*textLine, start int, cuts []int) bool {
	for _, l := range records {
		k := 0
		from := start
		for _, w := range l.words {
			if w.start < start {
				continue
			}
			if k == len(cuts) {
				break
			}
			if w.start < from || w.end >= cuts[k] || !strings.ContainsFunc(l.cut(w), unicode.IsDigit) {
				return false
			}
			from = cuts[k]
			k++
		}
		if k < len(cuts) {
			return false
		}
	}
	return true
}

// wrapsFit reports whether every indented line starts where a text column
// right of the first one starts; else it may be a heading between bookings.
func wrapsFit(wraps []*textLine, cols []column) bool {
	for _, l := range wraps {
		fits := false
		for i, c := range cols {
			d := l.words[0].start - c.start
			fits = fits || i > 0 && !c.amount && c.zone == 0 && d >= -1 && d <= 1
		}
		if !fits {
			return false
		}
	}
	return true
}

// place cuts a line into the columns' cells, verbatim.
func place(l *textLine, amounts []span, cols []column) ([]string, bool) {
	if l.unclear {
		return nil, false
	}
	at, ok := l.amountCols(amounts)
	if !ok {
		return nil, false
	}
	words, ok := l.textWords(amounts)
	if !ok {
		return nil, false
	}
	row := make([]string, len(cols))
	k, next := 0, 0
	for i, c := range cols {
		if c.zone < 0 {
			continue // a label without entries
		}
		if c.amount {
			if next < len(at) && at[next] == c.zone {
				row[i] = l.cut(l.amounts[next].span)
				next++
			}
			continue
		}
		from := k
		for k < len(words) && words[k].zone == c.zone && words[k].end <= c.end {
			if words[k].start < c.start {
				return nil, false
			}
			k++
		}
		if k > from {
			row[i] = l.cut(span{words[from].start, words[k-1].end})
		}
	}
	return row, k == len(words) && next == len(at)
}

// isAmountCell reports a cell that is one amount and nothing else.
func isAmountCell(c string) bool {
	c = strings.TrimSpace(c)
	for _, cur := range []string{"€", "EUR"} {
		c = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(c, cur), cur))
	}
	if r := []rune(c); len(r) > 1 && signRune(r[0]) {
		c = string(r[1:])
	} else if len(r) > 1 && signRune(r[len(r)-1]) {
		c = string(r[:len(r)-1])
	}
	return germanRe.MatchString(c) || englishRe.MatchString(c)
}

// rowComplete is the check every row has to pass, whatever found its columns:
// the cells hold every character of the line in its order, and each amount of
// the line is a cell of its own.
func rowComplete(line string, row []string) bool {
	if squeeze(line) != squeeze(strings.Join(row, "")) {
		return false
	}
	want := decimals(line, true)
	n := 0
	for _, c := range row {
		in := decimals(c, true)
		if len(in) == 0 {
			continue
		}
		if len(in) > 1 || !isAmountCell(c) || n == len(want) || c[in[0][0]:in[0][1]] != line[want[n][0]:want[n][1]] {
			return false
		}
		n++
	}
	return n == len(want)
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), "") }

// numberWords are the words with a digit in the tables' cells.
func numberWords(tables []Table) map[string]bool {
	out := map[string]bool{}
	for _, t := range tables {
		for _, r := range append([][]string{t.Header}, t.Rows...) {
			for _, c := range r {
				for _, w := range digitWords(c) {
					out[w] = true
				}
			}
		}
	}
	return out
}

// digitWords returns the words of s that hold a digit, each from its first to
// its last digit: "1.000,00€" and "1.000,00 €" are the same amount.
func digitWords(s string) []string {
	var out []string
	for _, w := range strings.Fields(s) {
		w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsDigit(r) })
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

func allIn(words []string, in map[string]bool) bool {
	for _, w := range words {
		if !in[w] {
			return false
		}
	}
	return len(words) > 0
}

// overlaps reports whether t repeats rows of the tables that known comes from:
// a row with all its numbers in known, or, where rows have a single number (a
// coincidence is likely), half of the rows.
func overlaps(t Table, known map[string]bool) bool {
	single := 0
	for _, r := range t.Rows {
		words := digitWords(strings.Join(r, " "))
		if !allIn(words, known) {
			continue
		}
		if len(words) > 1 {
			return true
		}
		single++
	}
	return single*2 >= len(t.Rows)
}
