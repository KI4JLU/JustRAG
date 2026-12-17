package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFit(t *testing.T) {
	t.Parallel()
	s := strings.Repeat("a\"\\\n\t<>&äö€😀\x01 ", 20)
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if n := JSONSize(s); n != len(raw)-2 {
		t.Fatalf("JSONSize = %d, json.Marshal writes %d", n, len(raw)-2)
	}
	for max := 0; max <= JSONSize(s); max++ {
		head, tail := FitHead(s, max), FitTail(s, max)
		if !strings.HasPrefix(s, head) || !strings.HasSuffix(s, tail) {
			t.Fatalf("max %d: not a beginning or an end", max)
		}
		for _, got := range []string{head, tail} {
			// The widest character is 6 bytes, so at most 5 stay unused.
			if n := JSONSize(got); n > max || n < max-5 || !utf8.ValidString(got) {
				t.Fatalf("max %d: size %d, valid %v", max, n, utf8.ValidString(got))
			}
		}
	}
	if FitHead(s, JSONSize(s)) != s || FitTail(s, JSONSize(s)) != s {
		t.Fatal("a text that fits was cut")
	}
	if FitHead(s, -1) != "" || FitTail(s, -1) != "" {
		t.Fatal("a negative limit leaves nothing")
	}
}
