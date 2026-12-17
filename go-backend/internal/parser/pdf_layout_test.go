package parser

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakePDFToText puts a shell script named pdftotext first in PATH; the tests
// must pass where poppler-utils is not installed.
func fakePDFToText(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pdftotext"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPDFLayoutTextKeepsLines(t *testing.T) {
	fakePDFToText(t, `printf '   Titel\n\n01.01.2025   Miete   19.777,97\n\f  Seite 2\n\f'`)
	got, err := PDFLayoutText(context.Background(), "x.pdf")
	if want := "   Titel\n\n01.01.2025   Miete   19.777,97\n\n  Seite 2\n\n"; err != nil || got != want {
		t.Errorf("got %q, %v\nwant %q", got, err, want)
	}
}

func TestPDFLayoutTextNeverPartial(t *testing.T) {
	for name, script := range map[string]string{
		"pages": `i=0; while [ $i -le 500 ]; do printf 'x\n\f'; i=$((i+1)); done`,
		"size":  `head -c 5000001 /dev/zero | tr '\0' 'x'`,
	} {
		t.Run(name, func(t *testing.T) {
			fakePDFToText(t, script)
			if got, err := PDFLayoutText(context.Background(), "x.pdf"); !errors.Is(err, ErrLayoutTextTooLong) || got != "" {
				t.Errorf("%d bytes, %v", len(got), err)
			}
		})
	}
}

func TestPDFLayoutTextScanIsEmpty(t *testing.T) {
	fakePDFToText(t, `printf '\n\f\f'`)
	if got, err := PDFLayoutText(context.Background(), "x.pdf"); err != nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestPDFLayoutTextFailures(t *testing.T) {
	fakePDFToText(t, `printf 'half a page'; exit 1`)
	if got, err := PDFLayoutText(context.Background(), "x.pdf"); err == nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := PDFLayoutText(context.Background(), "x.pdf"); err == nil {
		t.Error("no pdftotext: want an error")
	}
}

func TestPDFLayoutTextStopsWithContext(t *testing.T) {
	fakePDFToText(t, `exec sleep 30`)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := PDFLayoutText(ctx, "x.pdf"); err == nil || time.Since(start) > 10*time.Second {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
}

// With the real tool: the eval statement that the live failure came from.
func TestPDFLayoutTextRealFile(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	got, err := PDFLayoutText(context.Background(), "../../../eval/fixtures/docs-check/statements/stmt_02.pdf")
	if err != nil || !strings.Contains(got, "\n01.01.2025 ") || !strings.Contains(got, "3.243,47\n") {
		t.Errorf("%v:\n%s", err, got)
	}
}
