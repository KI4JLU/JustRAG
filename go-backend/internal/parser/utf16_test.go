package parser

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeUTF16(order binary.AppendByteOrder, s string) string {
	out := order.AppendUint16(nil, 0xFEFF)
	for _, u := range utf16.Encode([]rune(s)) {
		out = order.AppendUint16(out, u)
	}
	return string(out)
}

// Windows tools (Notepad "Unicode", PowerShell 5 redirection) write UTF-16
// with a byte order mark. It is decoded, not rejected as binary.
func TestTextParserUTF16(t *testing.T) {
	t.Parallel()
	// The pair's first half is the last unit inside the sniff window.
	split := strings.Repeat("a", binarySniffLen/2-2) + "😀 Ende"
	cases := []struct {
		name, content, want string
		wantErr             error
	}{
		{"little endian", encodeUTF16(binary.LittleEndian, "Grüße 😀\r\n"), "Grüße 😀\r\n", nil},
		{"big endian", encodeUTF16(binary.BigEndian, "Grüße"), "Grüße", nil},
		{"no NUL bytes", encodeUTF16(binary.LittleEndian, "漢字"), "漢字", nil},
		{"pair across the sniff limit", encodeUTF16(binary.LittleEndian, split), split, nil},
		{"odd last byte", encodeUTF16(binary.LittleEndian, "ab") + "x", "ab", nil},
		{"utf-32", "\xff\xfe\x00\x00a\x00\x00\x00", "", ErrBinaryContent},
		{"binary after the mark", "\xff\xfea\x00\x00\xd8b\x00", "", ErrBinaryContent},
		{"no mark", "a\x00b\x00", "", ErrBinaryContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "a.txt")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			res, err := (&TextParser{}).Parse(context.Background(), ParseContext{FilePath: path})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && res.Text != tc.want {
				t.Fatalf("text = %q, want %q", res.Text, tc.want)
			}
		})
	}
}
