package app

import (
	"time"

	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/parser/docling"
)

// doclingFrontParsers returns the Docling-backed parsers that go in front of
// the built-in ones, each falling back to its built-in parser: PDF, DOCX and
// PPTX, plus standalone images when captioning is on (without it Docling adds
// nothing over the Tesseract-only ImageParser). primaryTimeout bounds each
// Docling attempt (0 = the caller's context only). The worker's ingest and
// the server's library text (library chat, chat attachments) share this list.
func doclingFrontParsers(dc *docling.Client, primaryTimeout time.Duration) []parser.Parser {
	if dc == nil {
		return nil
	}
	front := []parser.Parser{
		&docling.FallbackParser{
			Primary:        &docling.DoclingPDFParser{Client: dc},
			Fallback:       &parser.PDFParser{},
			PrimaryTimeout: primaryTimeout,
		},
		&docling.FallbackParser{
			Primary:        &docling.DoclingDocxParser{Client: dc},
			Fallback:       &parser.DocxParser{},
			PrimaryTimeout: primaryTimeout,
		},
		&docling.FallbackParser{
			Primary:        &docling.DoclingPptxParser{Client: dc},
			Fallback:       &parser.PptxParser{},
			PrimaryTimeout: primaryTimeout,
		},
	}
	if dc.Options.PictureDescription {
		front = append(front, &docling.FallbackParser{
			Primary:        &docling.DoclingImageParser{Client: dc},
			Fallback:       &parser.ImageParser{},
			PrimaryTimeout: primaryTimeout,
		})
	}
	return front
}
