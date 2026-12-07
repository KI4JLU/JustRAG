package parser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	zipHeader = "PK\x03\x04\x14\x00\x06\x00\x08\x00"
	oleHeader = "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1\x00\x00\x00\x00"
)

// A file only the catch-all parser claims is rejected when it is binary, and
// readable text of any type or encoding without NUL bytes stays accepted.
func TestDefaultFactoryRejectsBinaryKeepsText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file, content string
		wantErr             error
	}{
		{"visio", "plan.vsdx", zipHeader + "rest", ErrBinaryContent},
		{"outlook", "mail.msg", oleHeader + "rest", ErrBinaryContent},
		{"latin-1", "notiz.txt", "Gr\xfc\xdfe aus Gie\xdfen", nil},
		{"sql", "query.sql", "SELECT 1;", nil},
		{"no extension", "README", "Read me", nil},
		{"empty", "empty.txt", "", nil},
		{"late NUL", "late.log", strings.Repeat("a", 8000) + "\x00b", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tc.file)
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			p := DefaultFactory(nil).GetParser("application/octet-stream", tc.file)
			res, err := p.Parse(context.Background(), ParseContext{FilePath: path, FileName: tc.file})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && res.Text != tc.content {
				t.Fatalf("text = %q, want the file content", res.Text)
			}
		})
	}
}

func TestIsUnsupportedBinary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, mime, file, content string
		want                      bool
	}{
		{"visio", "application/vnd.ms-visio.drawing", "plan.vsdx", zipHeader, true},
		{"png", "image/png", "bild.png", "\x89PNG\x00", false},
		{"readable unknown type", "application/xml", "a.xml", "<a/>", false},
		// The title is free text: the parser is found by MIME type.
		{"pdf titled with a dot", "application/pdf", "Bericht 1.2", "%PDF-1.4\x00", false},
		{"utf-16 tsv", "application/octet-stream", "data.tsv", "a\x00\t\x00b\x00", false},
		// Like an upload: accepted here, the processor records the failure.
		{"no extension", "application/octet-stream", "blob", "\x00", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsUnsupportedBinary(tc.mime, tc.file, []byte(tc.content)); got != tc.want {
				t.Errorf("IsUnsupportedBinary = %v, want %v", got, tc.want)
			}
		})
	}
}
