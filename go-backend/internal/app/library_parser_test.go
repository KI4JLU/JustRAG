package app

import (
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/parser/docling"
)

// Chat attachments and library chat read files through this factory: with
// Docling on, a PDF (an invoice with a line-item table) must go to Docling,
// time-boxed so the built-in fallback still fits the request-path parse.
func TestLibraryParserFactory_DoclingForPDF(t *testing.T) {
	dc := docling.NewClient("http://docling.invalid", time.Second)
	p := libraryParserFactory(dc).GetParser("application/pdf", "rechnung.pdf")
	fb, ok := p.(*docling.FallbackParser)
	if !ok {
		t.Fatalf("pdf parser = %T (%s), want the Docling fallback parser", p, p.Name())
	}
	if fb.PrimaryTimeout != chat.LibraryDoclingTimeout {
		t.Fatalf("PrimaryTimeout = %v, want %v", fb.PrimaryTimeout, chat.LibraryDoclingTimeout)
	}
}

func TestLibraryParserFactory_BuiltinWithoutDocling(t *testing.T) {
	p := libraryParserFactory(nil).GetParser("application/pdf", "rechnung.pdf")
	if _, ok := p.(*docling.FallbackParser); ok || p == nil {
		t.Fatalf("pdf parser = %T, want the built-in parser", p)
	}
}
