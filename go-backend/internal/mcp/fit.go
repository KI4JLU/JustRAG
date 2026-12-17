package mcp

import "unicode/utf8"

// A tool result reaches the model as JSON, so a size limit on it counts the
// encoded bytes: a line break is two bytes there and "<" is six.

// runeJSONSize is the size of r (width bytes long in the string) as
// json.Marshal writes it.
func runeJSONSize(r rune, width int) int {
	switch {
	case r == '"', r == '\\', r == '\n', r == '\r', r == '\t':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == ' ', r == ' ', r == utf8.RuneError:
		return 6
	}
	return width
}

// JSONSize returns the size of s inside a JSON string, quotes not included.
// It may count a few rare characters higher than json.Marshal writes them.
func JSONSize(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		n += runeJSONSize(r, w)
		i += w
	}
	return n
}

// FitHead returns the longest beginning of s whose JSONSize is at most max.
// It never splits a character.
func FitHead(s string, max int) string {
	n := 0
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if n += runeJSONSize(r, w); n > max {
			return s[:i]
		}
		i += w
	}
	return s
}

// FitTail is FitHead for the end of s.
func FitTail(s string, max int) string {
	n := 0
	for i := len(s); i > 0; {
		r, w := utf8.DecodeLastRuneInString(s[:i])
		if n += runeJSONSize(r, w); n > max {
			return s[i:]
		}
		i -= w
	}
	return s
}
