package doctables

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
// run with a row of theirs (coveredBy) is left out, so no row is in two CSVs.
// A line whose row there has another sign, or the amount in another column, is
// counted in outside.
// outside is the number of lines with an amount, or of a booking whose amount
// cannot be read, or with a number that may be an amount or a date, that are in
// no table of either kind.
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

	// repeats decides whether a run's rows are a second copy; covered, which is
	// stricter, whether a line has to be looked at.
	repeats, covered := s.coveredBy(known, false), s.coveredBy(known, true)
	cells := 0
	for _, r := range s.runs {
		if r.refused {
			continue
		}
		t, ok := r.table(&cells)
		if !ok {
			continue
		}
		if s.overlaps(r.rowLines, repeats) {
			for _, i := range r.rowLines {
				s.info[i].inTable = covered[i]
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
		if !l.counts() || l.inTable {
			continue
		}
		// As in overlaps: a single number in known may be a coincidence.
		if covered[i] && len(digitWords(s.lines[i])) > 1 {
			continue
		}
		outside++
	}
	return tables, outside
}

// span is a range of characters of a line.
type span struct{ start, end int }

func (a span) overlap(b span) int { return min(a.end, b.end) - max(a.start, b.start) }

func (a span) join(b span) span { return span{min(a.start, b.start), max(a.end, b.end)} }

// area is a place with amounts; left, right and full are the ranges of where
// their digits start, their digits end and they end with sign and currency.
type area struct {
	span
	left, right, full span
}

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

	totalKnown, isTotal bool // see total

	wrap    bool // counted as wrapped text of the record above
	broken  bool // see refuseBroken
	doubt   bool // see mayBeAmount
	heading bool // a balance that ended a run
}

func (l *textLine) hasAmount() bool { return len(l.amounts) > 0 || l.unclear || l.amount }

// counts reports a line that has to be in a table or be counted.
func (l *textLine) counts() bool { return l.hasAmount() || l.broken || l.doubt }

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
	pageRe    = regexp.MustCompile(`(?i)\b(?:(?:seite|page)\s*:?\s*|blatt ?:? ?)\d+(?:\s*(?:von|of|/)\s*\d+)?`)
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
	runs  []*textRun

	rowChecks int // see maxRowChecks
}

// lex reads the lines. Whether "15.02" is an amount or a date depends on how
// decimals are written, which is decided for each block of lines without a
// blank one between: a comma somewhere in the text says nothing about a block
// that writes "99.80".
func (s *scanner) lex() {
	comma := slices.ContainsFunc(s.lines, hasGerman)
	s.info = make([]textLine, len(s.lines))
	for i, l := range s.lines {
		s.info[i] = lexLine(l, comma)
	}
	if !comma {
		return
	}
	for from := 0; from < len(s.info); {
		to := from
		german, english := false, false
		atEnd := 0 // lines that end in a number like "15.02"
		for ; to < len(s.info) && !s.info[to].blank(); to++ {
			l := &s.info[to]
			if l.hasAmount() && l.prose() {
				continue // a sentence above the block
			}
			german = german || hasGerman(s.lines[to])
			if l.endsLikeDate() {
				atEnd++
			}
			english = english || slices.ContainsFunc(l.amounts, func(a amountSpan) bool { return englishRe.MatchString(l.cut(a.digits)) })
		}
		for i := from; i < to; i++ {
			if english && !german && !(s.info[i].hasAmount() && s.info[i].prose()) {
				s.info[i] = lexLine(s.lines[i], false)
			} else {
				s.info[i].doubt = s.info[i].mayBeAmount() || atEnd >= minTextRows && s.info[i].endsLikeDate()
			}
		}
		from = to + 1
	}
}

// hasGerman reports an amount with a decimal comma.
func hasGerman(line string) bool {
	return slices.ContainsFunc(decimals(line, false), func(m []int) bool { return germanRe.MatchString(line[m[0]:m[1]]) })
}

// mayBeAmount reports a number like "15.02" that was read as a date but is set
// apart from the text before it, as amounts are.
func (l *textLine) mayBeAmount() bool {
	for i := 1; i < len(l.words); i++ {
		if l.words[i].start-l.words[i-1].end > 1 && l.likeDate(i) {
			return true
		}
	}
	return false
}

// endsLikeDate reports a line that ends in a number like "15.02" after other
// words. One may be a sentence, several in a block are a column.
func (l *textLine) endsLikeDate() bool { return len(l.words) > 1 && l.likeDate(len(l.words)-1) }

func (l *textLine) likeDate(i int) bool {
	return dayMonRe.MatchString(strings.Trim(strings.ReplaceAll(l.cut(l.words[i]), "EUR", ""), "€+-−–()"))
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

var (
	// Balances that start or end an account.
	opensRe = regexp.MustCompile(`(?i)anfangs|eröffnung|opening`)
	endsRe  = regexp.MustCompile(`(?i)end(?:bestand|saldo|stand)|schluss|closing`)
	carryRe = regexp.MustCompile(`(?i)^\s*übertrag\b`)
	partRe  = regexp.MustCompile(`^(?:\d{1,2}|(?:19|20)\d\d|\d{1,2}\.(?:19|20)\d\d)$`)
)

// headsAccount reports a total with more text than the word for it and a
// period: "Sparkonto Anfangsbestand", "Saldo Konto 4711", not "Summe 01/2025"
// or "Saldo am 31.01.". The text may name another account.
func (l *textLine) headsAccount() bool {
	if l.tooLong || !l.total() {
		return false
	}
	plain := lexLine(pageRe.ReplaceAllString(string(l.runes), " "), true)
	for _, w := range plain.words {
		word := plain.cut(w)
		if dateRe.MatchString(word) || len(decimals(word, true)) > 0 {
			continue
		}
		for _, part := range strings.FieldsFunc(word, func(r rune) bool { return strings.ContainsRune("-–/:,;()=", r) }) {
			r, _ := utf8.DecodeRuneInString(part)
			switch {
			case totalRe.MatchString(part), part == "€", strings.EqualFold(part, "EUR"), strings.EqualFold(part, "Euro"),
				partRe.MatchString(strings.TrimRight(part, ".")), signWord(part):
			case unicode.IsLower(r) && utf8.RuneCountInString(part) <= 3: // "am", "per"
			default:
				return true
			}
		}
	}
	return false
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
	before, after := len(l.words), len(l.words) // the words next to it
	for i, w := range l.words {
		if w.end <= a.start {
			before = i
		} else if w.start >= a.end {
			after = i
			break
		}
	}
	if before == len(l.words) {
		before = -1
	}
	if l.signBeside(a.span, before, -1) || l.signBeside(a.span, after, 1) {
		return a, false
	}
	if before < 0 {
		return a, true
	}
	w := l.words[before]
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

// signBeside looks for the sign of amount a in the words from word i on, left
// (step -1) or right of it: a word of signs alone, or a parenthesis set apart.
// Short words without a digit may be a currency and are skipped. Only a dash
// between two words of a text with a gap to the amount ("Miete - Büro") is no
// sign.
func (l *textLine) signBeside(a span, i, step int) bool {
	gap, text := 0, true // text: no skipped word must be a currency
	last := a
	for first := true; i >= 0 && i < len(l.words); i, first = i+step, false {
		w := l.words[i]
		word := l.cut(w)
		if first {
			gap = max(a.start-w.end, w.start-a.end)
		}
		if signWord(word) {
			if first || gap < 2 || !text {
				return true
			}
			j := i + step
			if j < 0 || j >= len(l.words) || max(last.start-w.end, w.start-last.end) != 1 {
				return true
			}
			next := l.words[j]
			return max(w.start-next.end, next.start-w.end) != 1 || !strings.ContainsFunc(l.cut(next), unicode.IsLetter)
		}
		if step < 0 && strings.ContainsAny(word, "([<") && !strings.ContainsAny(word, ")]>") ||
			step > 0 && strings.ContainsAny(word, ")]>") && !strings.ContainsAny(word, "([<") {
			return first || !text || len([]rune(word)) == 1
		}
		bare := strings.TrimFunc(word, func(r rune) bool { return signWord(string(r)) })
		if !shortWord(bare) {
			return false
		}
		if bare != word {
			return true // "-USD"
		}
		text = text && !surelyCurrency(word)
		last = w
	}
	return false
}

// shortWord reports a word that can be a currency: up to four letters or
// currency symbols.
func shortWord(s string) bool {
	n := 0
	for _, r := range s {
		if r != '.' && !unicode.IsLetter(r) && !unicode.Is(unicode.Sc, r) {
			return false
		}
		n++
	}
	return n > 0 && n <= 4
}

// surelyCurrency: a symbol, a code in capitals, or the euro in letters. Any
// other short word can be one, too; see currencyColumn.
func surelyCurrency(s string) bool {
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Sc, r) }) || strings.EqualFold(s, "euro") {
		return true
	}
	return len(s) == 3 && !strings.ContainsFunc(s, func(r rune) bool { return r < 'A' || r > 'Z' })
}

// currencyColumn reports records that all have a short word next to their
// amount, one of them behind a dash ("Miete - kr   50,00"): it is a currency
// rather than a text, and the dash the sign.
func currencyColumn(records []*textLine) bool {
	dash := false
	for _, l := range records {
		if len(l.amounts) == 0 {
			return false
		}
		i := len(l.words) - 1
		for i >= 0 && l.words[i].end > l.amounts[0].start {
			i--
		}
		if i < 0 || !shortWord(l.cut(l.words[i])) {
			return false
		}
		dash = dash || i > 0 && signWord(l.cut(l.words[i-1]))
	}
	return dash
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
	bookings, dates, digits bool
	// plainDates: no record has text glued to its date; firstEnd is where the
	// first words end.
	plainDates bool
	firstEnd   int
	areas      []area
}

// add appends a record to the run's last block.
func (r *textRun) add(i int, l *textLine) {
	b := r.blocks[len(r.blocks)-1]
	b.records, b.index = append(b.records, l), append(b.index, i)
	r.last = i
	if !l.total() {
		r.plainDates = (r.plainDates || !r.bookings) && l.plainDate()
		r.bookings = true
		r.firstEnd = max(r.firstEnd, l.words[0].end)
		r.dates = r.dates || l.startsWithDate()
		r.digits = r.digits || l.startsWithDigit()
	}
	for _, a := range l.amounts {
		k, _ := slices.BinarySearchFunc(r.areas, a.start, func(s area, start int) int {
			if s.end <= start {
				return -1
			}
			return 1
		})
		to := area{a.span, span{a.digits.start, a.digits.start}, span{a.digits.end, a.digits.end}, span{a.end, a.end}}
		n := k
		for n < len(r.areas) && r.areas[n].start < to.end {
			o := r.areas[n]
			to = area{to.join(o.span), to.left.join(o.left), to.right.join(o.right), to.full.join(o.full)}
			n++
		}
		r.areas = slices.Replace(r.areas, k, n, to)
	}
}

// popHeader takes a repeated header without records off the run, for the run
// that follows.
func (r *textRun) popHeader() *textLine {
	n := len(r.blocks) - 1
	if n == 0 || len(r.blocks[n].records) > 0 {
		return nil
	}
	h := r.blocks[n].header
	r.blocks = r.blocks[:n]
	return h
}

// lastTotal reports whether the run has bookings and its last record is a
// total, not laid out like them, that matches re.
func (r *textRun) lastTotal(s *scanner, re *regexp.Regexp) bool {
	l := &s.info[r.last]
	return r.bookings && l.total() && !r.startsLike(l) && re.MatchString(string(l.runes))
}

// startsLike reports a line that starts like the run's records: with a date,
// or a digit if they have none.
func (r *textRun) startsLike(l *textLine) bool {
	return r.dates && l.startsWithDate() || r.digits && !r.dates && l.startsWithDigit()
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
			if run != nil && run.bookings && !run.startsLike(l) {
				if l.headsAccount() || l.total() && opensRe.MatchString(string(l.runes)) {
					h := run.popHeader()
					closeRun()
					l.heading = true
					note(i)
					if !opensRe.MatchString(string(l.runes)) {
						caption = "" // the end of the account above
					}
					header = h
					continue
				}
			}
			if run != nil && !l.total() && run.lastTotal(s, endsRe) {
				h := run.popHeader()
				closeRun()
				header = h
			}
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
				// A balance right above the header belongs to it, but for what a
				// page carries over.
				if len(pending) == 0 && !page && run.lastTotal(s, totalRe) && !run.lastTotal(s, carryRe) {
					closeRun()
				} else {
					goOn(true)
				}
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
		case run != nil && gap == 0 && len(pending) == 0 && !page && !pageNumberRe.MatchString(s.lines[i]) && l.indentedUnder(run) && !run.numberInAmounts(l):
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
			if l.heading {
				near = false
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
			if l.heading {
				ended = true
				continue
			}
			if s.recordLike(run, i, !ended) {
				l.broken, run.refused, broken = true, true, true
			}
			// A footer with numbers of its own does not hide a booking below.
			if !run.numberInAmounts(l) && !run.startsLike(l) && !pageNumberRe.MatchString(s.lines[i]) {
				ended = true
			}
		}
		before = nil
		if broken {
			before = run
		}
		from = run.last + 1
	}
}

// recordLike reports whether line i may be a booking without an amount that can
// be read: it starts like the run's records (a date or a digit) and has a number
// under their amounts. With either, one of the two is enough, but a date in a
// text ("31.01.2025, Musterstadt") and a number that cannot be an amount do not
// count.
func (s *scanner) recordLike(run *textRun, i int, either bool) bool {
	l := &s.info[i]
	if l.tooLong {
		return either
	}
	if pageNumberRe.MatchString(s.lines[i]) {
		return false
	}
	if run.startsLike(l) {
		return run.numberInAmounts(l) || either && !(run.plainDates && l.dateInText())
	}
	return either && run.amountLike(l)
}

func (l *textLine) plainDate() bool {
	return l.startsWithDate() && !strings.HasSuffix(l.cut(l.words[0]), ",")
}

// dateInText reports a line of text that starts with a date and a comma, has no
// gap and no other number.
func (l *textLine) dateInText() bool {
	if !l.startsWithDate() || l.plainDate() || len(l.segments()) != 1 {
		return false
	}
	return !slices.ContainsFunc(l.words[1:], func(w span) bool { return strings.ContainsFunc(l.cut(w), unicode.IsDigit) })
}

var (
	pageNumberRe = regexp.MustCompile(`(?i)^\s*(?:[-–] ?)?(?:(?:s\.|seite|page) *)?\d{1,3}(?: ?(?:/|von|of) ?\d{1,3})?(?: ?[-–])?\s*$`)
	// Not amounts, in a line of text. A page number has no separator or
	// currency after it.
	noAmountRe = regexp.MustCompile(`\b(?:[Ss]eite|SEITE|[Pp]age|PAGE|S\.) *:? *\d{1,3}(?: ?(?:/|von|of) ?\d{1,3})?(?:\s|$)` +
		`|\b[A-Z]{2}\d{2}(?: ?[\dA-Z]{4}){2,7}(?: [\dA-Z]{1,3})?(?:[\s,;]|$)` + // IBAN
		`|\b\d{5} \pL[\pL.-]{4,}`) // postcode and town
	numberWordRe = regexp.MustCompile(`^\d[\d.,'’]*$`)
	periodRe     = regexp.MustCompile(`^(?:0?[1-9]|1[0-2])\.(?:19|20)\d\d$`)
)

// amountLike reports a number in a line that does not start like a record, at
// an edge of the run's amounts, that may be an amount. A bare number below 1000
// is one only in a line that can be a record: without text under the dates.
func (r *textRun) amountLike(l *textLine) bool {
	text := noAmountRe.ReplaceAllStringFunc(string(l.runes), func(m string) string {
		return strings.Repeat(" ", utf8.RuneCountInString(m))
	})
	plain := lexLine(text, true)
	for i, w := range plain.words {
		word := plain.cut(w)
		if dateRe.MatchString(word) || periodRe.MatchString(word) {
			continue
		}
		core := strings.TrimFunc(word, func(c rune) bool { return signWord(string(c)) || unicode.Is(unicode.Sc, c) || c == '(' || c == ')' })
		core = strings.TrimSuffix(strings.TrimPrefix(core, "EUR"), "EUR")
		if !numberWordRe.MatchString(core) {
			continue
		}
		digits := span{w.start + utf8.RuneCountInString(word[:strings.Index(word, core)]), 0}
		digits.end = digits.start + utf8.RuneCountInString(strings.TrimRight(core, ".,'’"))
		full := w
		group, money := false, word != core || len(core) > 3
		if i > 0 {
			switch prev := plain.cut(plain.words[i-1]); {
			case w.start-plain.words[i-1].end != 1:
			case len(core) == 3 && len(prev) <= 3 && numberWordRe.MatchString(prev):
				group = true // "20 000"
			case shortWord(prev) && surelyCurrency(prev):
				money = true
			}
		}
		if i+1 < len(plain.words) && plain.words[i+1].start-w.end == 1 {
			if next := plain.cut(plain.words[i+1]); strings.HasPrefix(next, "%") {
				continue
			} else if surelyCurrency(next) {
				full.end, money = plain.words[i+1].end, true
			}
		}
		if !group && len(core) > 1 && core[0] == '0' && core[1] != ',' && core[1] != '.' {
			continue // an area code
		}
		if !group && !money && r.dates && l.words[0].start < r.firstEnd {
			continue // "Anzahl Buchungen   3"
		}
		if r.atEdge(digits, full) {
			return true
		}
	}
	return false
}

// atEdge reports whether a number ends, or starts, where amounts do. One whose
// decimals are missing may end at the separator.
func (r *textRun) atEdge(digits, full span) bool {
	const decimals = 3
	for _, a := range r.areas {
		tight := false
		for _, edge := range []span{a.right, a.full} {
			if edge.end-edge.start > edgeTolerance {
				continue
			}
			tight = true
			for _, at := range []int{digits.end, full.end} {
				if at >= edge.start-decimals && at <= edge.end+edgeTolerance {
					return true
				}
			}
		}
		if a.left.end-a.left.start <= edgeTolerance {
			tight = true
			if digits.start >= a.left.start-edgeTolerance && digits.start <= a.left.end+edgeTolerance {
				return true
			}
		}
		if !tight && a.overlap(full) > 0 {
			return true
		}
	}
	return false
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

var yearLabelRe = regexp.MustCompile(`(\pL) (?:19|20)\d\d\b`)

// isHeader reports whether line i names the columns of the record below it: at
// least two labels without digits, one of them over each amount.
func (s *scanner) isHeader(i int) bool {
	l := &s.info[i]
	if l.tooLong {
		return false
	}
	names := yearLabelRe.ReplaceAllString(string(l.runes), "$1")
	if strings.ContainsFunc(names, unicode.IsDigit) {
		return false
	}
	j := i + 1
	for j < len(s.info) && j <= i+maxHeaderGap && s.info[j].blank() {
		j++
	}
	if j == len(s.info) || len(s.info[j].amounts) == 0 || s.info[j].prose() {
		return false
	}
	// "Betrag 2025" is a label only where records start with a date; else the
	// line may be a booking.
	if names != string(l.runes) && !s.info[j].startsWithDate() {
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
	t.SignColumns = signColumns(t)
	return t, true
}

var signCellRe = regexp.MustCompile(`(?i)^(?:[shcd]|[cd]r\.?|soll|haben)$`)

// signColumns names the columns with nothing but signs, or marks for debit and
// credit, in them.
func signColumns(t Table) []string {
	var out []string
	for i, h := range t.Header {
		signs, other := 0, false
		for _, r := range t.Rows {
			switch {
			case r[i] == "":
			case signWord(r[i]) || signCellRe.MatchString(r[i]):
				signs++
			default:
				other = true
			}
		}
		if signs > 0 && !other {
			out = append(out, h)
		}
	}
	return out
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

// total reports a line with a word for a total. It is asked often and the
// match is slow, so the answer is kept.
func (l *textLine) total() bool {
	if !l.totalKnown {
		l.totalKnown, l.isTotal = true, totalRe.MatchString(string(l.runes))
	}
	return l.isTotal
}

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
	if currencyColumn(records) {
		return nil, nil, nil, false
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
	return len(l.words) > 0 && unicode.IsDigit(l.runes[l.words[0].start])
}

func (l *textLine) startsWithDate() bool {
	return len(l.words) > 0 && dateRe.MatchString(string(l.runes[l.words[0].start:]))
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
			cols[i].label = columnName(i)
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

// digitWords returns the words of s that hold a digit, each from its first to
// its last digit: "1.000,00€" and "1.000,00 €" are the same amount.
func digitWords(s string) []string {
	var out []string
	for _, w := range strings.Fields(s) {
		if w = trimToDigits(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func trimToDigits(w string) string {
	return strings.TrimFunc(w, func(r rune) bool { return !unicode.IsDigit(r) })
}

var (
	currencyRe = regexp.MustCompile(` ?(?:€|\bEUR\b) ?`)
	debitRe    = regexp.MustCompile(`(?i)^(?:[sd]|dr\.?|soll)$`)
	wordRe     = regexp.MustCompile(`[^ ]+`)
)

// signedWords is digitWords with "-" before a negative number, however the
// text writes the sign: "-10,00", "10,00-", "(10,00)", "10,00 S". A dash set
// apart from an amount may as well be an empty column; the amount then gets a
// "?", which matches only its like. In s, two blanks part columns.
func signedWords(s string) []string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	s = currencyRe.ReplaceAllString(s, " ")
	at := wordRe.FindAllStringIndex(s, -1)
	word := func(i int) string {
		if i < 0 || i >= len(at) {
			return ""
		}
		return s[at[i][0]:at[i][1]]
	}
	// apart reports whether words i and i+1 are in different columns.
	apart := func(i int) bool { return i < 0 || i+1 >= len(at) || at[i+1][0]-at[i][1] > 1 }
	var out []string
	for i := range at {
		w := word(i)
		num := trimToDigits(w)
		if num == "" {
			continue
		}
		before, after, _ := strings.Cut(w, num)
		prev, next := word(i-1), word(i+1)
		sign := ""
		switch amount := decimalRe.MatchString(num) && !dayDotRe.MatchString(num); {
		case isMinus(before):
			sign = "-"
		case !amount:
		case isMinus(after), strings.HasSuffix(before, "(") && strings.HasPrefix(after, ")"), prev == "(", debitRe.MatchString(next),
			before == "" && isMinus(prev) && !apart(i-1) && apart(i-2),
			after == "" && isMinus(next) && !apart(i) && apart(i+1):
			sign = "-"
		case before == "" && isMinus(prev), after == "" && isMinus(next):
			sign = "?"
		}
		out = append(out, sign+num)
	}
	return out
}

func isMinus(s string) bool { return signWord(s) && !strings.ContainsAny(s, "+±⁺₊﹢＋") }

// letterWords returns the words of s with three letters or more, in lower
// case, the euro aside.
func letterWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if utf8.RuneCountInString(w) > 2 && w != "eur" && w != "euro" {
			out = append(out, w)
		}
	}
	return out
}

// knownRow is a row of a markdown table, its words sorted; left is how many
// equal rows are not yet matched by a line.
type knownRow struct {
	digits, letters []string
	places          string // see amountPlaces
	left            int
}

// covers reports whether the row holds a line: all its numbers and, where both
// have a text, a word of it.
func (k *knownRow) covers(digits, letters []string, exact bool) bool {
	if k.left == 0 || len(digits) > len(k.digits) || exact && len(digits) != len(k.digits) {
		return false
	}
	at := 0
	for _, w := range digits { // both sorted
		for at < len(k.digits) && k.digits[at] < w {
			at++
		}
		if at == len(k.digits) || k.digits[at] != w {
			return false
		}
		at++
	}
	return len(letters) == 0 || len(k.letters) == 0 || slices.ContainsFunc(letters, func(w string) bool {
		_, ok := slices.BinarySearch(k.letters, w)
		return ok
	})
}

// maxRowChecks bounds the comparisons of lines with rows. A line past it is
// taken for one the tables do not have.
const maxRowChecks = 2_000_000

// amountPlaces says which of n amount columns a row fills, for a row with an
// empty one. Counted from the left, the columns of the printed lines and of the
// markdown table are the same.
func amountPlaces(filled []int, n int) string {
	slices.Sort(filled)
	filled = slices.Compact(filled)
	if len(filled) == 0 || len(filled) == n {
		return ""
	}
	return fmt.Sprint(filled, n)
}

// linePlaces returns the amountPlaces of the lines in runs.
func (s *scanner) linePlaces() map[int]string {
	out := map[int]string{}
	for _, r := range s.runs {
		for _, b := range r.blocks {
			for _, i := range b.index {
				var filled []int
				for _, m := range decimals(s.lines[i], true) {
					start := utf8.RuneCountInString(s.lines[i][:m[0]])
					at := span{start, start + m[1] - m[0]}
					// -1 for an amount in no known column: matches nothing.
					filled = append(filled, slices.IndexFunc(r.areas, func(a area) bool { return a.overlap(at) > 0 }))
				}
				out[i] = amountPlaces(filled, len(r.areas))
			}
		}
	}
	return out
}

// rowPlaces returns a function for the amountPlaces of the rows of tables. The
// pages of one table have the same header; its amount columns are those of all
// of them.
func rowPlaces(tables []Table) func(t *Table, row []string) string {
	columns := map[string][]bool{}
	key := func(t *Table) string { return strings.Join(t.Header, "\x00") }
	for i := range tables {
		t := &tables[i]
		has := columns[key(t)]
		if has == nil {
			has = make([]bool, len(t.Header))
			columns[key(t)] = has
		}
		for _, r := range t.Rows {
			for c, cell := range r {
				has[c] = has[c] || len(decimals(cell, true)) > 0
			}
		}
	}
	return func(t *Table, row []string) string {
		var filled []int
		n := 0
		for c, has := range columns[key(t)] {
			if !has {
				continue
			}
			if len(decimals(row[c], true)) > 0 {
				filled = append(filled, n)
			}
			n++
		}
		return amountPlaces(filled, n)
	}
}

// coveredBy matches the lines that count with the rows of tables, a row with
// one line, and reports the lines that found theirs. A header covers none: a
// booking in one is in no row (see Table.HeaderMayBeRow). With strict, the
// amounts also need the same signs and, where a row leaves an amount column
// empty, the same places; what is not clear does not match. Equal rows go
// first, so that a line with fewer numbers does not take the row of another
// one. Numbers found in several rows make no line known.
func (s *scanner) coveredBy(tables []Table, strict bool) []bool {
	covered := make([]bool, len(s.lines))
	byKey := map[string]*knownRow{}
	byWord := map[string][]*knownRow{}
	words := digitWords
	var linePlaces map[int]string
	places := func(*Table, []string) string { return "" }
	if strict {
		words, linePlaces, places = signedWords, s.linePlaces(), rowPlaces(tables)
	}
	s.rowChecks = 0
	add := func(t *Table, cells []string) {
		line := strings.Join(cells, "  ")
		digits, letters, place := words(line), letterWords(line), places(t, cells)
		if len(digits) == 0 {
			return
		}
		slices.Sort(digits)
		slices.Sort(letters)
		key := strings.Join(digits, " ") + "|" + strings.Join(letters, " ") + "|" + place
		if k := byKey[key]; k != nil {
			k.left++
			return
		}
		k := &knownRow{digits: digits, letters: letters, places: place, left: 1}
		byKey[key] = k
		for i, w := range digits {
			if i == 0 || digits[i-1] != w {
				byWord[w] = append(byWord[w], k)
			}
		}
	}
	for i := range tables {
		for _, r := range tables[i].Rows {
			add(&tables[i], r)
		}
	}
	if len(byKey) == 0 {
		return covered
	}
	match := func(i int, exact bool) {
		digits := words(s.lines[i])
		if len(digits) == 0 {
			return
		}
		slices.Sort(digits)
		candidates := byWord[digits[0]]
		for _, w := range digits[1:] {
			if c := byWord[w]; len(c) < len(candidates) {
				candidates = c
			}
		}
		letters := letterWords(s.lines[i])
		for _, k := range candidates {
			if s.rowChecks++; s.rowChecks > maxRowChecks {
				return
			}
			if k.places == linePlaces[i] && k.covers(digits, letters, exact) {
				k.left--
				covered[i] = true
				return
			}
		}
	}
	for _, exact := range []bool{true, false} {
		for i := range s.info {
			if s.info[i].counts() && !covered[i] {
				match(i, exact)
			}
		}
	}
	return covered
}

// overlaps reports whether the rows of a table, read from these lines, repeat
// rows of the markdown tables: one with several numbers is covered, or, where
// rows have a single number (a coincidence is likely), half of the rows are.
func (s *scanner) overlaps(lines []int, covered []bool) bool {
	single := 0
	for _, i := range lines {
		if !covered[i] {
			continue
		}
		if len(digitWords(s.lines[i])) > 1 {
			return true
		}
		single++
	}
	return single*2 >= len(lines)
}
