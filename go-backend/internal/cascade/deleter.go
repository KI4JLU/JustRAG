// Package cascade provides a CascadeDeleter that cleans up all assets
// (vector chunks, storage files, and database rows) associated with a
// knowledge base or user before removing the root record.
package cascade

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/libpaths"
	"github.com/justrag/go-backend/internal/observability"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/tabular"
	"github.com/justrag/go-backend/internal/vector"
)

// fileRecord holds the minimal file info needed for cleanup.
type fileRecord struct {
	ID          string
	KbID        string
	StoragePath *string
	// UserFileID is non-nil for a KB copy of a user-library file. Such a row
	// shares the library blob, which only DeleteUserFile may remove.
	UserFileID *string
}

// KGFileHook removes a file's KG contribution and announces the graph change.
// kgevents.FileHook satisfies it.
type KGFileHook interface {
	OnFileDeleted(ctx context.Context, kbID, fileID string)
}

// QueryCacheInvalidator nukes cached SearchResults for a KB. Wired through
// *vector.SearchService in production. Optional — a nil invalidator skips
// the call.
type QueryCacheInvalidator interface {
	InvalidateQueryCache(ctx context.Context, kbID string) error
}

// Deleter encapsulates the dependencies needed for cascade deletion.
type Deleter struct {
	mainDB       *pgxpool.Pool
	vectorDB     *pgxpool.Pool
	chunkService *vector.ChunkService
	hype         *vector.HyPEStore
	storage      storage.Storage
	queryCache   QueryCacheInvalidator
	kgHook       KGFileHook
}

// New creates a Deleter backed by the given pools and storage.
func New(mainDB *pgxpool.Pool, vectorDB *pgxpool.Pool, stor storage.Storage) *Deleter {
	return &Deleter{
		mainDB:       mainDB,
		vectorDB:     vectorDB,
		chunkService: vector.NewChunkService(vectorDB),
		hype:         vector.NewHyPEStore(vectorDB),
		storage:      stor,
	}
}

// SetQueryCacheInvalidator injects the search service's query-cache
// invalidator so cascade deletes nuke cached SearchResults for the KB
// being torn down. Optional — when nil, the cache is left to its TTL
// fallback.
func (d *Deleter) SetQueryCacheInvalidator(qc QueryCacheInvalidator) { d.queryCache = qc }

// SetKGFileHook injects the per-file KG cleanup + graph_changed hook used by
// DeleteFiles. Optional — when nil, the KG step is skipped.
func (d *Deleter) SetKGFileHook(h KGFileHook) { d.kgHook = h }

// invalidateQueryCache fires the optional KB query-cache invalidation
// hook. Fail-safe: nil invalidator is a no-op; errors are logged but
// never propagated.
func (d *Deleter) invalidateQueryCache(ctx context.Context, kbID, reason string) {
	if d.queryCache == nil || kbID == "" {
		return
	}
	if err := d.queryCache.InvalidateQueryCache(ctx, kbID); err != nil {
		slog.WarnContext(ctx, "query_cache: invalidate failed",
			"kb_id", kbID, "reason", reason, "error", err)
	}
}

// ---------------------------------------------------------------------------
// DeleteKB removes a single knowledge base and all its associated assets.
//
// Flow:
//  1. Fetch all files for the KB.
//  2. For each file: delete vector chunks (best-effort), delete from storage (best-effort).
//  3. In a single transaction: delete files, chats (cascades messages via FK),
//     generated content, shares, global KB editor entries, KB record.
//
// Returns an error only if the DB transaction fails.
// ---------------------------------------------------------------------------
func (d *Deleter) DeleteKB(ctx context.Context, kbID string) error {
	files, err := d.getFilesByKBID(ctx, kbID)
	if err != nil {
		return fmt.Errorf("cascade DeleteKB: fetch files: %w", err)
	}

	d.deleteVectorChunksForFiles(ctx, files)
	d.deleteParentChunksForFiles(ctx, files)
	d.dropTabularTablesForFiles(ctx, files)
	d.deleteStorageForFiles(ctx, files)
	d.deleteBM25StatsForKB(ctx, kbID)

	if err := d.deleteKBTransaction(ctx, kbID); err != nil {
		return err
	}
	d.invalidateQueryCache(ctx, kbID, "kb_deleted")
	d.purgeAgentResults(ctx)
	return nil
}

// ---------------------------------------------------------------------------
// DeleteUser removes a user and all KBs they own, including all assets.
//
// Flow:
//  1. Fetch all KBs owned by the user.
//  2. For each KB: fetch its files, delete vector chunks + storage (best-effort).
//  3. In a single transaction:
//     - Delete files, chats, generated content, shares for all owned KBs.
//     - Delete the KB records.
//     - Delete the user's share entries in other KBs.
//     - Delete the user record.
//
// Returns an error only if the DB transaction fails.
// ---------------------------------------------------------------------------
func (d *Deleter) DeleteUser(ctx context.Context, userID string) error {
	// Web snapshots in topics that outlive the account change hands first
	// (Atlas#249), so deleting the library below does not take them along.
	if err := d.rehomeSurvivingWebSnapshots(ctx, userID); err != nil {
		return fmt.Errorf("cascade DeleteUser: rehome web snapshots: %w", err)
	}

	// Library files first: user_files.owner_user_id is RESTRICT, and their
	// copies live in KBs this user may not own.
	ufIDs, err := d.userFileIDsByOwner(ctx, userID)
	if err != nil {
		return fmt.Errorf("cascade DeleteUser: fetch library files: %w", err)
	}
	for _, ufID := range ufIDs {
		if err := d.DeleteUserFile(ctx, userID, ufID); err != nil {
			return fmt.Errorf("cascade DeleteUser: library file %s: %w", ufID, err)
		}
	}

	kbIDs, err := d.getKBIDsByUserID(ctx, userID)
	if err != nil {
		return fmt.Errorf("cascade DeleteUser: fetch KBs: %w", err)
	}

	for _, kbID := range kbIDs {
		files, err := d.getFilesByKBID(ctx, kbID)
		if err != nil {
			slog.WarnContext(ctx, "cascade DeleteUser: fetch files for KB (skipping)",
				"kb_id", kbID, "error", err)
			continue
		}
		d.deleteVectorChunksForFiles(ctx, files)
		d.deleteParentChunksForFiles(ctx, files)
		d.dropTabularTablesForFiles(ctx, files)
		d.deleteStorageForFiles(ctx, files)
		d.deleteBM25StatsForKB(ctx, kbID)
	}

	if err := d.deleteUserTransaction(ctx, userID, kbIDs); err != nil {
		return err
	}
	for _, kbID := range kbIDs {
		d.invalidateQueryCache(ctx, kbID, "user_deleted")
	}
	d.purgeAgentResults(ctx)
	return nil
}

// ---------------------------------------------------------------------------
// DeleteGlobalKB removes a global knowledge base and all its assets.
//
// Flow:
//  1. Fetch all files for the KB.
//  2. Delete vector chunks + storage (best-effort).
//  3. In a single transaction: delete editors, shares, files, chats,
//     generated content, KB record.
//
// Returns an error only if the DB transaction fails.
// ---------------------------------------------------------------------------
func (d *Deleter) DeleteGlobalKB(ctx context.Context, kbID string) error {
	files, err := d.getFilesByKBID(ctx, kbID)
	if err != nil {
		return fmt.Errorf("cascade DeleteGlobalKB: fetch files: %w", err)
	}

	d.deleteVectorChunksForFiles(ctx, files)
	d.deleteParentChunksForFiles(ctx, files)
	d.dropTabularTablesForFiles(ctx, files)
	d.deleteStorageForFiles(ctx, files)
	d.deleteBM25StatsForKB(ctx, kbID)

	if err := d.deleteGlobalKBTransaction(ctx, kbID); err != nil {
		return err
	}
	d.invalidateQueryCache(ctx, kbID, "global_kb_deleted")
	d.purgeAgentResults(ctx)
	return nil
}

// ---------------------------------------------------------------------------
// DeleteFiles removes the given files rows and everything indexed for them:
// vector chunks (all dims, incl. RAPTOR nodes), parent chunks, HyPE rows,
// tabular tables, the files rows, KG contribution and — only for rows with
// user_file_id IS NULL — the blob. Query caches of every affected KB are
// invalidated. Best-effort on the non-DB steps; returns an error only if the
// record load or the row delete fails. Unknown ids are skipped silently.
// ---------------------------------------------------------------------------
func (d *Deleter) DeleteFiles(ctx context.Context, fileIDs []string) error {
	return d.DeleteFilesWith(ctx, fileIDs, nil)
}

// DeletedFile is a files row DeleteFilesWith removed.
type DeletedFile struct {
	ID, KbID, Name, Mime string
	UserFileID           *string
}

// DeleteFilesWith is DeleteFiles with inTx run in the transaction that
// deletes the rows: it sees exactly the rows this call removed (one an
// ordinary removal took meanwhile is not among them, and an empty list is
// passed too) and can write alongside them; its error rolls the row delete
// back and is returned. The best-effort index and blob cleanup runs after
// the commit and only for the rows removed, so a rolled-back delete leaves
// the copy whole and searchable. A nil inTx is DeleteFiles.
func (d *Deleter) DeleteFilesWith(ctx context.Context, fileIDs []string, inTx func(ctx context.Context, tx pgx.Tx, deleted []DeletedFile) error) error {
	if len(fileIDs) == 0 {
		return nil
	}
	files, err := d.loadFileRecords(ctx, fileIDs)
	if err != nil {
		return fmt.Errorf("cascade DeleteFiles: load files: %w", err)
	}
	if len(files) == 0 && inTx == nil {
		return nil
	}

	ids := make([]string, len(files))
	for i, f := range files {
		ids[i] = f.ID
	}
	var removed []DeletedFile
	err = pgx.BeginFunc(ctx, d.mainDB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM files WHERE id = ANY($1::uuid[])
			RETURNING id::text, kb_id::text, name, COALESCE(type, ''), user_file_id::text`, ids)
		if err != nil {
			return fmt.Errorf("delete rows: %w", err)
		}
		removed, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeletedFile, error) {
			var f DeletedFile
			err := row.Scan(&f.ID, &f.KbID, &f.Name, &f.Mime, &f.UserFileID)
			return f, err
		})
		if err != nil {
			return fmt.Errorf("delete rows: %w", err)
		}
		if inTx != nil {
			return inTx(ctx, tx, removed)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cascade DeleteFiles: %w", err)
	}

	// Index and blob go after the commit: run before it, a rolled-back row
	// delete (inTx refused, or the delete failed) would leave a copy that
	// still reads completed with nothing indexed. The row being gone is what
	// retires it as a copy donor (FindCopyDonor / DonorStillValid read it).
	// Detached so a client disconnect after the commit cannot skip it.
	cctx := context.WithoutCancel(ctx)
	gone := make(map[string]struct{}, len(removed))
	for _, f := range removed {
		gone[f.ID] = struct{}{}
	}
	cleanup := make([]fileRecord, 0, len(removed))
	for _, f := range files {
		if _, ok := gone[f.ID]; ok {
			cleanup = append(cleanup, f)
		}
	}
	d.deleteVectorChunksForFiles(cctx, cleanup)
	d.deleteParentChunksForFiles(cctx, cleanup)
	d.dropTabularTablesForFiles(cctx, cleanup)
	d.deleteStorageForFiles(cctx, cleanup)

	seen := make(map[string]struct{}, 1)
	for _, f := range removed {
		if d.kgHook != nil {
			d.kgHook.OnFileDeleted(ctx, f.KbID, f.ID)
		}
		if _, ok := seen[f.KbID]; !ok {
			seen[f.KbID] = struct{}{}
			d.invalidateQueryCache(ctx, f.KbID, "file_deleted")
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Internal helpers — DB queries
// ---------------------------------------------------------------------------

func (d *Deleter) getFilesByKBID(ctx context.Context, kbID string) ([]fileRecord, error) {
	rows, err := d.mainDB.Query(ctx,
		`SELECT id, kb_id, storage_path, user_file_id FROM files WHERE kb_id = $1`, kbID)
	if err != nil {
		return nil, fmt.Errorf("query files for kb %s: %w", kbID, err)
	}
	defer rows.Close()

	var files []fileRecord
	for rows.Next() {
		var f fileRecord
		if err := rows.Scan(&f.ID, &f.KbID, &f.StoragePath, &f.UserFileID); err != nil {
			return nil, fmt.Errorf("scan file row: %w", err)
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

func (d *Deleter) loadFileRecords(ctx context.Context, fileIDs []string) ([]fileRecord, error) {
	rows, err := d.mainDB.Query(ctx,
		`SELECT id, kb_id, storage_path, user_file_id FROM files WHERE id = ANY($1::uuid[])`, fileIDs)
	if err != nil {
		return nil, fmt.Errorf("query files: %w", err)
	}
	defer rows.Close()

	var files []fileRecord
	for rows.Next() {
		var f fileRecord
		if err := rows.Scan(&f.ID, &f.KbID, &f.StoragePath, &f.UserFileID); err != nil {
			return nil, fmt.Errorf("scan file row: %w", err)
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

// ErrUserFileNotFound means the library file does not exist for this owner
// (missing, malformed id, or another owner's file).
var ErrUserFileNotFound = errors.New("user file not found")

// DeleteUserFile removes a library file and every KB copy of it: each copy
// gets the full per-file cleanup (DeleteFiles), then the user_files row and
// the blob go. ownerID scopes the lookup — another owner's id is
// ErrUserFileNotFound. Returns an error if any KB copy's row delete failed
// (the user_files row is then left in place, so a retry can finish).
func (d *Deleter) DeleteUserFile(ctx context.Context, ownerID, userFileID string) error {
	if _, err := uuid.Parse(userFileID); err != nil {
		return ErrUserFileNotFound
	}
	if _, err := uuid.Parse(ownerID); err != nil {
		return ErrUserFileNotFound
	}
	var storagePath string
	err := d.mainDB.QueryRow(ctx,
		`SELECT storage_path FROM user_files WHERE id = $1::uuid AND owner_user_id = $2::uuid`,
		userFileID, ownerID).Scan(&storagePath)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUserFileNotFound
	}
	if err != nil {
		return fmt.Errorf("cascade DeleteUserFile: load: %w", err)
	}

	rows, err := d.mainDB.Query(ctx, `SELECT id::text FROM files WHERE user_file_id = $1::uuid`, userFileID)
	if err != nil {
		return fmt.Errorf("cascade DeleteUserFile: list copies: %w", err)
	}
	copyIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("cascade DeleteUserFile: scan copies: %w", err)
	}
	if len(copyIDs) > 0 {
		if err := d.DeleteFiles(ctx, copyIDs); err != nil {
			return fmt.Errorf("cascade DeleteUserFile: delete copies: %w", err)
		}
	}

	// The rows that hang off the file and the file's row go in one
	// transaction, so a failure never leaves the file without its run.
	err = pgx.BeginFunc(ctx, d.mainDB, func(tx pgx.Tx) error {
		// Links to chat messages first (migration 0090; the FK cascades too,
		// but the delete does not lean on it). A message keeps its text; the
		// file just stops being its attachment.
		if _, err := tx.Exec(ctx,
			`DELETE FROM message_attachments WHERE user_file_id = $1::uuid`, userFileID); err != nil {
			return fmt.Errorf("delete message links: %w", err)
		}
		// The research run that wrote it (migration 0133; its FK cascades,
		// and a run that names it as the earlier version sets null, but the
		// delete does not lean on either).
		for _, q := range researchRunsOfUserFile {
			if _, err := tx.Exec(ctx, q, userFileID); err != nil {
				return fmt.Errorf("research runs: %w", err)
			}
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM user_files WHERE id = $1::uuid AND owner_user_id = $2::uuid`, userFileID, ownerID); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cascade DeleteUserFile: %w", err)
	}

	d.deleteUserFileObjects(ctx, ownerID, userFileID, storagePath)
	return nil
}

// DeleteChatAttachment removes a chat-scoped user file (migration 0090) only
// if no message, KB copy, library chat or live code checkpoint references it. A non-zero
// staleBefore additionally requires updated_at < staleBefore (the pending
// sweep's grace). It reports whether the file was deleted.
//
// Unlike DeleteUserFile it never touches a KB copy or a message link: the
// check and the row delete share one transaction that holds the row lock
// first, so a message, KB copy or library promotion that races it either
// committed before the check (and keeps the file) or blocks on the lock and
// fails its FK afterwards. A check followed by DeleteUserFile could delete a
// file that had just been sent or promoted, with its KB copies.
func (d *Deleter) DeleteChatAttachment(ctx context.Context, ownerID, userFileID string, staleBefore time.Time) (bool, error) {
	if _, err := uuid.Parse(userFileID); err != nil {
		return false, nil
	}
	if _, err := uuid.Parse(ownerID); err != nil {
		return false, nil
	}
	tx, err := d.mainDB.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("cascade DeleteChatAttachment: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// Lock first, check second: the reference check is its own statement, so
	// under READ COMMITTED it sees every reference committed before the lock
	// was granted, and later FK inserts wait on the lock.
	var storagePath string
	err = tx.QueryRow(ctx, `
		SELECT storage_path FROM user_files
		 WHERE id = $1::uuid AND owner_user_id = $2::uuid AND scope = 'chat'
		   AND ($3::timestamptz IS NULL OR updated_at < $3::timestamptz)
		   FOR UPDATE`,
		userFileID, ownerID, nullableTime(staleBefore)).Scan(&storagePath)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cascade DeleteChatAttachment: lock: %w", err)
	}
	var referenced bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM message_attachments WHERE user_file_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM files WHERE user_file_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM chat_file_refs WHERE user_file_id = $1::uuid)
		    OR EXISTS (SELECT 1 FROM agent_pending_code_outputs WHERE user_id = $2 AND user_file_id = $1::uuid)`,
		userFileID, ownerID).Scan(&referenced); err != nil {
		return false, fmt.Errorf("cascade DeleteChatAttachment: check references: %w", err)
	}
	if referenced {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_files WHERE id = $1::uuid`, userFileID); err != nil {
		return false, fmt.Errorf("cascade DeleteChatAttachment: delete row: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("cascade DeleteChatAttachment: commit: %w", err)
	}
	d.deleteUserFileObjects(ctx, ownerID, userFileID, storagePath)
	return true, nil
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// deleteUserFileObjects removes a deleted user file's blob and parse cache.
// Best-effort and after the row: an orphan blob is cheaper than a row
// pointing at nothing. Detached so a client disconnect cannot skip it.
func (d *Deleter) deleteUserFileObjects(ctx context.Context, ownerID, userFileID, storagePath string) {
	bctx := context.WithoutCancel(ctx)
	if storagePath != "" {
		if err := d.storage.DeleteFile(bctx, storagePath); err != nil {
			observability.RecordCascadeDeletionError(observability.CascadeResourceStorage)
			slog.WarnContext(bctx, "cascade: delete library blob (best-effort) — orphan object possible",
				"path", storagePath, "user_file_id", userFileID, "error", err)
		}
	}
	// The parse cache (P2-R1) lives next to the blob and dies with it.
	if err := d.storage.DeleteDirectory(bctx, libpaths.ParseCacheDir(ownerID, userFileID)); err != nil {
		observability.RecordCascadeDeletionError(observability.CascadeResourceStorage)
		slog.WarnContext(bctx, "cascade: delete library parse cache (best-effort) — orphan objects possible",
			"user_file_id", userFileID, "error", err)
	}
}

func (d *Deleter) userFileIDsByOwner(ctx context.Context, ownerID string) ([]string, error) {
	rows, err := d.mainDB.Query(ctx, `SELECT id::text FROM user_files WHERE owner_user_id = $1::uuid`, ownerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (d *Deleter) getKBIDsByUserID(ctx context.Context, userID string) ([]string, error) {
	rows, err := d.mainDB.Query(ctx,
		`SELECT id FROM knowledge_bases WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("query KBs for user %s: %w", userID, err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan kb id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ---------------------------------------------------------------------------
// Internal helpers — best-effort cleanup
// ---------------------------------------------------------------------------

// beforeVectorDeleteHook is a test seam, called by deleteVectorChunksForFiles
// after the donors are retired and before any vector row is deleted. Always
// nil in production.
var beforeVectorDeleteHook func(ctx context.Context, fileIDs []string)

// retireCopyDonors clears index_fingerprint and bumps progress_updated_at
// (the copy-mode donor generation token) on rows about to lose their index.
// Copy mode (internal/worker) picks donors by fingerprint and re-checks the
// token after copying, so without this a copy racing the delete could map a
// half- or fully-deleted donor index and stamp it completed. Best-effort and
// before every vector delete: the rows themselves go later, in the caller's
// main-DB delete.
func (d *Deleter) retireCopyDonors(ctx context.Context, ids []string) {
	if d.mainDB == nil || len(ids) == 0 {
		return
	}
	if _, err := d.mainDB.Exec(ctx,
		`UPDATE files SET index_fingerprint = NULL, progress_updated_at = NOW() WHERE id = ANY($1::uuid[])`, ids); err != nil {
		slog.WarnContext(ctx, "cascade: retire copy donors (best-effort) — a racing copy may read a deleted index",
			"file_count", len(ids), "error", err)
	}
}

// deleteVectorChunksForFiles is the first index-destroying step of every
// delete path (DeleteFiles, DeleteKB, DeleteUser, DeleteGlobalKB), so it
// retires the files as copy donors first.
func (d *Deleter) deleteVectorChunksForFiles(ctx context.Context, files []fileRecord) {
	if len(files) == 0 {
		return
	}
	ids := make([]string, len(files))
	for i, f := range files {
		ids[i] = f.ID
	}
	d.retireCopyDonors(ctx, ids)
	if beforeVectorDeleteHook != nil {
		beforeVectorDeleteHook(ctx, ids)
	}
	if err := d.chunkService.DeleteChunksByFileIDsAllDims(ctx, ids); err != nil {
		observability.RecordCascadeDeletionError(observability.CascadeResourceVector)
		slog.WarnContext(ctx, "cascade: delete vector chunks (best-effort) — orphan chunks possible",
			"file_count", len(ids), "error", err)
	}
	if d.hype != nil {
		dims, derr := d.chunkService.ListChunkTableDimensions(ctx)
		if derr != nil {
			slog.WarnContext(ctx, "cascade: list dims for hype cleanup failed (best-effort)", "error", derr)
		} else if err := d.hype.DeleteByFileIDsAllDims(ctx, ids, dims); err != nil {
			slog.WarnContext(ctx, "cascade: delete hype rows (best-effort) — orphan rows possible",
				"file_count", len(ids), "error", err)
		}
	}
}

// deleteParentChunksForFiles removes parent-chunk rows (no bulk API, so one
// call per file). Best-effort.
func (d *Deleter) deleteParentChunksForFiles(ctx context.Context, files []fileRecord) {
	for _, f := range files {
		if err := d.chunkService.DeleteParentChunksByFileID(ctx, f.ID); err != nil {
			observability.RecordCascadeDeletionError(observability.CascadeResourceVector)
			slog.WarnContext(ctx, "cascade: delete parent chunks (best-effort) — orphan rows possible",
				"file_id", f.ID, "error", err)
		}
	}
}

// deleteBM25StatsForKB removes the BM25 stats rows (both tables, both arms,
// every dim) for a KB that is being deleted outright. Best-effort like
// deleteVectorChunksForFiles's HyPE cleanup: a bad kbID or a listing/delete
// failure is logged, not fatal — orphaned stats rows are harmless (they key
// on kb_id but carry no FK back to knowledge_bases) and the next stale-KB
// maintenance sweep would just refresh them again if the id were reused,
// which cannot happen since kbID is a UUID.
func (d *Deleter) deleteBM25StatsForKB(ctx context.Context, kbID string) {
	if d.vectorDB == nil {
		return
	}
	id, err := uuid.Parse(kbID)
	if err != nil {
		slog.WarnContext(ctx, "cascade: skip bm25 stats cleanup (invalid kb id)", "kb_id", kbID, "error", err)
		return
	}
	dims, err := d.chunkService.ListChunkTableDimensions(ctx)
	if err != nil {
		slog.WarnContext(ctx, "cascade: list dims for bm25 stats cleanup failed (best-effort)", "error", err)
		return
	}
	if err := vector.DeleteBM25StatsForKB(ctx, d.vectorDB, id, dims); err != nil {
		slog.WarnContext(ctx, "cascade: delete bm25 stats rows (best-effort) — orphan rows possible",
			"kb_id", kbID, "error", err)
	}
}

// dropTabularTablesForFiles drops the per-sheet tables + catalog rows a file
// owns. Best-effort: a failure is logged, not fatal (mirrors the vector-chunk
// cleanup). tabular_catalog rows also cascade via the file FK, but the
// physical tables must be dropped explicitly (DDL is not FK-driven).
func (d *Deleter) dropTabularTablesForFiles(ctx context.Context, files []fileRecord) {
	m := tabular.NewMaterializer(d.mainDB)
	for _, f := range files {
		if err := m.DropTablesForFile(ctx, f.ID); err != nil {
			slog.WarnContext(ctx, "cascade: drop tabular tables (best-effort)",
				"file_id", f.ID, "error", err)
		}
	}
}

// purgeAgentResults deletes the saved agent results of the chats that went
// (harness_saved_results sets chat_id NULL then). Best-effort: the worker's
// hourly sweep does the same.
func (d *Deleter) purgeAgentResults(ctx context.Context) {
	if d.storage == nil || d.mainDB == nil {
		return
	}
	if _, err := agentresults.New(d.mainDB, d.storage).Purge(ctx); err != nil {
		slog.WarnContext(ctx, "cascade: purge saved agent results", "error", err)
	}
}

func (d *Deleter) deleteStorageForFiles(ctx context.Context, files []fileRecord) {
	for _, f := range files {
		if f.UserFileID != nil {
			// Shared library blob: only DeleteUserFile may remove it.
			continue
		}
		if f.StoragePath == nil || *f.StoragePath == "" {
			continue
		}
		if err := d.storage.DeleteFile(ctx, *f.StoragePath); err != nil {
			observability.RecordCascadeDeletionError(observability.CascadeResourceStorage)
			slog.WarnContext(ctx, "cascade: delete storage file (best-effort) — orphan object possible",
				"path", *f.StoragePath, "error", err)
		}
	}
}

// ---------------------------------------------------------------------------
// Internal helpers — DB transactions
// ---------------------------------------------------------------------------

// The agent chat's ADK state lives under app name 'agentchat' (chat's
// agentChatApp) with session id / run thread_id = the chat id, without an
// FK to chats; these delete it for the chats a transaction is about to
// delete. The chat store and kbmembers.LeaveKB carry their own variants.
const (
	// Children of the glossaries a user owns, selected through the owner row,
	// so they must run before that row (and the glossary) is deleted.
	// A global glossary is everyone's reference (the JLU dictionary is one), so
	// deleting its owner's account hands it on instead of deleting it: the
	// owner row is demoted to admin (the row goes with the user's memberships
	// below), then the glossary's oldest other admin becomes owner, else the
	// oldest active superadmin. Without either it stays owner-less: readable
	// by everyone, and migrate.Seed names an owner for the JLU dictionary.
	// The owned-glossary steps that follow then no longer see it.
	globalGlossaryOwnerDemote  = `UPDATE glossary_members SET role = 'admin' WHERE user_id = $1 AND role = 'owner' AND glossary_id IN (SELECT id FROM glossaries WHERE visibility = 'global')`
	globalGlossaryAdminPromote = `
UPDATE glossary_members m SET role = 'owner'
FROM (
  SELECT DISTINCT ON (a.glossary_id) a.glossary_id, a.user_id
  FROM glossary_members a
  JOIN glossaries g ON g.id = a.glossary_id AND g.visibility = 'global'
  WHERE a.role = 'admin' AND a.user_id <> $1
    AND EXISTS (SELECT 1 FROM glossary_members me WHERE me.glossary_id = a.glossary_id AND me.user_id = $1)
    AND NOT EXISTS (SELECT 1 FROM glossary_members o WHERE o.glossary_id = a.glossary_id AND o.role = 'owner')
  ORDER BY a.glossary_id, a.created_at, a.user_id
) s
WHERE m.glossary_id = s.glossary_id AND m.user_id = s.user_id`
	globalGlossarySuperadminOwner = `
INSERT INTO glossary_members (glossary_id, user_id, role)
SELECT g.id, u.id, 'owner'
FROM glossaries g
CROSS JOIN LATERAL (
  SELECT id FROM users
  WHERE role = 'superadmin' AND disabled_at IS NULL AND id <> $1
  ORDER BY created_at, id LIMIT 1
) u
WHERE g.visibility = 'global'
  AND EXISTS (SELECT 1 FROM glossary_members me WHERE me.glossary_id = g.id AND me.user_id = $1)
  AND NOT EXISTS (SELECT 1 FROM glossary_members o WHERE o.glossary_id = g.id AND o.role = 'owner')
ON CONFLICT (glossary_id, user_id) DO UPDATE SET role = 'owner'`
	ownedGlossaryRedemptions    = `DELETE FROM glossary_invite_redemptions WHERE link_id IN (SELECT l.id FROM glossary_invite_links l JOIN glossary_members m ON m.glossary_id = l.glossary_id AND m.user_id = $1 AND m.role = 'owner')`
	ownedGlossaryLinks          = `DELETE FROM glossary_invite_links WHERE glossary_id IN (SELECT glossary_id FROM glossary_members WHERE user_id = $1 AND role = 'owner')`
	ownedGlossaryPendingInvites = `DELETE FROM glossary_pending_invites WHERE glossary_id IN (SELECT glossary_id FROM glossary_members WHERE user_id = $1 AND role = 'owner')`
	adkSessionsOfKBChats        = `DELETE FROM adk_sessions WHERE app_name = 'agentchat' AND id IN (SELECT id::text FROM chats WHERE kb_id = $1)`
	agentRunsOfKBChats          = `DELETE FROM agent_runs WHERE app_name = 'agentchat' AND thread_id IN (SELECT id::text FROM chats WHERE kb_id = $1)`
	adkSessionsOfKBsChats       = `DELETE FROM adk_sessions WHERE app_name = 'agentchat' AND id IN (SELECT id::text FROM chats WHERE kb_id = ANY($1::uuid[]))`
	agentRunsOfKBsChats         = `DELETE FROM agent_runs WHERE app_name = 'agentchat' AND thread_id IN (SELECT id::text FROM chats WHERE kb_id = ANY($1::uuid[]))`

	// Chat attachment links (migration 0090) of the KB's chats. They would
	// also go with the messages (ON DELETE CASCADE); listed so the delete
	// does not lean on it. The chat-scoped user files they pointed at are
	// left for the userfiles pending sweep, which removes them with blob and
	// caches.
	attachmentsOfKBChats  = `DELETE FROM message_attachments WHERE message_id IN (SELECT m.id FROM messages m JOIN chats c ON c.id = m.chat_id WHERE c.kb_id = $1)`
	attachmentsOfKBsChats = `DELETE FROM message_attachments WHERE message_id IN (SELECT m.id FROM messages m JOIN chats c ON c.id = m.chat_id WHERE c.kb_id = ANY($1::uuid[]))`
)

// The agent workspaces (migration 0151) of chats about to be deleted. The
// subquery locks the chats first: an agent writing a file holds its chat's row
// and then the file's, and the other order could deadlock with it.
const (
	workspacesOfKBChats   = `DELETE FROM harness_workspace_files WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = $1 FOR UPDATE)`
	workspacesOfKBsChats  = `DELETE FROM harness_workspace_files WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = ANY($1::uuid[]) FOR UPDATE)`
	workspacesOfUserChats = `DELETE FROM harness_workspace_files WHERE chat_id IN (SELECT id FROM chats WHERE user_id = $1 FOR UPDATE)`
)

// reviewsOfDeletedUser deletes the user's expert reviews and moves every
// proposal waiting for reviews whose last open review was one of them back
// to "in review", as kbpublication's reopenWhenReviewsEnded does when a
// review ends. Both parts read one snapshot, so the "none left open" check
// leaves the user's own (just deleted) reviews out by hand. The proposals
// are locked at the start of the transaction (userDeleteSteps).
const reviewsOfDeletedUser = `WITH gone AS (
	DELETE FROM kb_publication_reviews WHERE reviewer_id = $1 RETURNING proposal_id, ended_at
)
UPDATE kb_publication_proposals p SET status = 'in_review', updated_at = now()
WHERE p.id IN (SELECT proposal_id FROM gone WHERE ended_at IS NULL)
  AND p.status = 'review_requested'
  AND NOT EXISTS (SELECT 1 FROM kb_publication_reviews r
                  WHERE r.proposal_id = p.id AND r.ended_at IS NULL AND r.reviewer_id <> $1)`

// researchRunsOfUserFile ($1 = a library file about to be deleted): the
// run that wrote it goes, a run that named it as the earlier version
// forgets it (migration 0133).
var researchRunsOfUserFile = []string{
	`DELETE FROM research_runs WHERE user_file_id = $1::uuid`,
	`UPDATE research_runs SET replaces_user_file_id = NULL WHERE replaces_user_file_id = $1::uuid`,
}

// txStep is one parameterised statement run inside a cascade transaction.
type txStep struct {
	sql  string
	args []any
}

// runSteps executes each step inside a single transaction, rolling back on
// the first error. Steps must be ordered so FK dependencies are satisfied.
func (d *Deleter) runSteps(ctx context.Context, label string, steps []txStep) error {
	return pgxutil.WithTx(ctx, d.mainDB, func(tx pgx.Tx) error {
		for _, step := range steps {
			if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
				return fmt.Errorf("%s exec %q: %w", label, step.sql, err)
			}
		}
		return nil
	})
}

func (d *Deleter) deleteKBTransaction(ctx context.Context, kbID string) error {
	return d.runSteps(ctx, "deleteKBTransaction", kbDeleteSteps(kbID))
}

// kbDeleteSteps lists the statements of the private-KB delete transaction,
// in execution order.
func kbDeleteSteps(kbID string) []txStep {
	return []txStep{
		{`DELETE FROM files WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM file_replacements WHERE kb_id = $1`, []any{kbID}},
		// Agent chat (app 'agentchat'): its ADK session id and its runs'
		// thread_id are the chat id; adk_events cascade from adk_sessions.
		// Neither has a chats FK, so they go before the chats.
		{adkSessionsOfKBChats, []any{kbID}},
		{agentRunsOfKBChats, []any{kbID}},
		{attachmentsOfKBChats, []any{kbID}},
		{workspacesOfKBChats, []any{kbID}},
		{`DELETE FROM agent_chat_topics WHERE kb_id = $1`, []any{kbID}}, // migration 0157
		{`DELETE FROM chat_read_state WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM chat_turns WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM chats WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM generated_content WHERE kb_id = $1`, []any{kbID}},
		// A research run's report is a library file that outlives the topic,
		// and so does the run as its metadata (migration 0133).
		{`UPDATE research_runs SET kb_id = NULL WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM knowledge_base_shares WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM global_kb_editors WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_members WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_invite_link_redemptions WHERE link_id IN (SELECT id FROM kb_invite_links WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM kb_invite_links WHERE kb_id = $1`, []any{kbID}},
		// Legacy rows remain until a follow-up migration drops the table.
		{`DELETE FROM kb_subscriptions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_category_links WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_settings_versions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM notifications WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_favorites WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_user_category_links WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_publication_reviews WHERE proposal_id IN (SELECT id FROM kb_publication_proposals WHERE kb_id = $1)`, []any{kbID}}, // migration 0136
		{`DELETE FROM kb_publication_proposals WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_ratings WHERE kb_id = $1`, []any{kbID}},
		// After the chats: a resolution still referenced by a message would
		// be set NULL there first.
		{`DELETE FROM kb_feedback_snapshots WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_feedback_resolutions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM knowledge_bases WHERE id = $1`, []any{kbID}},
	}
}

func (d *Deleter) deleteUserTransaction(ctx context.Context, userID string, kbIDs []string) error {
	return d.runSteps(ctx, "deleteUserTransaction", userDeleteSteps(userID, kbIDs))
}

// userDeleteSteps lists the statements of the user-delete transaction, in
// execution order.
func userDeleteSteps(userID string, kbIDs []string) []txStep {
	steps := make([]txStep, 0, 40)
	// Publication proposals the user has an open expert review on, locked
	// first and in kbpublication's order — the topic, then the proposal
	// (kbpublication.lockTopicThenOpen) — so deleting the review below
	// cannot race a recommendation, a request or the sweep, and the proposal
	// it was the last open review of moves back to "in review" with it
	// (reviewsOfDeletedUser). Without that the proposal would wait in
	// "review requested" for good: the sweep finds proposals only through
	// open reviews.
	steps = append(steps,
		txStep{`SELECT 1 FROM knowledge_bases WHERE id IN (
			SELECT p.kb_id FROM kb_publication_proposals p JOIN kb_publication_reviews r ON r.proposal_id = p.id
			WHERE r.reviewer_id = $1 AND r.ended_at IS NULL)
			ORDER BY id FOR NO KEY UPDATE`, []any{userID}},
		txStep{`SELECT 1 FROM kb_publication_proposals WHERE id IN (
			SELECT proposal_id FROM kb_publication_reviews WHERE reviewer_id = $1 AND ended_at IS NULL)
			ORDER BY id FOR UPDATE`, []any{userID}},
	)
	if len(kbIDs) > 0 {
		steps = append(steps,
			txStep{`DELETE FROM files WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM file_replacements WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{adkSessionsOfKBsChats, []any{kbIDs}},
			txStep{agentRunsOfKBsChats, []any{kbIDs}},
			txStep{attachmentsOfKBsChats, []any{kbIDs}},
			txStep{workspacesOfKBsChats, []any{kbIDs}},
			txStep{`DELETE FROM agent_chat_topics WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}}, // migration 0157
			txStep{`DELETE FROM chat_read_state WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = ANY($1::uuid[]))`, []any{kbIDs}},
			txStep{`DELETE FROM chat_turns WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = ANY($1::uuid[]))`, []any{kbIDs}},
			txStep{`DELETE FROM chats WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM generated_content WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`UPDATE research_runs SET kb_id = NULL WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM knowledge_base_shares WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM global_kb_editors WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_members WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_invite_link_redemptions WHERE link_id IN (SELECT id FROM kb_invite_links WHERE kb_id = ANY($1::uuid[]))`, []any{kbIDs}},
			txStep{`DELETE FROM kb_invite_links WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_subscriptions WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_category_links WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_settings_versions WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM notifications WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_favorites WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_user_category_links WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_publication_reviews WHERE proposal_id IN (SELECT id FROM kb_publication_proposals WHERE kb_id = ANY($1::uuid[]))`, []any{kbIDs}},
			txStep{`DELETE FROM kb_publication_proposals WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_ratings WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_feedback_snapshots WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM kb_feedback_resolutions WHERE kb_id = ANY($1::uuid[])`, []any{kbIDs}},
			txStep{`DELETE FROM knowledge_bases WHERE user_id = $1`, []any{userID}},
		)
	}
	// Remove user's share/membership entries in KBs they don't own, then the
	// user itself.
	steps = append(steps,
		txStep{`DELETE FROM knowledge_base_shares WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM kb_members WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM kb_subscriptions WHERE user_id = $1`, []any{userID}},
		// Invite-link redemptions the user made (migration 0087).
		txStep{`DELETE FROM kb_invite_link_redemptions WHERE user_id = $1`, []any{userID}},
		// Per-user topic filters (migration 0086). Links before categories,
		// so no step leans on the composite FK's ON DELETE CASCADE.
		txStep{`DELETE FROM kb_favorites WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM kb_user_category_links WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM kb_user_categories WHERE user_id = $1`, []any{userID}},
		// The user's topic order (migration 0103). Its kb_ids carry no FK, so
		// a KB delete leaves them; the views ignore ids they do not list.
		txStep{`DELETE FROM kb_user_order WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM user_policy_acceptances WHERE user_id = $1`, []any{userID}},
		// Topic publication and group feedback (migration 0136): the user's
		// ratings and expert reviews go; proposals, decisions and
		// resolutions they made stay without the person (the FKs are
		// ON DELETE SET NULL, written out here as for every user FK).
		txStep{`DELETE FROM kb_ratings WHERE user_id = $1`, []any{userID}},
		txStep{reviewsOfDeletedUser, []any{userID}},
		txStep{`UPDATE kb_publication_reviews SET requested_by = NULL WHERE requested_by = $1`, []any{userID}},
		txStep{`UPDATE kb_publication_proposals SET proposed_by = NULL WHERE proposed_by = $1`, []any{userID}},
		txStep{`UPDATE kb_publication_proposals SET assigned_admin = NULL WHERE assigned_admin = $1`, []any{userID}},
		txStep{`UPDATE kb_publication_proposals SET decided_by = NULL WHERE decided_by = $1`, []any{userID}},
		txStep{`UPDATE kb_feedback_snapshots SET user_id = NULL, named = false WHERE user_id = $1`, []any{userID}},
		txStep{`UPDATE kb_feedback_resolutions SET resolved_by = NULL WHERE resolved_by = $1`, []any{userID}},
		// The user's notifications and delivery preferences (migration 0109);
		// entries they caused elsewhere keep their text and lose the actor.
		txStep{`DELETE FROM notifications WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM notifications_withdrawn WHERE user_id = $1`, []any{userID}}, // migration 0110
		txStep{`UPDATE notifications SET actor_id = NULL WHERE actor_id = $1`, []any{userID}},
		txStep{`DELETE FROM harness_plugin_preferences WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM notification_preferences WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM notification_email_verifications WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM chat_read_state WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM chat_turns WHERE user_id = $1`, []any{userID}},
		// The user's sections of the chat history (migration 0105). Their
		// chats go with the user elsewhere in this transaction; a chat's
		// section_id is ON DELETE SET NULL either way.
		txStep{`DELETE FROM chat_sections WHERE user_id = $1`, []any{userID}},
		// ADK sessions (user_id is TEXT, migration 0082): adk_events cascade
		// from adk_sessions via FK, agent_runs cascade via their users FK.
		// adk_app_states is app-wide and untouched.
		txStep{`DELETE FROM adk_sessions WHERE user_id = $1`, []any{userID}},
		// Locks the user's chats, so after the sessions, as a chat delete does.
		txStep{workspacesOfUserChats, []any{userID}},
		txStep{`DELETE FROM adk_user_states WHERE user_id = $1`, []any{userID}},
		// Password setup links (migration 0111) go with the users row through
		// ON DELETE CASCADE, deliberately without a step of their own: every
		// writer locks the user row before its links, and a step here would
		// lock the links first and deadlock against a password setup.
		// created_by is ON DELETE SET NULL, so links the user issued stay.
		// Translator glossaries (migration 0114). A global glossary the user
		// owns is handed on (see globalGlossaryOwnerDemote). The private ones
		// the user owns go with their invite links and pending invites; the
		// member rows of those glossaries follow with the glossary row. Then
		// the user's own memberships in glossaries of others and their
		// redemptions.
		txStep{globalGlossaryOwnerDemote, []any{userID}},
		txStep{globalGlossaryAdminPromote, []any{userID}},
		txStep{globalGlossarySuperadminOwner, []any{userID}},
		txStep{ownedGlossaryRedemptions, []any{userID}},
		txStep{ownedGlossaryLinks, []any{userID}},
		txStep{ownedGlossaryPendingInvites, []any{userID}},
		txStep{`DELETE FROM glossaries WHERE id IN (SELECT glossary_id FROM glossary_members WHERE user_id = $1 AND role = 'owner')`, []any{userID}},
		txStep{`DELETE FROM glossary_invite_redemptions WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM glossary_members WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM user_file_folders WHERE owner_user_id = $1`, []any{userID}},
		// The user's research runs (migration 0133); their reports went with
		// the library files above.
		txStep{`DELETE FROM research_runs WHERE user_id = $1`, []any{userID}},
		txStep{`DELETE FROM users WHERE id = $1`, []any{userID}},
	)
	return steps
}

func (d *Deleter) deleteGlobalKBTransaction(ctx context.Context, kbID string) error {
	return d.runSteps(ctx, "deleteGlobalKBTransaction", globalKBDeleteSteps(kbID))
}

// globalKBDeleteSteps lists the statements of the public-KB delete
// transaction, in execution order.
func globalKBDeleteSteps(kbID string) []txStep {
	return []txStep{
		{`DELETE FROM global_kb_editors WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM knowledge_base_shares WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_members WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_invite_link_redemptions WHERE link_id IN (SELECT id FROM kb_invite_links WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM kb_invite_links WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_subscriptions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_category_links WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_settings_versions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM notifications WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_favorites WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_user_category_links WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM files WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM file_replacements WHERE kb_id = $1`, []any{kbID}},
		// Agent chat (app 'agentchat'): its ADK session id and its runs'
		// thread_id are the chat id; adk_events cascade from adk_sessions.
		// Neither has a chats FK, so they go before the chats.
		{adkSessionsOfKBChats, []any{kbID}},
		{agentRunsOfKBChats, []any{kbID}},
		{attachmentsOfKBChats, []any{kbID}},
		{workspacesOfKBChats, []any{kbID}},
		{`DELETE FROM agent_chat_topics WHERE kb_id = $1`, []any{kbID}}, // migration 0157
		{`DELETE FROM chat_read_state WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM chat_turns WHERE chat_id IN (SELECT id FROM chats WHERE kb_id = $1)`, []any{kbID}},
		{`DELETE FROM chats WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM generated_content WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_publication_reviews WHERE proposal_id IN (SELECT id FROM kb_publication_proposals WHERE kb_id = $1)`, []any{kbID}}, // migration 0136
		{`DELETE FROM kb_publication_proposals WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_ratings WHERE kb_id = $1`, []any{kbID}},
		// After the chats: a resolution still referenced by a message would
		// be set NULL there first.
		{`DELETE FROM kb_feedback_snapshots WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM kb_feedback_resolutions WHERE kb_id = $1`, []any{kbID}},
		{`DELETE FROM knowledge_bases WHERE id = $1 AND visibility = 'public'`, []any{kbID}},
	}
}

// DeleteUserFileIfUnused deletes a library file only when no topic holds a
// copy of it and no conversation uses it (a chat attachment, a library chat,
// an Open WebUI handle), checked and deleted in one transaction: the row lock
// blocks a concurrent add of a reference (its foreign key needs a share lock
// on the row), so a topic or chat that takes the file meanwhile keeps it.
// Unlike deleteUserFileIfUnreferenced it ignores the version lineage
// (file_replacements, replaces_id): a finished replace deletes the old
// version on purpose. Returns whether the file was deleted; a missing file
// is not an error (false).
func (d *Deleter) DeleteUserFileIfUnused(ctx context.Context, ownerID, userFileID string) (bool, error) {
	if _, err := uuid.Parse(userFileID); err != nil {
		return false, nil
	}
	if _, err := uuid.Parse(ownerID); err != nil {
		return false, nil
	}
	var storagePath string
	deleted := false
	err := pgx.BeginFunc(ctx, d.mainDB, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT storage_path FROM user_files
			WHERE id = $1::uuid AND owner_user_id = $2::uuid FOR UPDATE`, userFileID, ownerID).Scan(&storagePath)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		// A replace finishes long after its delete intent was set (the new
		// copy's ingest runs in between), so a chat that took the file
		// meanwhile is only seen here.
		var used bool
		if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM files WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM message_attachments WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM chat_file_refs WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM owui_files WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM agent_pending_code_outputs WHERE user_id = $2 AND user_file_id = $1::uuid)`, userFileID, ownerID).Scan(&used); err != nil {
			return fmt.Errorf("check references: %w", err)
		}
		if used {
			return nil
		}
		for _, q := range researchRunsOfUserFile {
			if _, err := tx.Exec(ctx, q, userFileID); err != nil {
				return fmt.Errorf("research runs: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_files WHERE id = $1::uuid`, userFileID); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		deleted = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("cascade DeleteUserFileIfUnused: %w", err)
	}
	if deleted {
		d.deleteUserFileObjects(ctx, ownerID, userFileID, storagePath)
	}
	return deleted, nil
}
