package gitrepo

import (
	"bytes"
)

// StripHTMLComments removes HTML comments (<!-- … -->) from Markdown, so
// maintainer notes in a Git source's articles never reach the chunks or the
// stored text. Everything else stays byte for byte.
//
// It follows CommonMark where it matters for notes:
//   - YAML front matter at the top, fenced code blocks (also inside block
//     quotes), inline code spans (also across lines of a paragraph) and
//     backslash-escaped characters are content and stay.
//   - A comment that opens a line (up to three spaces of indent) is an HTML
//     block: it runs to the first `-->`, to the end of the document when
//     there is none — a renderer hides that text too.
//   - A comment inside a line is removed when it closes within its
//     paragraph; an opener that never closes there is literal text.
//
// A line that held nothing but a comment is dropped whole, and whitespace
// left in front of a comment that ended the line is trimmed. Indented (four
// space) code blocks are not recognised: a comment there is removed.
//
// src is returned unchanged (same slice) when it contains no `<!--`.
func StripHTMLComments(src []byte) []byte {
	if !bytes.Contains(src, []byte("<!--")) {
		return src
	}
	s := &stripper{src: src, out: make([]byte, 0, len(src))}
	s.run()
	return s.out
}

type stripper struct {
	src   []byte
	out   []byte
	i     int
	fence fenceState

	// Per-paragraph memo: parEnd is where the current paragraph ends; the
	// flags record searches that already failed up to parEnd, so a later
	// identical search is skipped (keeps pathological input linear).
	parEnd        int
	noClose       bool
	noTickCloseOf map[int]bool
}

func (s *stripper) run() {
	s.frontMatter()
	atLineStart := true
	for s.i < len(s.src) {
		if atLineStart {
			atLineStart = s.lineStart()
			continue
		}
		if s.i >= s.parEnd {
			// A block comment can end past the cached paragraph.
			s.newParagraph()
		}
		c := s.src[s.i]
		switch {
		case c == '\n':
			s.copyTo(s.i + 1)
			atLineStart = true
		case c == '\\' && s.i+1 < len(s.src) && s.src[s.i+1] != '\n':
			s.copyTo(s.i + 2)
		case c == '`':
			s.codeSpan()
		case bytes.HasPrefix(s.src[s.i:], []byte("<!--")):
			atLineStart = s.inlineComment()
		default:
			s.copyTo(s.i + 1)
		}
	}
}

// frontMatter copies a leading YAML front-matter block verbatim.
func (s *stripper) frontMatter() {
	first, rest := cutLine(s.src)
	if string(bytes.TrimRight(first, "\r\n")) != "---" {
		return
	}
	pos := len(first)
	for len(rest) > 0 {
		line, next := cutLine(rest)
		pos += len(line)
		if t := string(bytes.TrimRight(line, " \t\r\n")); t == "---" || t == "..." {
			s.copyTo(pos)
			return
		}
		rest = next
	}
	// No closing delimiter: not front matter.
}

// lineStart handles the block constructs a line can open: fenced code and a
// comment HTML block. It reports whether the scanner is still at a line
// start (a whole line or block was consumed).
func (s *stripper) lineStart() bool {
	line, _ := cutLine(s.src[s.i:])
	end := s.i + len(line)
	body := bytes.TrimRight(line, "\r\n")
	if s.fence.open && s.fence.quoteEnded(body) {
		// A fence inside a block quote ends with the quote; this line is
		// no longer code.
		s.fence = fenceState{}
	}
	if s.fence.open {
		s.fence.closeOn(body)
		s.copyTo(end)
		return true
	}
	if s.fence.openOn(body) {
		s.copyTo(end)
		return true
	}
	if s.i >= s.parEnd {
		s.newParagraph()
	}
	indent := 0
	for indent < 3 && indent < len(body) && body[indent] == ' ' {
		indent++
	}
	if bytes.HasPrefix(body[indent:], []byte("<!--")) {
		start := s.i + indent
		end := commentEnd(s.src, start, len(s.src))
		if end < 0 {
			end = len(s.src) // an unclosed HTML block runs to the end
		}
		s.removeComment(start, end)
		return s.i == len(s.src) || s.src[s.i-1] == '\n'
	}
	return false
}

// inlineComment removes a comment inside a line when it closes within the
// paragraph; otherwise the opener is literal. Reports a line start.
func (s *stripper) inlineComment() bool {
	if s.noClose {
		s.copyTo(s.i + 4)
		return false
	}
	end := commentEnd(s.src, s.i, s.parEnd)
	if end < 0 {
		s.noClose = true
		s.copyTo(s.i + 4)
		return false
	}
	s.removeComment(s.i, end)
	return s.src[s.i-1] == '\n'
}

// codeSpan copies a code span through its closing backtick run (a run of
// the same length within the paragraph); an unmatched run is literal.
func (s *stripper) codeSpan() {
	n := backtickRun(s.src, s.i)
	open := s.i + n
	if !s.noTickCloseOf[n] {
		for j := open; j < s.parEnd; {
			if s.src[j] != '`' {
				j++
				continue
			}
			m := backtickRun(s.src, j)
			if m == n {
				s.copyTo(j + m)
				return
			}
			j += m
		}
		s.noTickCloseOf[n] = true
	}
	s.copyTo(open)
}

// removeComment drops src[start:end] (the scanner sits at start). When the
// comment ends its line, whitespace before it goes too, and a line left
// empty is dropped with its line ending.
func (s *stripper) removeComment(start, end int) {
	indentFrom := s.i
	if s.i < start {
		// Leading indent of a block comment: copied only if text follows.
		s.i = start
	}
	j := end
	for j < len(s.src) && (s.src[j] == ' ' || s.src[j] == '\t') {
		j++
	}
	eol := 0
	switch {
	case j == len(s.src):
	case s.src[j] == '\n':
		eol = 1
	case s.src[j] == '\r' && j+1 < len(s.src) && s.src[j+1] == '\n':
		eol = 2
	default:
		// Text follows on the same line: keep everything around.
		s.out = append(s.out, s.src[indentFrom:start]...)
		s.i = end
		return
	}
	lineStart := bytes.LastIndexByte(s.out, '\n') + 1
	if len(bytes.Trim(s.out[lineStart:], " \t")) == 0 {
		s.out = s.out[:lineStart]
		s.i = j + eol
		return
	}
	s.out = bytes.TrimRight(s.out, " \t")
	s.i = j
}

// newParagraph starts a paragraph at the scanner: it ends at the next blank
// line or fence opener (which interrupts a paragraph), or the end of the
// document.
func (s *stripper) newParagraph() {
	s.parEnd = len(s.src)
	if s.i == 0 || s.src[s.i-1] == '\n' {
		if line, _ := cutLine(s.src[s.i:]); isATXHeading(line) {
			s.parEnd = s.i + len(line) // a heading is one line
			s.noClose = false
			s.noTickCloseOf = map[int]bool{}
			return
		}
	}
	for p := s.i; p < len(s.src); {
		line, _ := cutLine(s.src[p:])
		if p > s.i && (len(bytes.TrimSpace(line)) == 0 || interruptsParagraph(line)) {
			s.parEnd = p
			break
		}
		p += len(line)
	}
	s.noClose = false
	s.noTickCloseOf = map[int]bool{}
}

func (s *stripper) copyTo(end int) {
	s.out = append(s.out, s.src[s.i:end]...)
	s.i = end
}

// commentEnd returns the index just past the comment opening at start, or -1
// when it does not close before limit. "<!-->" and "<!--->" are complete (empty)
// comments in CommonMark.
func commentEnd(src []byte, start, limit int) int {
	if limit < start+4 {
		return -1
	}
	rest := src[start+4 : limit]
	switch {
	case bytes.HasPrefix(rest, []byte(">")):
		return start + 5
	case bytes.HasPrefix(rest, []byte("->")):
		return start + 6
	}
	if k := bytes.Index(rest, []byte("-->")); k >= 0 {
		return start + 4 + k + 3
	}
	return -1
}

// cutLine splits off the first line including its "\n".
func cutLine(b []byte) (line, rest []byte) {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i+1], b[i+1:]
	}
	return b, nil
}

// unquote strips block-quote markers ("> ", up to three spaces before each)
// so fences inside a quote are seen, and returns how many it stripped.
func unquote(body []byte) (depth int, rest []byte) {
	for {
		t := body
		for k := 0; k < 3 && len(t) > 0 && t[0] == ' '; k++ {
			t = t[1:]
		}
		if len(t) == 0 || t[0] != '>' {
			return depth, body
		}
		body = bytes.TrimPrefix(t[1:], []byte(" "))
		depth++
	}
}

// backtickRun is the length of the backtick run starting at i.
func backtickRun(b []byte, i int) int {
	n := 0
	for i+n < len(b) && b[i+n] == '`' {
		n++
	}
	return n
}

// fenceState tracks a fenced code block (``` or ~~~, CommonMark rules: up to
// three spaces of indent, a run of at least three, closed by a run of the
// same character at least as long with nothing after it).
type fenceState struct {
	open   bool
	char   byte
	size   int
	quote  int // block-quote depth the fence opened at; it closes only there
	indent int // column of a fence that opened a list item, else 0; its closing run is indented up to there
}

// fenceRun returns the fence character and run length a line starts with
// (0 when it starts none) and the rest of the line after the run.
func fenceRun(body []byte) (char byte, size int, rest []byte) {
	indent := 0
	for indent < len(body) && indent < 4 && body[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent >= len(body) {
		return 0, 0, nil
	}
	c := body[indent]
	if c != '`' && c != '~' {
		return 0, 0, nil
	}
	n := 0
	for indent+n < len(body) && body[indent+n] == c {
		n++
	}
	if n < 3 {
		return 0, 0, nil
	}
	return c, n, body[indent+n:]
}

// interruptsParagraph reports whether a line starts a block that ends the
// paragraph before it without a blank line: a fence, an ATX heading, a list
// item or a comment HTML block.
func interruptsParagraph(line []byte) bool {
	body := bytes.TrimRight(line, "\r\n")
	var f fenceState
	if f.openOn(body) || isATXHeading(body) {
		return true
	}
	_, t := unquote(body)
	t = trimIndent(t)
	if bytes.HasPrefix(t, []byte("<!--")) {
		return true
	}
	_, ok := cutListMarker(t)
	return ok
}

// isATXHeading reports whether a line is a `#` heading.
func isATXHeading(line []byte) bool {
	_, t := unquote(bytes.TrimRight(line, "\r\n"))
	t = trimIndent(t)
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	return n >= 1 && n <= 6 && (n == len(t) || t[n] == ' ' || t[n] == '\t')
}

// trimIndent drops up to three leading spaces.
func trimIndent(t []byte) []byte {
	for k := 0; k < 3 && len(t) > 0 && t[0] == ' '; k++ {
		t = t[1:]
	}
	return t
}

// columns is the width of b with tabs advancing to the next multiple of four.
func columns(b []byte) int {
	col := 0
	for _, c := range b {
		if c == '\t' {
			col += 4 - col%4
		} else {
			col++
		}
	}
	return col
}

// cutIndent drops leading spaces and tabs of t up to column width.
func cutIndent(t []byte, width int) []byte {
	i := 0
	for i < len(t) && (t[i] == ' ' || t[i] == '\t') && columns(t[:i+1]) <= width {
		i++
	}
	return t[i:]
}

// cutListMarker strips a list marker ("- ", "* ", "+ ", "1. ", "1) ") from
// the start of t.
func cutListMarker(t []byte) ([]byte, bool) {
	if len(t) >= 2 && (t[0] == '-' || t[0] == '*' || t[0] == '+') && (t[1] == ' ' || t[1] == '\t') {
		return t[2:], true
	}
	n := 0
	for n < len(t) && n < 9 && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	if n > 0 && n+1 < len(t) && (t[n] == '.' || t[n] == ')') && (t[n+1] == ' ' || t[n+1] == '\t') {
		return t[n+2:], true
	}
	return t, false
}

func (f *fenceState) openOn(line []byte) bool {
	depth, body := unquote(line)
	// A fence can open a list item ("- ```html").
	indent := 0
	if rest, ok := cutListMarker(trimIndent(body)); ok {
		indent = columns(body[:len(body)-len(bytes.TrimLeft(rest, " \t"))])
		body = rest
	}
	c, n, info := fenceRun(body)
	if n == 0 {
		return false
	}
	if c == '`' && bytes.IndexByte(info, '`') >= 0 {
		return false // a backtick fence's info string may not hold a backtick
	}
	*f = fenceState{open: true, char: c, size: n, quote: depth, indent: indent}
	return true
}

// quoteEnded reports whether line leaves the block quote the fence opened
// in, which ends the fence too.
func (f *fenceState) quoteEnded(line []byte) bool {
	if f.quote == 0 {
		return false
	}
	depth, _ := unquote(line)
	return depth < f.quote
}

func (f *fenceState) closeOn(line []byte) {
	depth, body := unquote(line)
	if depth != f.quote {
		return
	}
	// Inside a list item the closing run sits at the item's indent, which
	// can be past the three spaces a fence may have on its own.
	c, n, rest := fenceRun(cutIndent(body, f.indent))
	if n >= f.size && c == f.char && len(bytes.TrimSpace(rest)) == 0 {
		*f = fenceState{}
	}
}
