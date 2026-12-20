package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/uploadcheck"
	"github.com/justrag/go-backend/internal/userfiles"
)

// webSyncStaleAfter is when a sync left in status "syncing" (a worker that
// died mid-sync) may be claimed again.
const webSyncStaleAfter = "1 hour"

// WebSyncLibrary is the library surface the sync needs (*userfiles.Ingester).
type WebSyncLibrary interface {
	IngestOrigin(ctx context.Context, ownerID string, up *uploadcheck.Upload, origin string) (*userfiles.UserFile, bool, error)
}

// WebSyncFiles is the files-side surface the sync needs (*PGStore).
type WebSyncFiles interface {
	CreateFile(ctx context.Context, data CreateFileData) (*FileRecord, error)
	GetKBCopy(ctx context.Context, kbID, userFileID string) (string, error)
	MarkPendingReplace(ctx context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error)
	// DeleteFileRecord drops a new copy whose ingest could not be queued
	// (the row only: its blob is the library file's).
	DeleteFileRecord(ctx context.Context, id string) error
}

// WebSourceSyncer re-fetches a web source's pages (the web-source-sync job):
// a page whose text changed becomes a new library file of its owner that
// replaces the old one in the source's topic — the old copy stays
// searchable until the new one is indexed, then the worker removes it
// (SwapFinalizer) and, once no topic holds it, the old library file.
// Unchanged pages stay as they are. A crawl is not crawled again: its
// known pages are re-fetched, each from its own address.
type WebSourceSyncer struct {
	pool      *pgxpool.Pool
	files     WebSyncFiles
	library   WebSyncLibrary
	versions  LibraryVersions
	finalizer ReplaceFinalizer
	storage   storage.Storage
	fetch     func(ctx context.Context, url string) (*WebPage, error)
	enq       taskEnqueuer
	unused    UnusedUserFileDeleter
}

// WebPage is a fetched page as the sync stores it.
type WebPage struct {
	Title    string
	Body     []byte
	MimeType string
	// Status is the final HTTP status (0 when unknown): only a success
	// replaces the stored page, never an error page.
	Status int
}

// SetPageFetcher replaces how pages are fetched (tests).
func (s *WebSourceSyncer) SetPageFetcher(fn func(ctx context.Context, url string) (*WebPage, error)) {
	s.fetch = fn
}

// NewWebSourceSyncer wires the sync.
func NewWebSourceSyncer(pool *pgxpool.Pool, files WebSyncFiles, library WebSyncLibrary, versions LibraryVersions,
	finalizer ReplaceFinalizer, stor storage.Storage, f *fetcher.Fetcher, enq taskEnqueuer, unused UnusedUserFileDeleter) *WebSourceSyncer {
	return &WebSourceSyncer{pool: pool, files: files, library: library, versions: versions,
		finalizer: finalizer, storage: stor, enq: enq, unused: unused,
		// The same SSRF check and fetcher as adding a page.
		fetch: func(ctx context.Context, addr string) (*WebPage, error) {
			return fetchSyncPage(ctx, f, addr)
		}}
}

// fetchSyncPage fetches a stored page again. An error page or a binary file
// now served at its address is refused as when adding it: a PDF's bytes can
// pass for extracted text and would replace the page. A page without
// extractable text is not: one stored as HTML before that was refused keeps
// syncing, and syncPage never lets HTML replace stored text.
func fetchSyncPage(ctx context.Context, f *fetcher.Fetcher, addr string) (*WebPage, error) {
	if err := validateURL(ctx, addr); err != nil {
		return nil, fmt.Errorf("address: %w", err)
	}
	fc, err := fetchPage(ctx, f, fetchURLRequest{URL: addr})
	if err != nil {
		return nil, err
	}
	if refusal := pageRefusal(fc); refusal != nil && refusal.Code != uploadcheck.CodeNoText {
		return nil, refusal
	}
	return &WebPage{Title: fc.Title, Body: fc.Body, MimeType: fc.MimeType, Status: fc.Status}, nil
}

// webSyncPage is one topic copy of a source's page.
type webSyncPage struct {
	CopyID, Name, Mime, Origin, UploadedBy string
	UserFileID, OwnerID, LibName, Path     string
	SHA256                                 string
}

// HandleTask is the asynq handler of jobs.TypeWebSourceSync.
func (s *WebSourceSyncer) HandleTask(ctx context.Context, task *asynq.Task) error {
	var p jobs.WebSourceSyncPayload
	if err := json.Unmarshal(task.Payload(), &p); err != nil {
		return fmt.Errorf("web source sync payload: %w: %w", err, asynq.SkipRetry)
	}
	return s.Sync(ctx, p.SourceID)
}

// Sync re-fetches the pages of web source id. A paused, gone or already
// syncing source is left alone.
func (s *WebSourceSyncer) Sync(ctx context.Context, id string) error {
	var kbID, kind, startURL string
	var claim time.Time
	err := s.pool.QueryRow(ctx, `
		UPDATE web_crawls SET status = 'syncing', sync_started_at = clock_timestamp()
		 WHERE id = $1::uuid
		   AND (status IN ('active', 'error')
		        OR (status = 'syncing' AND sync_started_at < now() - $2::interval))
		RETURNING kb_id::text, kind, start_url, sync_started_at`, id, webSyncStaleAfter).Scan(&kbID, &kind, &startURL, &claim)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claim web source: %w", err)
	}
	log := slog.With("webSourceId", id, "kbId", kbID)

	pages, err := s.pages(ctx, id)
	if err != nil {
		s.finish(id, claim, false)
		return err
	}
	if len(pages) == 0 {
		// Nothing it can fetch (copies outside the library): not a success.
		s.finish(id, claim, false)
		log.Warn("web source sync: no page to fetch")
		return nil
	}
	var changed, unchanged, failed int
	for _, p := range pages {
		if ctx.Err() != nil {
			break
		}
		addr := s.pageAddress(ctx, p.Path)
		if addr == "" && kind == WebSourcePage {
			addr = startURL
		}
		if addr == "" {
			failed++
			log.Warn("web source sync: page has no address", "copyId", p.CopyID)
			continue
		}
		did, err := s.syncPage(ctx, kbID, id, addr, p)
		switch {
		case err != nil:
			failed++
			log.Warn("web source sync: page failed", "copyId", p.CopyID, "error", err)
		case did:
			changed++
		default:
			unchanged++
		}
	}
	if err := ctx.Err(); err != nil {
		s.finish(id, claim, false)
		return fmt.Errorf("web source sync cancelled: %w", err)
	}
	// Every page failed (none could be fetched): the source is in error.
	ok := failed == 0 || changed+unchanged > 0
	s.finish(id, claim, ok)
	log.Info("web source sync", "changed", changed, "unchanged", unchanged, "failed", failed)
	return nil
}

// finish ends this run's sync: active (with its time) or error. Only the
// claim it took: a run that outlived its claim (another run took over the
// stale source) changes nothing.
func (s *WebSourceSyncer) finish(id string, claim time.Time, ok bool) {
	ctx := context.Background()
	q := `UPDATE web_crawls SET status = 'error', sync_started_at = NULL WHERE id = $1::uuid AND status = 'syncing' AND sync_started_at = $2`
	if ok {
		q = `UPDATE web_crawls SET status = 'active', last_synced_at = now(), sync_started_at = NULL WHERE id = $1::uuid AND status = 'syncing' AND sync_started_at = $2`
	}
	if _, err := s.pool.Exec(ctx, q, id, claim); err != nil {
		slog.Warn("web source sync: finish", "webSourceId", id, "error", err)
	}
}

// pages lists the source's library-backed copies, leaving out a copy still
// taking an older one's place and the older one itself (a replace from the
// last sync not finished yet).
func (s *WebSourceSyncer) pages(ctx context.Context, id string) ([]webSyncPage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT f.id::text, f.name, f.type, f.origin, COALESCE(f.uploaded_by::text, ''),
		       uf.id::text, uf.owner_user_id::text, uf.name, uf.storage_path, uf.sha256
		  FROM files f
		  JOIN user_files uf ON uf.id = f.user_file_id
		 WHERE f.web_crawl_id = $1::uuid
		   AND f.pending_replace_of IS NULL
		   AND NOT EXISTS (SELECT 1 FROM files n WHERE n.pending_replace_of = f.id)
		 ORDER BY f.created_at, f.id`, id)
	if err != nil {
		return nil, fmt.Errorf("list web source pages: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (webSyncPage, error) {
		var p webSyncPage
		err := row.Scan(&p.CopyID, &p.Name, &p.Mime, &p.Origin, &p.UploadedBy,
			&p.UserFileID, &p.OwnerID, &p.LibName, &p.Path, &p.SHA256)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list web source pages: %w", err)
	}
	return out, nil
}

// pageAddress reads a stored page's "Source: <url>" line.
func (s *WebSourceSyncer) pageAddress(ctx context.Context, path string) string {
	rc, err := s.storage.ReadFileStream(ctx, path)
	if err != nil {
		return ""
	}
	defer rc.Close() //nolint:errcheck
	return sourceLine(io.LimitReader(rc, legacyCrawlHeadBytes))
}

// syncPage re-fetches one page; it reports whether the page changed (and
// a replace was started).
func (s *WebSourceSyncer) syncPage(ctx context.Context, kbID, sourceID, addr string, p webSyncPage) (bool, error) {
	fc, err := s.fetch(ctx, addr)
	if err != nil {
		return false, fmt.Errorf("fetch: %w", err)
	}
	if fc.Status != 0 && (fc.Status < 200 || fc.Status >= 300) {
		return false, fmt.Errorf("fetch: status %d", fc.Status)
	}
	body := fc.Body
	if fc.MimeType == "text/markdown" || fc.MimeType == "text/plain" {
		body = webPageMarkdown(fc.Title, addr, fc.Body)
	}
	if len(bytes.TrimSpace(fc.Body)) == 0 {
		return false, errors.New("fetched an empty page")
	}
	if fc.MimeType != p.Mime {
		// A page stored as Markdown that now comes back as raw HTML (or the
		// other way round) keeps its copy: its name and parser follow the type.
		return false, fmt.Errorf("type changed from %s to %s", p.Mime, fc.MimeType)
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) == p.SHA256 {
		return false, nil
	}
	up := &uploadcheck.Upload{
		File:     bytesFile{bytes.NewReader(body)},
		Header:   &multipart.FileHeader{Filename: p.LibName, Size: int64(len(body))},
		MimeType: p.Mime,
	}
	uf, created, err := s.library.IngestOrigin(ctx, p.OwnerID, up, p.Origin)
	if err != nil {
		return false, fmt.Errorf("library: %w", err)
	}
	if uf.ID == p.UserFileID {
		return false, nil
	}
	// A library file this run created goes again when its swap fails, so a
	// failed sync charges nobody's quota (only while nothing uses it).
	dropNew := func() {
		if created && s.unused != nil {
			if _, err := s.unused.DeleteUserFileIfUnused(context.WithoutCancel(ctx), p.OwnerID, uf.ID); err != nil {
				slog.Warn("web source sync: remove unused new file", "userFileId", uf.ID, "error", err)
			}
		}
	}
	// The old library file goes with its last copy, unless a chat still
	// uses it: a sync never takes a snapshot out of a conversation. (A chat
	// that takes it later keeps it too: the delete re-checks.)
	var inChat bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM message_attachments WHERE user_file_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM chat_file_refs WHERE user_file_id = $1::uuid)`, p.UserFileID).Scan(&inChat); err != nil {
		dropNew()
		return false, fmt.Errorf("check chats: %w", err)
	}

	newCopy, err := s.files.GetKBCopy(ctx, kbID, uf.ID)
	if err != nil {
		dropNew()
		return false, fmt.Errorf("find copy: %w", err)
	}
	// A copy this run creates is queued only once its swap is marked, so
	// every failure before that drops a copy no ingest has touched: none is
	// left next to the old one as a second version of the page.
	var fresh *FileRecord
	if newCopy == "" {
		rec, err := s.files.CreateFile(ctx, CreateFileData{
			KbID: kbID, UploadedBy: p.UploadedBy, Name: p.Name, Type: p.Mime, Size: len(body),
			Origin: p.Origin, StoragePath: uf.StoragePath, UserFileID: uf.ID, WebCrawlID: sourceID,
		})
		switch {
		case err == nil:
			fresh, newCopy = rec, rec.ID
		case !pgxutil.IsUniqueViolation(err):
			dropNew()
			return false, fmt.Errorf("create copy: %w", err)
		default:
			if newCopy, err = s.files.GetKBCopy(ctx, kbID, uf.ID); err != nil {
				return false, fmt.Errorf("find copy: %w", err)
			}
			if newCopy == "" {
				return false, errors.New("find copy: the copy that took its place is gone")
			}
		}
	}
	dropFresh := func() {
		if fresh == nil {
			return
		}
		if derr := s.files.DeleteFileRecord(context.WithoutCancel(ctx), fresh.ID); derr != nil {
			slog.Warn("web source sync: drop unqueued copy", "copyId", fresh.ID, "error", derr)
		}
		dropNew()
	}
	// A copy the topic held already (the same bytes) must be this source's:
	// swapping to another source's copy would drop the page from this one.
	if fresh == nil {
		var owner *string
		if err := s.pool.QueryRow(ctx, `SELECT web_crawl_id::text FROM files WHERE id = $1::uuid`, newCopy).Scan(&owner); err != nil {
			return false, fmt.Errorf("check copy: %w", err)
		}
		if owner == nil || *owner != sourceID {
			return false, errors.New("the new text is already in this topic under another source")
		}
	}
	// The lineage before the swap, as the library's replace does: it holds
	// whatever happens to the swap.
	if s.versions != nil {
		if err := s.versions.SetReplaces(ctx, p.OwnerID, uf.ID, p.UserFileID); err != nil {
			dropFresh()
			return false, fmt.Errorf("record version: %w", err)
		}
	}
	marked, err := s.files.MarkPendingReplace(ctx, newCopy, p.CopyID, !inChat)
	if err != nil {
		dropFresh()
		return false, fmt.Errorf("mark replace: %w", err)
	}
	if !marked {
		dropFresh()
		return false, errors.New("another replace of the page is under way")
	}
	if fresh != nil {
		if err := s.enqueueIngest(fresh, kbID, uf, p); err != nil {
			dropFresh() // its mark goes with the row
			return false, err
		}
	}
	// Swap now if the new copy is indexed already (it was there, or its
	// ingest finished before the mark); otherwise its ingest's end does it.
	if s.finalizer != nil {
		if err := s.finalizer.FinalizeReplace(ctx, newCopy); err != nil {
			slog.Warn("web source sync: finalize now failed; the next ingest retries", "copyId", newCopy, "error", err)
		}
	}
	return true, nil
}

// enqueueIngest queues the new copy's ingest, as adding a fetched page does.
func (s *WebSourceSyncer) enqueueIngest(rec *FileRecord, kbID string, uf *userfiles.UserFile, p webSyncPage) error {
	if s.enq == nil {
		return nil
	}
	payload, err := json.Marshal(jobs.FileProcessingPayload{
		FileID: rec.ID, KbID: kbID, FilePath: uf.StoragePath, OriginalName: p.Name, MimeType: p.Mime, UserFileID: uf.ID,
	})
	if err != nil {
		return fmt.Errorf("marshal ingest: %w", err)
	}
	if _, err := s.enq.Enqueue(asynq.NewTask(jobs.TypeFileProcessing, payload),
		asynq.Queue(jobs.QueueHeavy), asynq.MaxRetry(3), asynq.Timeout(jobs.TimeoutFor(jobs.TypeURLProcessing))); err != nil {
		return fmt.Errorf("enqueue ingest: %w", err)
	}
	return nil
}
