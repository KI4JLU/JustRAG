package confluence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/files"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/safego"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/vector"
)

// confluenceImportConcurrency controls how many pages are imported in
// parallel within a single sync task. Configurable via
// CONFLUENCE_IMPORT_CONCURRENCY. Default 8 — tuned to fan out OCR + HTTP I/O
// while staying polite to the Confluence API.
var confluenceImportConcurrency = func() int {
	if raw := os.Getenv("CONFLUENCE_IMPORT_CONCURRENCY"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			return v
		}
	}
	return 8
}()

// ChunkDeleter abstracts deleting vector chunks for files across every
// existing chunk-table dimension.
type ChunkDeleter interface {
	DeleteChunksByFileIDsAllDims(ctx context.Context, fileIDs []string) error
}

// TableDropper drops a file's materialised spreadsheet tables (the
// `tabular.sheet_*` tables), its tabular_column_values rows and its
// tabular_catalog rows. Satisfied by *tabular.Materializer. See the
// identical interface documented at internal/files.TableDropper for the
// full rationale: the catalog row is the only index from a file to its
// physical tables, so this MUST run before the files row is deleted.
//
// Optional: a nil dropper leaves the tables alone, which is what a
// text-only deployment (or a unit test with no main pool) gets — a
// Confluence attachment need not be a spreadsheet for this to be safe.
type TableDropper interface {
	DropTablesForFile(ctx context.Context, fileID string) error
}

// SyncDeps holds the dependencies needed by the confluence sync handler.
type SyncDeps struct {
	Store        ConfluenceStore
	JWTSecret    string
	AsynqClient  *asynq.Client
	Storage      storage.Storage
	ChunkService ChunkDeleter
	TableDropper TableDropper          // optional; nil leaves materialised tables in place
	QueryCache   QueryCacheInvalidator // optional; nil leaves cached search results to the TTL
}

// QueryCacheInvalidator drops a KB's cached search results; satisfied by
// *vector.SearchService. Optional, like in the file-processing worker.
type QueryCacheInvalidator interface {
	InvalidateQueryCache(ctx context.Context, kbID string) error
}

// NewSyncHandler returns an asynq.HandlerFunc that processes confluence-sync jobs.
func NewSyncHandler(deps SyncDeps) func(ctx context.Context, task *asynq.Task) error {
	return func(ctx context.Context, task *asynq.Task) error {
		var payload jobs.ConfluenceSyncPayload
		if err := json.Unmarshal(task.Payload(), &payload); err != nil {
			return fmt.Errorf("unmarshal confluence sync payload: %w", err)
		}

		slog.Info("confluence sync started", "sourceId", payload.SourceID)

		if err := syncConfluenceSource(ctx, deps, payload.SourceID); err != nil {
			slog.Error("confluence sync failed", "sourceId", payload.SourceID, "error", err)
			return err
		}

		slog.Info("confluence sync completed", "sourceId", payload.SourceID)
		return nil
	}
}

// syncConfluenceSource is the main sync entry point. It handles both initial
// imports (no existing files) and incremental syncs.
func syncConfluenceSource(ctx context.Context, deps SyncDeps, sourceID string) error {
	source, err := deps.Store.GetConfluenceSourceByID(ctx, sourceID)
	if err != nil {
		return fmt.Errorf("get source: %w", err)
	}
	if source == nil {
		slog.Warn("confluence source not found, skipping", "sourceId", sourceID)
		return nil
	}
	if source.Status == "paused" {
		slog.Debug("confluence source is paused, skipping", "sourceId", sourceID)
		return nil
	}

	// Create an authenticated client. A source without a usable credential
	// reports it and keeps its files: nothing below runs, so nothing is
	// deleted on the strength of a connection that is gone.
	client, conn, err := createClientForSync(ctx, deps, source)
	if err != nil {
		if errors.Is(err, errConnectionMissing) {
			// The owner may have reconnected since this run read the source;
			// writing "connection missing" now would overwrite the clean
			// state the re-attach just set. Let the retry see the new one.
			if cur, gerr := deps.Store.GetConfluenceSourceByID(ctx, sourceID); gerr == nil && cur != nil && cur.ConnectionID != nil &&
				(source.ConnectionID == nil || *cur.ConnectionID != *source.ConnectionID) {
				return fmt.Errorf("confluence connection was re-attached during the sync: %w", err)
			}
		}
		if errors.Is(err, errTokenUndecryptable) {
			// A rotated secret leaves the stored token unreadable; show it on
			// the connection like a rejected one, so the source list says
			// "reconnect" instead of a bare sync error.
			markConnectionRejected(ctx, deps.Store, conn, err)
		}
		return recordSyncFailure(ctx, deps.Store, source, err)
	}

	baseURL := getBaseURL(ctx, deps.Store)

	// Fetch current pages from Confluence.
	currentPages, err := fetchPages(ctx, client, source)
	if err != nil {
		return handleFetchFailure(ctx, deps, client, conn, source, err)
	}

	refreshSourceNames(ctx, deps, client, source, currentPages)

	slog.Info("confluence pages fetched",
		"sourceId", sourceID,
		"spaceKey", source.SpaceKey,
		"pageCount", len(currentPages),
		"hasRootPage", source.RootPageID != nil && *source.RootPageID != "",
	)

	// Build map of current page IDs to page metadata.
	currentPageMap := make(map[string]ConfluencePage, len(currentPages))
	for _, p := range currentPages {
		currentPageMap[p.ID] = p
	}

	// Get existing files for this source.
	existingFiles, err := deps.Store.GetFilesByConfluenceSourceID(ctx, sourceID)
	if err != nil {
		return recordSyncFailure(ctx, deps.Store, source, err)
	}

	// Group existing files by confluence page ID.
	existingByPageID := make(map[string][]ConfluenceFileRow)
	for _, f := range existingFiles {
		if f.ConfluencePageID == nil {
			continue
		}
		existingByPageID[*f.ConfluencePageID] = append(existingByPageID[*f.ConfluencePageID], f)
	}

	var hasChanges atomic.Bool

	// 1. Delete files for pages no longer in Confluence.
	var filesToDelete []ConfluenceFileRow
	for pageID, pageFiles := range existingByPageID {
		if _, exists := currentPageMap[pageID]; !exists {
			filesToDelete = append(filesToDelete, pageFiles...)
		}
	}
	if len(filesToDelete) > 0 {
		// A listing that is complete for the token that fetched it proves
		// pages are gone; one fetched without the token (a proxy that dropped
		// it answers 200 with only the public pages) proves nothing. Check the
		// token, and that it is still the connection's token, before deleting
		// on the strength of what the listing omits.
		if verr := client.VerifyConnection(ctx); verr != nil {
			if errors.Is(verr, ErrConfluenceAuthFailed) {
				return rejectCredential(ctx, deps.Store, conn, source, verr)
			}
			return recordSyncFailure(ctx, deps.Store, source, fmt.Errorf("could not check the token before removing pages: %v", verr))
		}
		if credentialSuperseded(ctx, deps.Store, sourceID, conn) {
			return errors.New("confluence credential changed during the sync, not removing pages")
		}
		if err := deleteConfluenceFiles(ctx, deps, filesToDelete, false); err != nil {
			slog.Warn("failed to delete removed page files", "sourceId", sourceID, "error", err)
		}
		hasChanges.Store(true)
	}

	// Count pages that will actually be imported (new + updated). This gives
	// the progress bar a non-zero target from the very first file completion,
	// avoiding the race where fast file processing finishes before the sync
	// handler reaches its final reconciliation block. Attachments imported
	// alongside pages will be reconciled by the post-file wrapper, which
	// writes the authoritative count from the DB.
	//
	// versionWhenWarnOnce scopes isPageUpdated's "unparseable version.when"
	// log line to this one sync run: the function is called twice per page
	// (here, and again below to classify the job), and a sync affecting many
	// pages with bad timestamps must not emit one line per page per call.
	var versionWhenWarnOnce sync.Once
	pagesToImport := 0
	for pageID, pageMeta := range currentPageMap {
		existingPageFiles := existingByPageID[pageID]
		if len(existingPageFiles) == 0 || isPageUpdated(pageMeta, existingPageFiles, &versionWhenWarnOnce) {
			pagesToImport++
		}
	}

	// Mark as syncing. pageCount=0 signals the import loop is still running.
	// sync_total is pre-seeded with the page estimate so the UI shows progress
	// immediately.
	syncingStatus := "syncing"
	zero := 0
	_, _ = deps.Store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
		Status:       &syncingStatus,
		PageCount:    &zero,
		SyncProgress: &zero,
		SyncTotal:    &pagesToImport,
	})

	// 2. Process new and updated pages in parallel. A bounded worker pool
	// fans out page imports (each of which does HTTP fetches + OCR) while
	// keeping Confluence API load under control. successCount and hasChanges
	// are protected by a mutex.
	type pageJob struct {
		pageID   string
		pageMeta ConfluencePage
		existing []ConfluenceFileRow
		kind     string // "new", "updated", "skip"
	}

	jobs := make([]pageJob, 0, len(currentPageMap))
	for pageID, pageMeta := range currentPageMap {
		existingPageFiles := existingByPageID[pageID]
		kind := "skip"
		if len(existingPageFiles) == 0 {
			kind = "new"
		} else if isPageUpdated(pageMeta, existingPageFiles, &versionWhenWarnOnce) {
			kind = "updated"
		}
		jobs = append(jobs, pageJob{
			pageID:   pageID,
			pageMeta: pageMeta,
			existing: existingPageFiles,
			kind:     kind,
		})
	}

	var successCount atomic.Int64
	markChange := func() { hasChanges.Store(true) }
	bumpSuccess := func() { successCount.Add(1) }

	sem := make(chan struct{}, confluenceImportConcurrency)
	var importWg sync.WaitGroup

dispatch:
	for _, j := range jobs {
		// Acquire a slot first so the loop bails immediately on ctx
		// cancellation instead of blocking on a full semaphore until an
		// in-flight import (still doing HTTP/OCR I/O) frees a slot.
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		importWg.Add(1)
		// safego.GoCtx provides panic recovery: importPage / importPageAttachments
		// fan through HTTP, OCR, file store, and DB, and an uncaught panic in
		// any of those would otherwise crash the Asynq worker process. Both
		// importWg.Done and the semaphore release are inner defers so they
		// run before panic propagation reaches safego's recover.
		//
		// `j` is already per-iteration scoped under Go 1.22+ loop semantics
		// (this module declares `go 1.26`), so no shadow variable is needed.
		safego.GoCtx(ctx, func() {
			defer importWg.Done()
			defer func() { <-sem }()

			if ctx.Err() != nil {
				return
			}

			switch j.kind {
			case "new":
				if err := importPage(ctx, deps, source, client, j.pageMeta, baseURL); err != nil {
					slog.Warn("failed to import confluence page",
						"sourceId", sourceID, "pageId", j.pageID, "error", err)
					return
				}
				if source.IncludeAttachments {
					importPageAttachments(ctx, deps, source, client, j.pageID)
				}
				markChange()
				bumpSuccess()

			case "updated":
				if err := deleteConfluenceFiles(ctx, deps, j.existing, false); err != nil {
					slog.Warn("failed to delete old page files", "pageId", j.pageID, "error", err)
				}
				if err := importPage(ctx, deps, source, client, j.pageMeta, baseURL); err != nil {
					slog.Warn("failed to re-import updated page",
						"sourceId", sourceID, "pageId", j.pageID, "error", err)
					return
				}
				if source.IncludeAttachments {
					importPageAttachments(ctx, deps, source, client, j.pageID)
				}
				markChange()
				bumpSuccess()

			case "skip":
				if source.IncludeAttachments && !hasMarkdownRow(j.existing) &&
					syncAttachmentsOnly(ctx, deps, source, client, j.pageID, j.existing) {
					markChange()
				}
				bumpSuccess()
			}
		})
	}
	importWg.Wait()

	// Cancellation is not success: without this check we would fall
	// through to finalize on the dead ctx (every UpdateConfluenceSource
	// below fails silently), return nil, and Asynq would record the task
	// as succeeded — stranding the source in status='syncing' until the
	// next scheduled tick. Returning the ctx error lets Asynq retry.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("confluence sync cancelled after %d/%d pages: %w",
			successCount.Load(), len(jobs), err)
	}

	// 3. Finalize: set pageCount to signal import loop is done, reconcile
	// sync_total/sync_progress against actual DB file counts, and decide
	// whether to mark the source active now or leave it for the post-file
	// wrapper to finalize when the last file finishes processing.
	now := time.Now().UTC()
	activeStatus := "active"
	empty := ""
	zeroFailures := 0
	successTotal := int(successCount.Load())
	pageCount := successTotal

	fileTotal, fileDone, _ := deps.Store.GetConfluenceSourceFileProgress(ctx, sourceID)

	if fileTotal == 0 {
		// No files at all (e.g. empty space) — mark active immediately.
		_, _ = deps.Store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
			Status:              &activeStatus,
			PageCount:           &pageCount,
			LastSyncedAt:        &now,
			LastSuccessAt:       &now,
			SyncProgress:        &zero,
			SyncTotal:           &zero,
			ErrorMessage:        &empty,
			ConsecutiveFailures: &zeroFailures,
		})
	} else if fileDone >= fileTotal {
		// All files already processed — the post-file wrapper may have run
		// its final update before pageCount was set (importFinished=false at
		// the time), so finalize here.
		_, _ = deps.Store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
			Status:              &activeStatus,
			PageCount:           &pageCount,
			LastSyncedAt:        &now,
			LastSuccessAt:       &now,
			SyncProgress:        &fileTotal,
			SyncTotal:           &fileTotal,
			ErrorMessage:        &empty,
			ConsecutiveFailures: &zeroFailures,
		})
	} else {
		// Files still processing — leave status as 'syncing', write the
		// authoritative file counts, and set pageCount so the post-file
		// wrapper knows the import loop is done and will flip to active
		// when done >= total.
		_, _ = deps.Store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
			PageCount:           &pageCount,
			SyncProgress:        &fileDone,
			SyncTotal:           &fileTotal,
			ErrorMessage:        &empty,
			ConsecutiveFailures: &zeroFailures,
		})
	}

	slog.Info("confluence sync finished",
		"sourceId", sourceID,
		"pageCount", successTotal,
		"totalPages", len(currentPages),
		"hasChanges", hasChanges.Load(),
	)
	return nil
}

// Sync error classes for a missing or unusable credential. Both are
// reported on the source (status 'error') but never count towards the
// auto-pause after repeated failures and never retry: nothing is wrong with
// the source, and a new connection of its owner re-attaches it.
var (
	// errConnectionMissing: the source has no connection (removed, or its
	// user deleted).
	errConnectionMissing = errors.New("confluence connection missing")
	// errConnectionUnusable: the connection is flagged and its token still does
	// not verify, or the token cannot be decrypted / has no base URL to talk to.
	errConnectionUnusable = errors.New("confluence connection unusable")
	// errTokenUndecryptable is an errConnectionUnusable whose stored token can
	// no longer be decrypted (the signing secret changed).
	errTokenUndecryptable = errors.New("confluence token cannot be decrypted")
	// errCleanupIncomplete: access was lost but removing the files failed. The
	// source must stay on its schedule ('error', never paused) so the next run
	// retries the removal; a paused source would keep the content searchable.
	errCleanupIncomplete = errors.New("removing the files of an inaccessible source failed")
	// errScopeInaccessible wraps a fetch error for the source's own scope (its
	// root page or its space), as opposed to a page somewhere in the tree.
	errScopeInaccessible = errors.New("confluence source scope not accessible")
)

// Stored in confluence_sources.error_message when the owner's token works but
// the source's root page / space no longer answers for it. The web app
// translates it; keep it stable.
const errMsgScopeInaccessible = "scope_inaccessible"

// createClientForSync creates an authenticated ConfluenceClient from the
// source's connection, and returns that connection for status updates.
func createClientForSync(ctx context.Context, deps SyncDeps, source *ConfluenceSourceRow) (*ConfluenceClient, *ConfluenceConnectionRow, error) {
	if source.ConnectionID == nil {
		return nil, nil, errConnectionMissing
	}
	conn, err := deps.Store.GetConfluenceConnectionByID(ctx, *source.ConnectionID)
	if err != nil {
		return nil, nil, fmt.Errorf("get connection: %w", err)
	}
	if conn == nil {
		return nil, nil, errConnectionMissing
	}

	plaintext, err := DecryptToken(conn.Token, deps.JWTSecret)
	if err != nil {
		return nil, conn, fmt.Errorf("%w: %w: %v", errConnectionUnusable, errTokenUndecryptable, err)
	}

	baseURL, err := deps.Store.GetSiteConfigValue(ctx, "confluence_base_url")
	if err != nil || baseURL == nil || *baseURL == "" {
		return nil, conn, fmt.Errorf("%w: confluence_base_url not configured", errConnectionUnusable)
	}

	client := NewConfluenceClient(*baseURL, plaintext)
	if conn.Status != "active" {
		// One rejected call flags the connection, and that call may have been
		// a passing fault (a proxy that dropped the token for a night). Ask
		// again on every run, so the sources recover without their owner.
		if err := client.VerifyConnection(ctx); err != nil {
			return nil, conn, fmt.Errorf("%w: connection is %s: %v", errConnectionUnusable, conn.Status, err)
		}
		markConnectionHealthy(ctx, deps.Store, conn)
	}
	return client, conn, nil
}

// markConnectionHealthy sets a flagged connection back to 'active' after its
// token verified again. Best effort, and only for the token that was checked.
func markConnectionHealthy(ctx context.Context, store ConfluenceStore, conn *ConfluenceConnectionRow) {
	if cur, err := store.GetConfluenceConnectionByID(ctx, conn.ID); err != nil || cur == nil || cur.Token != conn.Token {
		return
	}
	status, noError, now := "active", "", time.Now().UTC()
	if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, ConfluenceConnectionUpdate{
		Status:         &status,
		ErrorMessage:   &noError,
		LastVerifiedAt: &now,
	}); err != nil {
		slog.Warn("failed to mark confluence connection as active again",
			"connectionId", conn.ID, "error", err)
	}
}

// markConnectionRejected flips a connection to 'error' after Confluence
// rejected its token during a sync — the same state the interactive calls
// set, so sources and the profile page agree.
func markConnectionRejected(ctx context.Context, store ConfluenceStore, conn *ConfluenceConnectionRow, cause error) bool {
	if conn == nil {
		return true
	}
	// A rejection reached with an old token says nothing about a token the
	// owner has just renewed: only flag the connection that still holds it.
	if cur, err := store.GetConfluenceConnectionByID(ctx, conn.ID); err != nil || cur == nil || cur.Token != conn.Token {
		return false
	}
	status := "error"
	msg := cause.Error()
	if _, err := store.UpdateConfluenceConnection(ctx, conn.ID, ConfluenceConnectionUpdate{
		Status:       &status,
		ErrorMessage: &msg,
	}); err != nil {
		slog.Warn("failed to mark confluence connection as error after sync auth failure",
			"connectionId", conn.ID, "error", err)
	}
	return true
}

// rejectCredential records that Confluence rejected the connection's token:
// the connection is flagged and the failure lands on the source. When the
// owner has renewed the token since this run started, the rejection is about
// the old token — nothing is written (the re-attach/renewal just cleaned the
// source) and the retry sees the new one.
func rejectCredential(ctx context.Context, store ConfluenceStore, conn *ConfluenceConnectionRow, source *ConfluenceSourceRow, cause error) error {
	if !markConnectionRejected(ctx, store, conn, cause) {
		return fmt.Errorf("confluence token was renewed during the sync: %v", cause)
	}
	return recordSyncFailure(ctx, store, source, cause)
}

// handleFetchFailure classifies a failed page fetch. Only a 403/404 needs a
// second opinion: it means "this scope is gone for the user" or "the token is
// broken" and Confluence answers both the same way, so the token is checked
// with a call that does not depend on the scope.
//
//   - token works, root page / space refused  → the user lost access: files go
//   - token works, a page below refused       → an ordinary failure, nothing deleted
//   - token rejected (or anonymous)           → credential problem, files stay
//   - the check itself failed (network, 5xx)  → cannot tell, files stay
func handleFetchFailure(ctx context.Context, deps SyncDeps, client *ConfluenceClient, conn *ConfluenceConnectionRow, source *ConfluenceSourceRow, err error) error {
	if errors.Is(err, ErrConfluenceAuthFailed) && !errors.Is(err, ErrConfluenceNotAccessible) {
		// A plain 401: Confluence rejected the token itself.
		return rejectCredential(ctx, deps.Store, conn, source, err)
	}
	if !errors.Is(err, ErrConfluenceNotAccessible) {
		return recordSyncFailure(ctx, deps.Store, source, err)
	}

	verr := client.VerifyConnection(ctx)
	switch {
	case verr == nil && errors.Is(err, errScopeInaccessible):
		// What the user can no longer see must not stay searchable in this KB.
		return handleScopeInaccessible(ctx, deps, source, conn, err)
	case verr == nil:
		// %v, not %w: this is not a credential problem.
		return recordSyncFailure(ctx, deps.Store, source, fmt.Errorf("confluence refused a page for a working token: %v", err))
	case errors.Is(verr, ErrConfluenceAuthFailed):
		return rejectCredential(ctx, deps.Store, conn, source, verr)
	default:
		return recordSyncFailure(ctx, deps.Store, source, fmt.Errorf("could not check the token after %v: %v", err, verr))
	}
}

// credentialSuperseded reports whether the source's connection or token is no
// longer the one this run started with (disconnect + reconnect while the sync
// ran). A decision to delete made with the old token says nothing about the
// new one, so a changed or unreadable state counts as superseded.
func credentialSuperseded(ctx context.Context, store ConfluenceStore, sourceID string, used *ConfluenceConnectionRow) bool {
	if used == nil {
		return true
	}
	cur, err := store.GetConfluenceSourceByID(ctx, sourceID)
	if err != nil || cur == nil || cur.ConnectionID == nil || *cur.ConnectionID != used.ID {
		return true
	}
	c, err := store.GetConfluenceConnectionByID(ctx, used.ID)
	return err != nil || c == nil || c.Token != used.Token
}

// handleScopeInaccessible removes the files of a source whose root page or
// space the (still valid) token can no longer read, and reports it on the
// source. The caller has already checked that the token itself works —
// without that check a broken credential would wipe the KB. The source stays,
// on its schedule: when access comes back the next sync imports everything
// again.
//
// Nothing is reported as removed unless it is: a failed cleanup is an
// ordinary (retried) failure, so the source never claims "pages removed"
// while their rows are still there.
func handleScopeInaccessible(ctx context.Context, deps SyncDeps, source *ConfluenceSourceRow, conn *ConfluenceConnectionRow, cause error) error {
	if credentialSuperseded(ctx, deps.Store, source.ID, conn) {
		return fmt.Errorf("confluence credential changed during the sync, not deleting: %v", cause)
	}
	existing, err := deps.Store.GetFilesByConfluenceSourceID(ctx, source.ID)
	if err != nil {
		return recordSyncFailure(ctx, deps.Store, source, fmt.Errorf("%w: list files: %w", errCleanupIncomplete, err))
	}
	if err := deleteConfluenceFiles(ctx, deps, existing, true); err != nil {
		return recordSyncFailure(ctx, deps.Store, source, fmt.Errorf("%w: %w", errCleanupIncomplete, err))
	}
	slog.Warn("confluence source scope no longer accessible, files removed",
		"sourceId", source.ID, "spaceKey", source.SpaceKey, "removedFiles", len(existing), "error", cause)

	status := "error"
	msg := errMsgScopeInaccessible
	zero := 0
	now := time.Now().UTC()
	_, _ = deps.Store.UpdateConfluenceSource(ctx, source.ID, ConfluenceSourceUpdate{
		Status:       &status,
		ErrorMessage: &msg,
		PageCount:    &zero,
		SyncProgress: &zero,
		SyncTotal:    &zero,
		LastSyncedAt: &now,
	})
	return fmt.Errorf("%w: %w", asynq.SkipRetry, cause)
}

// getBaseURL retrieves the Confluence base URL from site config (non-critical).
func getBaseURL(ctx context.Context, store ConfluenceStore) string {
	val, err := store.GetSiteConfigValue(ctx, "confluence_base_url")
	if err != nil || val == nil {
		return ""
	}
	return strings.TrimRight(*val, "/")
}

// refreshSourceNames keeps the names the source list shows in step with
// Confluence: the space's name and, for a subtree source, its root page's
// title (fetchPages returns the root first). Best effort — a name that cannot
// be read keeps the stored one, and nothing here may fail the sync.
func refreshSourceNames(ctx context.Context, deps SyncDeps, client *ConfluenceClient, source *ConfluenceSourceRow, pages []ConfluencePage) {
	var upd ConfluenceSourceUpdate
	if name, err := client.GetSpaceName(ctx, source.SpaceKey); err != nil {
		slog.Debug("could not read the Confluence space name", "sourceId", source.ID, "error", err)
	} else if name != "" && (source.SpaceName == nil || *source.SpaceName != name) {
		upd.SpaceName = &name
	}
	if source.RootPageID != nil && *source.RootPageID != "" && len(pages) > 0 && pages[0].ID == *source.RootPageID {
		if title := strings.TrimSpace(pages[0].Title); title != "" && (source.RootPageTitle == nil || *source.RootPageTitle != title) {
			upd.RootPageTitle = &title
		}
	}
	if upd.SpaceName == nil && upd.RootPageTitle == nil {
		return
	}
	if _, err := deps.Store.UpdateConfluenceSource(ctx, source.ID, upd); err != nil {
		slog.Debug("could not store the Confluence source names", "sourceId", source.ID, "error", err)
	}
}

// fetchPages fetches the appropriate pages based on source configuration.
func fetchPages(ctx context.Context, client *ConfluenceClient, source *ConfluenceSourceRow) ([]ConfluencePage, error) {
	if source.RootPageID != nil && *source.RootPageID != "" {
		// Subtree: include root page + descendants.
		rootPage, err := client.GetPageContent(ctx, *source.RootPageID)
		if err != nil {
			if errors.Is(err, ErrConfluenceNotAccessible) {
				err = fmt.Errorf("%w: %w", errScopeInaccessible, err)
			}
			return nil, fmt.Errorf("get root page: %w", err)
		}
		descendants, err := client.GetPageTree(ctx, *source.RootPageID)
		if err != nil {
			return nil, fmt.Errorf("get page tree: %w", err)
		}
		return append([]ConfluencePage{rootPage}, descendants...), nil
	}

	// Whole space.
	pages, err := client.GetAllSpacePages(ctx, source.SpaceKey)
	if err != nil {
		if errors.Is(err, ErrConfluenceNotAccessible) {
			err = fmt.Errorf("%w: %w", errScopeInaccessible, err)
		}
		return nil, fmt.Errorf("get space pages: %w", err)
	}
	return pages, nil
}

// isPageUpdated checks if a Confluence page has been modified after the
// existing file was created. Version.When is parsed via page.VersionWhen()
// alone — the second literal-layout fallback that used to live here was
// unreachable dead code: time.Parse(time.RFC3339, ...) already accepts a
// fractional-second component even though the RFC3339 layout constant
// doesn't spell one out, so any timestamp that fails the first parse also
// fails the narrower second one.
//
// An unparseable (or absent) Version.When is treated as "unchanged" rather
// than "changed" — the opposite would re-import every affected page on
// every sync tick. warnOnce logs that condition at most once per sync,
// regardless of how many pages hit it or how many times this function is
// called for the same page (the caller checks it once to size the progress
// estimate and again to classify the import job); pass nil to opt out.
func isPageUpdated(page ConfluencePage, existing []ConfluenceFileRow, warnOnce *sync.Once) bool {
	pageModified := page.VersionWhen()
	if pageModified == nil {
		if warnOnce != nil {
			warnOnce.Do(func() {
				slog.Warn("confluence page version.when unparseable, treating page as unchanged",
					"pageId", page.ID, "when", page.Version.When)
			})
		}
		return false
	}

	// Compare with the markdown file (the main page content). A page without
	// text has none: compare with its oldest attachment instead, or it would
	// be deleted and imported again on every sync.
	var oldest time.Time
	for _, f := range existing {
		if f.Type == "text/markdown" {
			return pageModified.After(f.CreatedAt)
		}
		if oldest.IsZero() || f.CreatedAt.Before(oldest) {
			oldest = f.CreatedAt
		}
	}

	// No files: never imported.
	return len(existing) == 0 || pageModified.After(oldest)
}

// hasMarkdownRow reports whether the page's own text was imported.
func hasMarkdownRow(rows []ConfluenceFileRow) bool {
	return slices.ContainsFunc(rows, func(f ConfluenceFileRow) bool { return f.Type == "text/markdown" })
}

// syncAttachmentsOnly brings the attachments of an unchanged page without text
// up to date: uploading, replacing or deleting an attachment does not change
// the page's version date. Unchanged attachments keep their rows. It reports
// whether it found anything to delete or import.
func syncAttachmentsOnly(
	ctx context.Context,
	deps SyncDeps,
	source *ConfluenceSourceRow,
	client *ConfluenceClient,
	pageID string,
	existing []ConfluenceFileRow,
) bool {
	attachments, err := client.GetPageAttachments(ctx, pageID)
	if err != nil {
		slog.Warn("failed to fetch page attachments", "pageId", pageID, "error", err)
		return false
	}
	stale, missing := diffAttachments(existing, attachments)
	if err := deleteConfluenceFiles(ctx, deps, stale, false); err != nil {
		// Importing now would duplicate the rows; the next sync tries again.
		slog.Warn("failed to delete old attachment files", "pageId", pageID, "error", err)
		return false
	}
	importAttachments(ctx, deps, source, client, pageID, missing)
	return len(stale) > 0 || len(missing) > 0
}

// diffAttachments compares a page's stored attachment rows with its current
// attachments (titles are unique per page). stale rows were deleted or
// replaced in Confluence; missing attachments have to be imported.
//
// An attachment without a row either failed to download or was skipped as an
// unsupported binary. One that may be the latter is only fetched when it is
// newer than the oldest row, not on every sync.
func diffAttachments(existing []ConfluenceFileRow, current []ConfluenceAttachment) (stale []ConfluenceFileRow, missing []ConfluenceAttachment) {
	byTitle := make(map[string]ConfluenceAttachment, len(current))
	for _, att := range current {
		byTitle[att.Title] = att
	}
	newerThan := func(att ConfluenceAttachment, t time.Time) bool {
		return att.ModifiedAt != nil && att.ModifiedAt.After(t)
	}

	var oldest time.Time
	kept := make(map[string]bool, len(existing))
	for _, f := range existing {
		if oldest.IsZero() || f.CreatedAt.Before(oldest) {
			oldest = f.CreatedAt
		}
		if att, ok := byTitle[f.Name]; !ok || newerThan(att, f.CreatedAt) {
			stale = append(stale, f)
		} else {
			kept[f.Name] = true
		}
	}
	for _, att := range current {
		if !kept[att.Title] && (parser.IsKnownType(att.MediaType, att.Title) || newerThan(att, oldest)) {
			missing = append(missing, att)
		}
	}
	return stale, missing
}

// importPage fetches a page's content, converts to markdown, stores the file,
// and enqueues it for processing.
func importPage(
	ctx context.Context,
	deps SyncDeps,
	source *ConfluenceSourceRow,
	client *ConfluenceClient,
	pageMeta ConfluencePage,
	baseURL string,
) error {
	// Fetch full page content if body wasn't already loaded.
	page := pageMeta
	if page.BodyHTML == "" {
		var err error
		page, err = client.GetPageContent(ctx, pageMeta.ID)
		if err != nil {
			return fmt.Errorf("get page content: %w", err)
		}
	}

	html := page.BodyHTML
	if strings.TrimSpace(html) == "" {
		slog.Debug("skipping empty confluence page", "pageId", page.ID, "title", page.Title)
		return nil
	}

	// Extract text from inline images via OCR before stripping Confluence tags.
	html = processInlineImages(ctx, html, client, pageMeta.ID)

	// Handle draw.io diagram macros: replace each <ac:structured-macro
	// ac:name="drawio"> with a "[Diagram: name]" placeholder + extracted
	// cell labels so the diagram's content survives the tag stripper.
	html = processDrawioMacros(ctx, html, client, pageMeta.ID)

	// Resolve Confluence user mentions to "@Name" text. Runs before the
	// ac/ri stripper so the mention markup is still present to detect.
	// The returned list of resolved names is discarded here — emitting a
	// flat "mentioned persons" section was tried and removed: it conflated
	// editors / supervisors (who only touched the page's change history)
	// with actual project team members. The entity-mention index (see
	// kb_entity_mentions migration) handles person-lookup queries with
	// role awareness instead.
	html, _ = resolveUserMentions(ctx, html, client)

	// Build page URL.
	var pageURL string
	if baseURL != "" && page.WebUILink != "" {
		pageURL = baseURL + page.WebUILink
	}

	// Convert HTML to markdown.
	content := confluenceHTMLToMarkdown(html, page.Title, pageURL)
	fileName := safeFileName(page.Title) + ".md"
	storagePath := path.Join("confluence", source.KbID, source.ID, pageMeta.ID+"-"+safeFileName(page.Title)+".md")

	// Store the file.
	if err := deps.Storage.StoreFile(ctx, storagePath, []byte(content), "text/markdown"); err != nil {
		return fmt.Errorf("store file: %w", err)
	}

	// Create DB record.
	file, err := deps.Store.CreateConfluenceFile(ctx, CreateConfluenceFileData{
		KbID:               source.KbID,
		Name:               fileName,
		Type:               "text/markdown",
		Size:               len(content),
		Origin:             "confluence",
		StoragePath:        storagePath,
		ConfluenceSourceID: source.ID,
		ConfluencePageID:   pageMeta.ID,
		// The page's own content date (W4-R10): the timestamp of the
		// version we just fetched, clamped at now like every other
		// source-supplied date. A sync has no update path — a changed
		// page is deleted and re-created through exactly this call — so
		// re-syncing a page is what moves its published_at forward.
		PublishedAt: files.ClampPublishedAt(page.VersionWhen(), time.Now()),
	})
	if err != nil {
		return fmt.Errorf("create file record: %w", err)
	}

	// Enqueue for processing (chunking + embedding).
	payload, _ := json.Marshal(jobs.FileProcessingPayload{
		FileID:       file.ID,
		KbID:         source.KbID,
		FilePath:     storagePath,
		OriginalName: fileName,
		MimeType:     "text/markdown",
	})
	if _, err := deps.AsynqClient.Enqueue(
		asynq.NewTask(jobs.TypeFileProcessing, payload),
		asynq.Queue(jobs.QueueQuick),
		asynq.MaxRetry(3),
		asynq.Timeout(jobs.TimeoutFor(jobs.TypeFileProcessing)),
	); err != nil {
		slog.Warn("failed to enqueue confluence file processing",
			"fileId", file.ID, "error", err)
	}

	return nil
}

// importPageAttachments downloads and enqueues attachments for a page.
func importPageAttachments(
	ctx context.Context,
	deps SyncDeps,
	source *ConfluenceSourceRow,
	client *ConfluenceClient,
	pageID string,
) {
	attachments, err := client.GetPageAttachments(ctx, pageID)
	if err != nil {
		slog.Warn("failed to fetch page attachments", "pageId", pageID, "error", err)
		return
	}
	importAttachments(ctx, deps, source, client, pageID, attachments)
}

// importAttachments downloads, stores and enqueues the given attachments.
func importAttachments(
	ctx context.Context,
	deps SyncDeps,
	source *ConfluenceSourceRow,
	client *ConfluenceClient,
	pageID string,
	attachments []ConfluenceAttachment,
) {
	for _, att := range attachments {
		data, err := client.DownloadAttachment(ctx, att.DownloadLink)
		if err != nil {
			slog.Warn("failed to download attachment",
				"pageId", pageID, "title", att.Title, "error", err)
			continue
		}

		if parser.IsUnsupportedBinary(att.MediaType, att.Title, data) {
			slog.Info("skipping unsupported binary attachment",
				"pageId", pageID, "title", att.Title, "mediaType", att.MediaType)
			continue
		}

		storagePath := path.Join("confluence", source.KbID, source.ID, "attachments", pageID+"-"+att.Title)

		if err := deps.Storage.StoreFile(ctx, storagePath, data, att.MediaType); err != nil {
			slog.Warn("failed to store attachment",
				"pageId", pageID, "title", att.Title, "error", err)
			continue
		}

		file, err := deps.Store.CreateConfluenceFile(ctx, CreateConfluenceFileData{
			KbID:               source.KbID,
			Name:               att.Title,
			Type:               att.MediaType,
			Size:               att.FileSize,
			Origin:             "confluence",
			StoragePath:        storagePath,
			ConfluenceSourceID: source.ID,
			ConfluencePageID:   pageID,
			// PublishedAt stays nil for attachments (refinement of
			// W4-R10): ConfluenceAttachment carries no date of its own,
			// and the parent page's version timestamp is the page's
			// content date, not the file's — a decade-old PDF attached
			// to a page edited yesterday would read as brand new. Their
			// effective date remains COALESCE(NULL, created_at).
		})
		if err != nil {
			slog.Warn("failed to create attachment file record",
				"pageId", pageID, "title", att.Title, "error", err)
			continue
		}

		payload, _ := json.Marshal(jobs.FileProcessingPayload{
			FileID:       file.ID,
			KbID:         source.KbID,
			FilePath:     storagePath,
			OriginalName: att.Title,
			MimeType:     att.MediaType,
		})
		if _, err := deps.AsynqClient.Enqueue(
			asynq.NewTask(jobs.TypeFileProcessing, payload),
			asynq.Queue(jobs.QueueQuick),
			asynq.MaxRetry(3),
			asynq.Timeout(jobs.TimeoutFor(jobs.TypeFileProcessing)),
		); err != nil {
			slog.Warn("failed to enqueue attachment processing",
				"fileId", file.ID, "error", err)
		}
	}
}

// deleteConfluenceFiles removes vector chunks, storage files, and DB records
// for the given file rows.
//
// strict makes a failed chunk deletion fatal before any row is dropped, so a
// retry still knows the file ids; the sync's routine cleanup keeps its
// best-effort behaviour.
func deleteConfluenceFiles(ctx context.Context, deps SyncDeps, rows []ConfluenceFileRow, strict bool) error {
	if len(rows) == 0 {
		return nil
	}
	// Whatever happens below, cached search results for these KBs may name the
	// files; drop them once the deletion is through.
	defer invalidateQueryCaches(ctx, deps, rows)

	ids := make([]string, len(rows))
	for i, f := range rows {
		ids[i] = f.ID
	}

	// Delete vector chunks across every existing chunk table (best effort).
	if err := deps.ChunkService.DeleteChunksByFileIDsAllDims(ctx, ids); err != nil {
		if strict {
			return fmt.Errorf("delete vector chunks: %w", err)
		}
		slog.Warn("failed to delete vector chunks of confluence files", "error", err)
	}

	// Delete storage files in one batched call (S3 DeleteObjects under the hood).
	paths := make([]string, 0, len(rows))
	for _, f := range rows {
		if f.StoragePath != nil && *f.StoragePath != "" {
			paths = append(paths, *f.StoragePath)
		}
	}
	if len(paths) > 0 {
		if err := deps.Storage.DeleteFiles(ctx, paths); err != nil && strict {
			return fmt.Errorf("delete stored files: %w", err)
		}
	}

	// Drop any materialised spreadsheet tables BEFORE the files rows go
	// away: the tabular_catalog row is the only index from a file to its
	// physical tables, so deleting the files row first would orphan them
	// beyond any future reach (see TableDropper). Best effort, one file at
	// a time, non-fatal — leaving the files row behind for the sake of a
	// tabular cleanup would strand attachments in the UI.
	if deps.TableDropper != nil {
		for _, id := range ids {
			if err := deps.TableDropper.DropTablesForFile(ctx, id); err != nil {
				slog.Warn("tabular: drop tables for deleted confluence file failed",
					"fileId", id, "error", err)
				if strict {
					return fmt.Errorf("drop tables of file %s: %w", id, err)
				}
			}
		}
	}

	// Delete DB records.
	return deps.Store.DeleteFilesByIDs(ctx, ids)
}

// invalidateQueryCaches drops the cached search results of every KB the
// deleted files belonged to (best effort, like ordinary file deletion).
func invalidateQueryCaches(ctx context.Context, deps SyncDeps, rows []ConfluenceFileRow) {
	if deps.QueryCache == nil {
		return
	}
	seen := map[string]struct{}{}
	for _, f := range rows {
		if _, ok := seen[f.KbID]; ok || f.KbID == "" {
			continue
		}
		seen[f.KbID] = struct{}{}
		if err := deps.QueryCache.InvalidateQueryCache(ctx, f.KbID); err != nil {
			slog.Warn("query_cache: invalidate failed after confluence file deletion", "kb_id", f.KbID, "error", err)
		}
	}
}

// recordSyncFailure updates the source with error status and increments the
// consecutive failure counter. Auto-pauses after 5 failures. A failure that
// never pauses is not counted either: otherwise the first network error after
// a week without a token would pause the source.
func recordSyncFailure(ctx context.Context, store ConfluenceStore, source *ConfluenceSourceRow, syncErr error) error {
	failures := source.ConsecutiveFailures + 1
	status := "error"
	// A credential problem is not the source's fault and heals itself when the
	// owner reconnects: keep the source on its schedule ('error' stays in
	// ListDue) instead of pausing it after five nights, and do not retry.
	credentialProblem := errors.Is(syncErr, errConnectionMissing) ||
		errors.Is(syncErr, errConnectionUnusable) ||
		errors.Is(syncErr, ErrConfluenceAuthFailed)
	keepScheduled := credentialProblem || errors.Is(syncErr, errCleanupIncomplete)
	if keepScheduled {
		failures = source.ConsecutiveFailures
	} else if failures >= 5 {
		status = "paused"
	}
	errMsg := syncErr.Error()
	zero := 0
	now := time.Now().UTC()
	// The files are still there after a credential problem, so the page count
	// stays what it was; any other failure resets it as before.
	pageCount := &zero
	if keepScheduled {
		pageCount = nil
	}

	_, _ = store.UpdateConfluenceSource(ctx, source.ID, ConfluenceSourceUpdate{
		Status:              &status,
		ErrorMessage:        &errMsg,
		ConsecutiveFailures: &failures,
		PageCount:           pageCount,
		SyncProgress:        &zero,
		SyncTotal:           &zero,
		LastSyncedAt:        &now,
	})

	slog.Error("confluence sync failed",
		"sourceId", source.ID,
		"error", syncErr,
		"failures", failures,
		"newStatus", status,
	)
	if credentialProblem {
		return fmt.Errorf("%w: %w", asynq.SkipRetry, syncErr)
	}
	return syncErr
}

// ---------------------------------------------------------------------------
// HTML to Markdown conversion
// ---------------------------------------------------------------------------

// Collapse 3+ consecutive newlines to 2.
var multiNewlineRe = regexp.MustCompile(`\n{3,}`)

// acTagRe matches Confluence-specific XML macro tags (<ac:*>, <ri:*>).
var acTagRe = regexp.MustCompile(`</?(?:ac|ri):[^>]*>`)

// tagRe matches any HTML/XML tag — used as fallback when html-to-markdown fails.
var tagRe = regexp.MustCompile(`<[^>]+>`)

// unsafeFileNameRe matches characters not safe for filenames.
var unsafeFileNameRe = regexp.MustCompile(`[/\\<>:"|?*\x00-\x1f]`)

// sanitizeUTF8 replaces invalid UTF-8 byte sequences with spaces. Prevents
// PostgreSQL from rejecting content containing raw Latin-1 bytes (e.g. 0xa0).
func sanitizeUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteByte(' ')
			i++
		} else {
			b.WriteRune(r)
			i += size
		}
	}
	return b.String()
}

// confluenceHTMLToMarkdown converts Confluence storage-format HTML to proper
// Markdown, preserving headings, lists, tables, links, code blocks, and
// emphasis. Uses html-to-markdown (Go equivalent of Turndown).
func confluenceHTMLToMarkdown(html, pageTitle, pageURL string) string {
	// Sanitize invalid UTF-8 sequences (e.g. raw 0xa0 non-breaking spaces).
	html = sanitizeUTF8(html)

	// Strip Confluence-specific macro tags that confuse the converter.
	html = acTagRe.ReplaceAllString(html, "")

	// Convert HTML to markdown using html-to-markdown (Turndown equivalent).
	markdown, err := htmltomarkdown.ConvertString(html)
	if err != nil {
		// Fallback: strip all tags if conversion fails.
		markdown = tagRe.ReplaceAllString(html, "")
	}

	// Clean up excessive newlines.
	markdown = multiNewlineRe.ReplaceAllString(markdown, "\n\n")
	markdown = strings.TrimSpace(markdown)

	// Build header.
	var header strings.Builder
	header.WriteString("# " + sanitizeUTF8(pageTitle) + "\n\n")
	if pageURL != "" {
		header.WriteString("Source: " + pageURL + "\n\n")
	}

	return header.String() + markdown
}

// safeFileName sanitizes a title for use as a filename.
func safeFileName(title string) string {
	// Remove characters not safe for filenames.
	safe := unsafeFileNameRe.ReplaceAllString(title, "")
	safe = strings.TrimSpace(safe)
	if len(safe) > 100 {
		safe = safe[:100]
	}
	if safe == "" {
		safe = "untitled"
	}
	return safe
}

// ---------------------------------------------------------------------------
// Post-file-processing confluence progress update
// ---------------------------------------------------------------------------

// UpdateSourceProgressAfterFile checks if a processed file belongs to a
// confluence source and, if so, updates syncProgress. When all files are done
// and the import loop has finished (pageCount > 0), sets status to 'active'.
// Called from the file-processing worker wrapper — errors are non-fatal.
func UpdateSourceProgressAfterFile(ctx context.Context, store ConfluenceStore, taskPayload []byte) {
	var payload struct {
		FileID string `json:"fileId"`
	}
	if err := json.Unmarshal(taskPayload, &payload); err != nil || payload.FileID == "" {
		return
	}

	// Check if this file belongs to a confluence source.
	sourceID, err := store.GetConfluenceSourceIDForFile(ctx, payload.FileID)
	if err != nil || sourceID == "" {
		return // not a confluence file
	}

	source, err := store.GetConfluenceSourceByID(ctx, sourceID)
	if err != nil || source == nil || source.Status != "syncing" {
		return
	}

	total, done, err := store.GetConfluenceSourceFileProgress(ctx, sourceID)
	if err != nil || total == 0 {
		return
	}

	// pageCount > 0 means the sync handler has finished the import loop.
	importFinished := source.PageCount > 0

	if done >= total && importFinished {
		// All files processed and import loop is done — mark source active.
		// Keep sync_total/sync_progress populated (not zeroed) so the UI can
		// show a fully-filled bar briefly before polling refreshes it.
		now := time.Now().UTC()
		activeStatus := "active"
		empty := ""
		zeroFailures := 0
		_, _ = store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
			Status:              &activeStatus,
			LastSyncedAt:        &now,
			LastSuccessAt:       &now,
			SyncProgress:        &total,
			SyncTotal:           &total,
			ErrorMessage:        &empty,
			ConsecutiveFailures: &zeroFailures,
		})
		slog.Info("all confluence files processed — source active",
			"sourceId", sourceID, "filesProcessed", done)
	} else {
		// Only update sync_progress — sync_total stays pinned to the initial
		// estimate the sync handler set at the start of the run. Writing
		// total=DB-count here would make total track done (because the import
		// loop creates files slower than workers process them), so the UI
		// would always see progress == total. The final file count is
		// reconciled by the sync handler's finalize block.
		_, _ = store.UpdateConfluenceSource(ctx, sourceID, ConfluenceSourceUpdate{
			SyncProgress: &done,
		})
	}
}

// Ensure ChunkDeleter is satisfied by vector.ChunkService.
var _ ChunkDeleter = (*vector.ChunkService)(nil)
