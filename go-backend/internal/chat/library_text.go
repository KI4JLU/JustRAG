package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/justrag/go-backend/internal/libfacts"
	"github.com/justrag/go-backend/internal/libpaths"
	"github.com/justrag/go-backend/internal/libscreen"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/userfiles"
)

// ErrUnsupportedType means no parser handles the library file's format,
// including a binary file only the catch-all text parser claims.
var ErrUnsupportedType = errors.New("library file type is not supported")

// ErrUnparseable means a parser handles the format but failed on the file's
// content (corrupt file, missing OCR binary). Storage, IO and context errors
// are never mapped to it. Like ErrUnsupportedType, callers must test with
// errors.Is and show a fixed user message; the cause is logged here, never
// carried in the error text.
var ErrUnparseable = errors.New("library file cannot be parsed")

// ErrLibraryParseTimeout means a server-side parse ran past
// libraryParseTimeout. Like ErrUnparseable it is a user-facing verdict.
var ErrLibraryParseTimeout = errors.New("library file parse timed out")

// ErrLibraryBusy means no parse slot freed within the admission wait. It is a
// parse timeout to its callers (errors.Is): the user sees "took too long" and
// may try again.
var ErrLibraryBusy = fmt.Errorf("%w: no parse slot free", ErrLibraryParseTimeout)

const (
	// libraryParseTimeout bounds one server-side parse (pdftotext, OCR
	// fallback, …) of one library file on the request path.
	libraryParseTimeout = 120 * time.Second
	// LibraryAdmissionWait bounds the wait for a parse slot on the request
	// path. The composer uploads every attached file at once, and the
	// upload's answer deadline (attachmentUploadWriteTimeout) counts the
	// wait, the parse and the reply.
	LibraryAdmissionWait = 45 * time.Second
	// LibraryDoclingTimeout bounds the Docling attempt inside one library
	// parse, so the built-in parser still has the rest of libraryParseTimeout
	// when the sidecar is slow or down.
	LibraryDoclingTimeout = 80 * time.Second
	// libraryParseConcurrency caps concurrent server-side library parses per
	// process (one LibraryTextSource is wired per process): OCR on a web pod
	// is CPU-heavy, and cache hits never take a slot.
	libraryParseConcurrency = 3
	// libraryCacheWriteTimeout bounds the chat-text cache write on its own,
	// detached budget so a parse that used its whole timeout still caches.
	libraryCacheWriteTimeout = 10 * time.Second
)

// LibraryTextSource resolves a library file to parsed text for library chat.
type LibraryTextSource struct {
	stor         storage.Storage
	factory      *parser.Factory
	sem          chan struct{}
	parseTimeout time.Duration
	// screen keeps library files' screening verdicts (Atlas#246): a file
	// read here without one is screened once. nil screens nothing.
	screen       libscreen.Store
	screenReader libscreen.SiteConfigReader
	// facts keeps library files' token and page counts (Atlas#244); a file
	// read here without them gets them recorded. nil records none.
	facts libfacts.Store
	// degraded holds fallback parses (Docling failed) for degradedReuseTTL:
	// they are not cached in storage, so Docling is tried again later, but
	// the send right after an upload must not wait for Docling twice.
	// admissionWait bounds the wait for a parse slot (0 = as long as ctx).
	admissionWait time.Duration
	degradedMu    sync.Mutex
	degraded      map[string]degradedEntry
	now           func() time.Time
}

const (
	// degradedReuseTTL is how long a fallback parse is reused per process.
	degradedReuseTTL = 10 * time.Minute
	// degradedReuseMax bounds the reused fallback parses per process.
	degradedReuseMax = 256
)

type degradedEntry struct {
	res     *parser.ParseResult
	expires time.Time
}

func (s *LibraryTextSource) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// recentDegraded returns the fallback parse of fileID kept by keepDegraded,
// if it has not expired.
func (s *LibraryTextSource) recentDegraded(fileID string) *parser.ParseResult {
	s.degradedMu.Lock()
	defer s.degradedMu.Unlock()
	e, ok := s.degraded[fileID]
	if !ok {
		return nil
	}
	if !s.clock().Before(e.expires) {
		delete(s.degraded, fileID)
		return nil
	}
	return e.res
}

// keepDegraded keeps a fallback parse for degradedReuseTTL. A full map drops
// its expired entries, then its oldest one.
func (s *LibraryTextSource) keepDegraded(fileID string, res *parser.ParseResult) {
	s.degradedMu.Lock()
	defer s.degradedMu.Unlock()
	now := s.clock()
	if s.degraded == nil {
		s.degraded = make(map[string]degradedEntry)
	}
	if len(s.degraded) >= degradedReuseMax {
		for id, e := range s.degraded {
			if !now.Before(e.expires) {
				delete(s.degraded, id)
			}
		}
		if len(s.degraded) >= degradedReuseMax {
			oldest, first := "", time.Time{}
			for id, e := range s.degraded {
				if oldest == "" || e.expires.Before(first) {
					oldest, first = id, e.expires
				}
			}
			delete(s.degraded, oldest)
		}
	}
	s.degraded[fileID] = degradedEntry{res: res, expires: now.Add(degradedReuseTTL)}
}

// SetFacts makes Text record a library file's token and page counts when it
// has none. The summary is written by topic ingest only: no model call on
// the chat path.
func (s *LibraryTextSource) SetFacts(store libfacts.Store) { s.facts = store }

// countSlots bounds the background token counts per process; a read that
// finds them busy skips counting (the next read counts).
var countSlots = make(chan struct{}, 2)

// ensureCounts records uf's token and page counts when it has none, in the
// background: counting a large file must not delay the chat turn (nor the
// library chat's cheap over-budget check). Spreadsheets are left out (their
// text is a generated render). Failures are logged.
func (s *LibraryTextSource) ensureCounts(ctx context.Context, uf *userfiles.UserFile, res *parser.ParseResult) {
	if s.facts == nil || uf.Tokens != nil || res == nil || res.Degraded {
		return
	}
	if (&parser.SpreadsheetParser{}).CanParse(uf.Mime, strings.ToLower(uf.Name)) {
		return
	}
	select {
	case countSlots <- struct{}{}:
	default:
		return
	}
	id, bctx := uf.ID, context.WithoutCancel(ctx)
	safego.Go(func() {
		defer func() { <-countSlots }()
		text := libfacts.Text(res)
		if strings.TrimSpace(text) == "" {
			return
		}
		cctx, cancel := context.WithTimeout(bctx, libraryCacheWriteTimeout)
		defer cancel()
		if err := s.facts.RecordCounts(cctx, id, CountTokensApprox(text), libfacts.Pages(res)); err != nil {
			logctx.From(bctx).Warn("library text: record counts failed", "user_file_id", id, "error", err)
		}
	})
}

// SetScreening makes Text screen each library file once for prompt
// injection, recording the verdict with the file (a flag, never a filter).
func (s *LibraryTextSource) SetScreening(store libscreen.Store, reader libscreen.SiteConfigReader) {
	s.screen, s.screenReader = store, reader
}

// ensureScreened records uf's verdict when it has none. Spreadsheets are left
// out, as at topic ingest: their text is a generated render of typed cells.
// Failures are logged: screening never blocks reading the file.
func (s *LibraryTextSource) ensureScreened(ctx context.Context, uf *userfiles.UserFile, res *parser.ParseResult) {
	// A degraded parse may miss text a complete one finds: it never becomes
	// the verdict. Spreadsheets are checked before the settings read, so a
	// sheet attached to a chat costs nothing per turn.
	if s.screen == nil || uf.InjectionScreened || res == nil || res.Degraded {
		return
	}
	if (&parser.SpreadsheetParser{}).CanParse(uf.Mime, strings.ToLower(uf.Name)) || !libscreen.Enabled(ctx, s.screenReader) {
		return
	}
	v, err := libscreen.Ensure(ctx, s.screen, s.screenReader, uf.ID, res.Text)
	if err != nil {
		logctx.From(ctx).Warn("library text: screening failed", "user_file_id", uf.ID, "error", err)
		return
	}
	uf.InjectionScreened, uf.InjectionFlag = v.Screened, v.Flag
	if v.Flag {
		uf.InjectionDetail = v.Detail
	}
}

// NewLibraryTextSource builds a source over the blob store and parser factory.
func NewLibraryTextSource(stor storage.Storage, factory *parser.Factory) *LibraryTextSource {
	return &LibraryTextSource{
		stor:          stor,
		factory:       factory,
		sem:           make(chan struct{}, libraryParseConcurrency),
		parseTimeout:  libraryParseTimeout,
		admissionWait: LibraryAdmissionWait,
	}
}

// Text returns the parsed text of uf (owner-scoping is the caller's job): the
// cached chat-text object if present, else the blob is parsed now (KbID ""
// selects the global AI provider), cached unless Degraded, and returned.
// Two concurrent misses may both parse and both write identical content.
// uf must already have been fetched owner-scoped by the caller.
//
// A parse waits for one of libraryParseConcurrency slots (the wait honours
// ctx), then runs DETACHED from ctx under libraryParseTimeout: a client that
// disconnects mid-parse no longer throws the work away, so a large scanned
// PDF becomes usable from the cache on the next turn. A parse past the
// timeout is ErrLibraryParseTimeout.
func (s *LibraryTextSource) Text(ctx context.Context, uf *userfiles.UserFile) (*parser.ParseResult, error) {
	if s == nil || s.stor == nil || s.factory == nil || uf == nil {
		return nil, ErrUnsupportedType
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("library text %s: %w", uf.ID, err)
	}
	p := s.factory.GetParser(uf.Mime, uf.Name)
	key := libpaths.ChatTextKey(uf.OwnerUserID, uf.ID)
	if ok, err := s.stor.FileExists(ctx, key); err == nil && ok {
		if raw, rerr := s.stor.ReadFile(ctx, key); rerr == nil {
			var cached parser.ParseResult
			if json.Unmarshal(raw, &cached) == nil && !parser.IsStaleBinaryText(p, &cached) {
				s.ensureScreened(ctx, uf, &cached)
				s.ensureCounts(ctx, uf, &cached)
				return &cached, nil
			}
		}
	}

	if p == nil {
		return nil, ErrUnsupportedType
	}
	if res := s.recentDegraded(uf.ID); res != nil {
		return res, nil
	}
	if s.sem != nil {
		var busy <-chan time.Time
		if s.admissionWait > 0 {
			t := time.NewTimer(s.admissionWait)
			defer t.Stop()
			busy = t.C
		}
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-busy:
			logctx.From(ctx).Warn("library text: no parse slot free", "user_file_id", uf.ID, "waited", s.admissionWait)
			return nil, ErrLibraryBusy
		case <-ctx.Done():
			return nil, fmt.Errorf("library text %s: %w", uf.ID, ctx.Err())
		}
	}
	timeout := s.parseTimeout
	if timeout <= 0 {
		timeout = libraryParseTimeout
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	res, err := s.parseBlob(pctx, p, uf)
	if err != nil {
		if errors.Is(pctx.Err(), context.DeadlineExceeded) {
			logctx.From(ctx).Warn("library text: parse timed out", "user_file_id", uf.ID, "timeout", timeout)
			return nil, ErrLibraryParseTimeout
		}
		var pe *parseFailure
		if errors.As(err, &pe) {
			logctx.From(ctx).Warn("library text: parse failed", "user_file_id", uf.ID, "error", pe.err)
			if errors.Is(pe.err, parser.ErrBinaryContent) {
				return nil, ErrUnsupportedType
			}
			return nil, ErrUnparseable
		}
		return nil, fmt.Errorf("library text %s: %w", uf.ID, err)
	}
	if res == nil {
		return nil, ErrUnparseable
	}
	s.ensureScreened(ctx, uf, res)
	s.ensureCounts(ctx, uf, res)
	if res.Degraded {
		s.keepDegraded(uf.ID, res)
	} else {
		if raw, merr := json.Marshal(res); merr == nil {
			// Own budget: the parse may have used nearly all of pctx.
			wctx, wcancel := context.WithTimeout(context.WithoutCancel(ctx), libraryCacheWriteTimeout)
			perr := s.stor.StoreFile(wctx, key, raw, "application/json")
			wcancel()
			if perr != nil {
				logctx.From(ctx).Warn("library text: cache write failed", "user_file_id", uf.ID, "error", perr)
			}
		}
	}
	return res, nil
}

// parseFailure marks an error that came from the parser itself.
type parseFailure struct{ err error }

func (e *parseFailure) Error() string { return e.err.Error() }

func (s *LibraryTextSource) parseBlob(ctx context.Context, p parser.Parser, uf *userfiles.UserFile) (*parser.ParseResult, error) {
	path, n, err := s.spool(ctx, uf)
	if err != nil {
		return nil, err
	}
	defer os.Remove(path)
	res, err := p.Parse(ctx, parser.ParseContext{
		FilePath: path,
		FileName: uf.Name,
		MimeType: uf.Mime,
		FileSize: n,
	})
	if err != nil {
		return nil, &parseFailure{err: err}
	}
	return res, nil
}

// spool copies uf's blob to a temporary file, which the caller removes.
func (s *LibraryTextSource) spool(ctx context.Context, uf *userfiles.UserFile) (path string, size int64, err error) {
	rc, err := s.stor.ReadFileStream(ctx, uf.StoragePath)
	if err != nil {
		return "", 0, err
	}
	defer rc.Close()
	tmp, err := os.CreateTemp("", "libtext-*"+filepath.Ext(uf.Name))
	if err != nil {
		return "", 0, err
	}
	n, err := io.Copy(tmp, rc)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", 0, err
	}
	return tmp.Name(), n, nil
}

// LayoutText returns the text of the PDF uf with its printed lines
// (parser.PDFLayoutText); "" for another file type and for a scan. It is not
// cached and takes a parse slot like Text, but ends with ctx. uf must already
// have been fetched owner-scoped by the caller.
func (s *LibraryTextSource) LayoutText(ctx context.Context, uf *userfiles.UserFile) (string, error) {
	if s == nil || s.stor == nil || uf == nil || !(&parser.PDFParser{}).CanParse(uf.Mime, strings.ToLower(uf.Name)) {
		return "", nil
	}
	if s.sem != nil {
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	path, _, err := s.spool(ctx, uf)
	if err != nil {
		return "", err
	}
	defer os.Remove(path)
	return parser.PDFLayoutText(ctx, path)
}

// OwnLibraryFile resolves a library file owner-scoped (*userfiles.PGStore).
type OwnLibraryFile interface {
	Get(ctx context.Context, ownerID, id string) (*userfiles.UserFile, error)
}

// ReadOwnPages is read_file's entry point (Atlas#245): the caller's own
// library file id, resolved owner-scoped, then ReadPages. Another user's
// file and a missing one are userfiles.ErrNotFound.
func (s *LibraryTextSource) ReadOwnPages(ctx context.Context, lib OwnLibraryFile, ownerID, userFileID string, from, to int) ([]parser.PageText, error) {
	uf, err := lib.Get(ctx, ownerID, userFileID)
	if err != nil {
		return nil, err
	}
	return s.ReadPages(ctx, uf, from, to)
}

// ErrPageRange: a page read asked for pages the file does not have.
var ErrPageRange = errors.New("library text: page range out of bounds")

// ReadPages returns pages from..to (1-based, inclusive) of uf's parsed text:
// the page-addressable read path the agent tools' read_file will use
// (Atlas#245). It reads through Text, so once the file was read its pages
// come from the chat-text cache without a parse. An unpaginated file is one
// page (number 1). A page the parser left out (blank) is skipped; a range
// with no page of the file in it is ErrPageRange. Owner-scoping is the
// caller's job, as for Text.
func (s *LibraryTextSource) ReadPages(ctx context.Context, uf *userfiles.UserFile, from, to int) ([]parser.PageText, error) {
	if from < 1 || to < from {
		return nil, ErrPageRange
	}
	res, err := s.Text(ctx, uf)
	if err != nil {
		return nil, err
	}
	pages := res.Pages
	if len(pages) == 0 {
		pages = []parser.PageText{{PageNumber: 1, Text: res.Text}}
	}
	var out []parser.PageText
	for _, pg := range pages {
		if pg.PageNumber >= from && pg.PageNumber <= to {
			out = append(out, pg)
		}
	}
	if len(out) == 0 {
		return nil, ErrPageRange
	}
	return out, nil
}
