package files

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

const (
	// textPreviewTimeout bounds one extraction on the request path.
	textPreviewTimeout = 30 * time.Second
	// textPreviewConcurrency caps concurrent extractions per process; a
	// waiting request gives up with its own context.
	textPreviewConcurrency = 3
	// textPreviewMaxBytes is the largest stored file Text extracts. Office
	// archives past it are far beyond anything a preview can show.
	textPreviewMaxBytes int64 = 100 << 20
)

// textPreviewMaxExpanded bounds what a zip-based document (DOCX, PPTX, ODT,
// EPUB) expands to. The built-in parsers read whole entries into memory, so
// a small archive of huge XML would otherwise reach the web pod's memory;
// archive/zip refuses an entry that inflates past its declared size, so
// checking the declared sizes bounds the real ones. A var so a test can
// lower it.
var textPreviewMaxExpanded uint64 = 256 << 20

// textPreviewParsers are the formats a browser cannot render that the
// built-in parsers turn into text cheaply (zip + XML, or TeX markup): no OCR,
// no speech-to-text, no Docling sidecar, so the request path stays bounded.
// PDFs, spreadsheets, images, audio and plain text are previewed from the
// file itself and are not served here.
var textPreviewParsers = []parser.Parser{
	&parser.DocxParser{},
	&parser.PptxParser{},
	&parser.OdtParser{},
	&parser.EpubParser{},
	&parser.TexParser{},
}

// libraryTextParsers are textPreviewParsers plus spreadsheets, for library
// files and chat attachments: a KB spreadsheet is previewed from its tabular
// tables, but a library file outside every topic, and a chat attachment, has
// none, so its preview is the parsed sheet (the markdown the ingest renders).
var libraryTextParsers = append(append([]parser.Parser{}, textPreviewParsers...), &parser.SpreadsheetParser{})

// textPreviewMaxText caps the text a library preview answers with (the KB
// route answers in full, as before). A document extraction stays far below
// it; a large spreadsheet renders past it, and the rest is cut
// (truncated: true).
const textPreviewMaxText = 1 << 20

// textPreviewMaxSheetBytes is the largest stored spreadsheet a library
// preview parses. The sheet profiler and renderer hold rows in memory and do
// not watch the request's deadline, so a sheet's work is bounded by its size
// instead; a larger one is 413 (download it).
var textPreviewMaxSheetBytes int64 = 5 << 20

var textPreviewSlots = make(chan struct{}, textPreviewConcurrency)

// textPreviewParser returns the parser Text uses for a stored file, or nil
// when the format is not one it extracts.
func textPreviewParser(parsers []parser.Parser, mimeType, name string) parser.Parser {
	lower := strings.ToLower(name)
	for _, p := range parsers {
		if p.CanParse(mimeType, lower) {
			return p
		}
	}
	return nil
}

// textPreviewResponse is the body of GET /api/files/{id}/text.
type textPreviewResponse struct {
	Text     string `json:"text"`
	Markdown bool   `json:"markdown"`
	// Truncated: the text was cut at textPreviewMaxText; omitted otherwise.
	Truncated bool `json:"truncated,omitempty"`
}

// Text handles GET /api/files/{id}/text: the text a document source's
// preview shows (Word, PowerPoint, ODT, EPUB, TeX), extracted on demand with
// the built-in parsers. Same gate as Preview (previewSources). It is the
// extraction the built-in parsers produce, not necessarily the ingested text
// (a Docling ingest reads layout the built-in parsers do not). Nothing is
// cached: these formats parse in well under a second.
func (h *Handler) Text(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if auth.UserFromContext(ctx) == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "Authentication required")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid file ID")
		return
	}
	file, ok := h.readableFile(w, r, id.String(), kbaccess.CapPreviewSources)
	if !ok {
		return
	}
	h.writeTextPreview(w, r, file, textPreviewParsers, false)
}

// LibraryText handles GET /api/library/files/{id}/text: Text for the
// caller's own library file (the Dateien preview), owner-only like the
// library download. A chat attachment is a user file too and reads the same
// way.
func (h *Handler) LibraryText(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusUnauthorized, "Authentication required")
		return
	}
	if h.library == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "Invalid file ID")
		return
	}
	uf, err := h.library.Get(ctx, user.ID, id.String())
	if errors.Is(err, userfiles.ErrNotFound) {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File not found")
		return
	}
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("library text: get: %w", err))
		return
	}
	if uf.StoragePath == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotFound, "File has no storage path")
		return
	}
	path := uf.StoragePath
	h.writeTextPreview(w, r, &FileInfo{ID: uf.ID, Name: uf.Name, Type: uf.Mime, StoragePath: &path}, libraryTextParsers, true)
}

// writeTextPreview extracts file's text and writes the textPreviewResponse
// or the refusal, with the first of parsers that takes the file; capText
// cuts the text at textPreviewMaxText. Shared by Text and LibraryText.
func (h *Handler) writeTextPreview(w http.ResponseWriter, r *http.Request, file *FileInfo, parsers []parser.Parser, capText bool) {
	ctx := r.Context()
	p := textPreviewParser(parsers, file.Type, file.Name)
	if p == nil {
		previewError(http.StatusUnsupportedMediaType, uploadcheck.CodeUnsupportedFileType,
			"No text preview for this file type").Write(ctx, w)
		return
	}

	// Waiting for a slot counts against the same deadline as the extraction.
	wait := time.NewTimer(textPreviewTimeout)
	defer wait.Stop()
	select {
	case textPreviewSlots <- struct{}{}:
	case <-ctx.Done():
		return
	case <-wait.C:
		previewError(http.StatusUnprocessableEntity, uploadcheck.CodeParseTimeout,
			"Reading the file took too long").Write(ctx, w)
		return
	}
	// The built-in parsers do not watch a context, so the extraction runs in
	// its own goroutine and the request answers at the deadline. The slot is
	// held until the extraction really ends, so a run past the deadline still
	// counts against the concurrency cap; its work is bounded by
	// textPreviewMaxBytes and textPreviewMaxExpanded.
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), textPreviewTimeout)
	defer cancel()
	type outcome struct {
		res *parser.ParseResult
		err error
	}
	done := make(chan outcome, 1)
	safego.Go(func() {
		defer func() { <-textPreviewSlots }()
		// A panicking parser (recovered by safego) still answers, as a failure.
		o := outcome{err: errors.New("text preview: extraction aborted")}
		defer func() { done <- o }()
		o.res, o.err = h.extractPreviewText(pctx, p, file)
	})

	var res *parser.ParseResult
	var err error
	select {
	case o := <-done:
		res, err = o.res, o.err
	case <-pctx.Done():
		err = pctx.Err()
	case <-ctx.Done():
		return
	}
	var tooLarge *uploadcheck.Error
	switch {
	case errors.As(err, &tooLarge):
		tooLarge.Write(ctx, w)
		return
	case errors.Is(pctx.Err(), context.DeadlineExceeded):
		// Also a parse that finished just after the deadline: the answer is the timeout.
		logctx.From(ctx).Warn("files: text preview timed out", "file_id", file.ID, "timeout", textPreviewTimeout)
		previewError(http.StatusUnprocessableEntity, uploadcheck.CodeParseTimeout,
			"Reading the file took too long").Write(ctx, w)
		return
	case err != nil:
		logctx.From(ctx).Warn("files: text preview failed", "file_id", file.ID, "error", err)
		previewError(http.StatusUnprocessableEntity, uploadcheck.CodeFileUnreadable,
			"The file could not be read").Write(ctx, w)
		return
	}

	text, truncated := previewText(res), false
	if capText {
		text, truncated = capPreviewText(text)
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, textPreviewResponse{
		Text:      text,
		Markdown:  res.IsMarkdown,
		Truncated: truncated,
	})
}

// previewError is a Text refusal in the shared {"error", "code"} shape the
// web client maps to a localized message (uploadcheck.Code*).
func previewError(status int, code, msg string) *uploadcheck.Error {
	return &uploadcheck.Error{Status: status, Code: code, Message: msg}
}

// extractPreviewText copies the stored blob to a temp file (the parsers read
// a path) and parses it. A blob past textPreviewMaxBytes is a 413
// *uploadcheck.Error.
func (h *Handler) extractPreviewText(ctx context.Context, p parser.Parser, file *FileInfo) (*parser.ParseResult, error) {
	rc, err := h.storage.ReadFileStream(ctx, *file.StoragePath)
	if err != nil {
		return nil, fmt.Errorf("read blob: %w", err)
	}
	defer rc.Close()

	tmp, err := os.CreateTemp("", "preview-*"+filepath.Ext(file.Name))
	if err != nil {
		return nil, fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())
	limit := textPreviewMaxBytes
	if _, sheet := p.(*parser.SpreadsheetParser); sheet {
		limit = textPreviewMaxSheetBytes
	}
	n, err := io.Copy(tmp, io.LimitReader(rc, limit+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("copy blob: %w", err)
	}
	if n > limit {
		return nil, &uploadcheck.Error{
			Status: http.StatusRequestEntityTooLarge, Code: uploadcheck.CodeFileTooLarge,
			Message: "File too large for a preview", LimitBytes: limit,
		}
	}

	if isZipDocument(p, file.Name) {
		expanded, err := zipExpandedSize(tmp.Name())
		if err != nil {
			return nil, fmt.Errorf("read archive: %w", err)
		}
		if expanded > textPreviewMaxExpanded {
			return nil, &uploadcheck.Error{
				Status: http.StatusRequestEntityTooLarge, Code: uploadcheck.CodeFileTooLarge,
				Message: "File too large for a preview", LimitBytes: int64(textPreviewMaxExpanded),
			}
		}
	}

	res, err := p.Parse(ctx, parser.ParseContext{
		FilePath: tmp.Name(),
		FileName: file.Name,
		MimeType: file.Type,
		FileSize: n,
	})
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", p.Name(), err)
	}
	if res == nil {
		return nil, fmt.Errorf("parse %s: no result", p.Name())
	}
	return res, nil
}

// isZipDocument reports whether p reads a zip archive (every preview format but TeX).
func isZipDocument(p parser.Parser, name string) bool {
	switch p.(type) {
	case *parser.TexParser:
		return false
	case *parser.SpreadsheetParser:
		// XLSX and ODS are zip archives; CSV and the old binary XLS are not.
		ext := strings.ToLower(filepath.Ext(name))
		return ext == ".xlsx" || ext == ".ods"
	}
	return true
}

// capPreviewText cuts text at textPreviewMaxText bytes, on a UTF-8 boundary.
func capPreviewText(text string) (string, bool) {
	if len(text) <= textPreviewMaxText {
		return text, false
	}
	cut := textPreviewMaxText
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}

// zipExpandedSize is the sum of the archive's declared uncompressed sizes.
func zipExpandedSize(path string) (uint64, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
	}
	return total, nil
}

// previewText is a result's full text; a parser that fills only Pages has
// them joined in order.
func previewText(res *parser.ParseResult) string {
	if res.Text != "" || len(res.Pages) == 0 {
		return res.Text
	}
	parts := make([]string, 0, len(res.Pages))
	for _, pg := range res.Pages {
		parts = append(parts, pg.Text)
	}
	return strings.Join(parts, "\n\n")
}
