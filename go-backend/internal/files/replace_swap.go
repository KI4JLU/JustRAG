package files

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/logctx"
)

// SwapDeleter is what finishing a replace deletes with (*cascade.Deleter):
// KB copies blob-safely, and a library file only while nothing uses it.
type SwapDeleter interface {
	DeleteFiles(ctx context.Context, fileIDs []string) error
	DeleteUserFileIfUnused(ctx context.Context, ownerID, userFileID string) (bool, error)
}

// SwapFinalizer finishes a replace in one topic once the new copy is indexed
// (migration 0110): it deletes the old copy the new one takes the place of
// (files.pending_replace_of) and, when the user asked for it
// (user_files.delete_after_replace), the old library file once no topic uses
// it. Until then the old copy stays searchable; a new copy whose ingest
// fails never removes it.
type SwapFinalizer struct {
	pool *pgxpool.Pool
	del  SwapDeleter
}

// NewSwapFinalizer wires the finalizer over the main pool.
func NewSwapFinalizer(pool *pgxpool.Pool, del SwapDeleter) *SwapFinalizer {
	return &SwapFinalizer{pool: pool, del: del}
}

// FinalizeReplace finishes the replace pending on copy fileID, if any and if
// that copy is indexed (completed or partial). Idempotent; safe to call for
// any file. The old library file is deleted when this swap asked for it and
// no topic holds it any more — checked after this swap's unlink, so the last
// topic to swap deletes it.
func (s *SwapFinalizer) FinalizeReplace(ctx context.Context, fileID string) error {
	var oldCopy *string
	var status string
	var deleteOld bool
	err := s.pool.QueryRow(ctx, `SELECT pending_replace_of::text, status::text, replace_delete_old
		FROM files WHERE id = $1::uuid`, fileID).Scan(&oldCopy, &status, &deleteOld)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && oldCopy == nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("finalize replace: load: %w", err)
	}
	if status != "completed" && status != "partial" {
		return nil
	}
	var oldUF, owner *string
	err = s.pool.QueryRow(ctx, `
		SELECT f.user_file_id::text, uf.owner_user_id::text
		  FROM files f LEFT JOIN user_files uf ON uf.id = f.user_file_id
		 WHERE f.id = $1::uuid`, *oldCopy).Scan(&oldUF, &owner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("finalize replace: load old copy: %w", err)
	}
	if err == nil {
		// Remember the swap before the old copy goes, so answers that cite
		// it still open (migration 0111, ResolveReplaced).
		if _, err := s.pool.Exec(ctx, recordReplacementSQL, *oldCopy, fileID); err != nil {
			return fmt.Errorf("finalize replace: record replacement: %w", err)
		}
		if err := s.del.DeleteFiles(ctx, []string{*oldCopy}); err != nil {
			return fmt.Errorf("finalize replace: delete old copy: %w", err)
		}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE files SET pending_replace_of = NULL, replace_delete_old = false
		WHERE id = $1::uuid`, fileID); err != nil {
		return fmt.Errorf("finalize replace: clear: %w", err)
	}
	if deleteOld && oldUF != nil && owner != nil {
		if _, err := s.del.DeleteUserFileIfUnused(ctx, *owner, *oldUF); err != nil {
			logctx.From(ctx).Warn("finalize replace: delete old library file", "userFileId", *oldUF, "error", err)
		}
	}
	return nil
}

// recordReplacementSQL writes old copy $1's file_replacements row: the copy
// $2 that takes its place, and the library file whose blob the old copy
// shares, which keeps the old version openable while it exists.
const recordReplacementSQL = `
	INSERT INTO file_replacements (old_file_id, kb_id, new_file_id, old_user_file_id, old_name, old_mime)
	SELECT id, kb_id, $2::uuid, user_file_id, name, COALESCE(type, '')
	  FROM files WHERE id = $1::uuid
	ON CONFLICT (old_file_id) DO UPDATE SET
	    new_file_id = EXCLUDED.new_file_id,
	    old_user_file_id = EXCLUDED.old_user_file_id,
	    old_name = EXCLUDED.old_name,
	    old_mime = EXCLUDED.old_mime,
	    replaced_at = now()`

// Replacement is what a removed copy's file_replacements row resolves to
// (ResolveReplaced).
type Replacement struct {
	// KbID is the topic the removed copy was in: access is checked there.
	KbID string
	// CurrentID is the copy that holds its place now, following later
	// replaces; "" when none of them is left in the topic.
	CurrentID string
	// Old is the cited version itself, served from the older library
	// file's blob; nil once that library file is deleted.
	Old *FileInfo
}

// replacementChainDepth bounds how many later replaces ResolveReplaced
// follows; a chain that long is replaced weekly for months.
const replacementChainDepth = 32

// ResolveReplaced looks up the removed copy id in file_replacements; nil
// when it was never replaced (a deleted file, a wrong id).
func (s *PGStore) ResolveReplaced(ctx context.Context, id string) (*Replacement, error) {
	var kbID, name, mimeType string
	var path, current *string
	err := s.pool.QueryRow(ctx, `
		WITH RECURSIVE chain AS (
		    SELECT new_file_id, 1 AS depth FROM file_replacements WHERE old_file_id = $1::uuid
		    UNION ALL
		    SELECT r.new_file_id, c.depth + 1
		      FROM file_replacements r JOIN chain c ON r.old_file_id = c.new_file_id
		     WHERE c.depth < $2
		)
		SELECT r.kb_id::text, r.old_name, r.old_mime, NULLIF(uf.storage_path, ''),
		       (SELECT f.id::text FROM chain c JOIN files f ON f.id = c.new_file_id AND f.kb_id = r.kb_id
		         ORDER BY c.depth LIMIT 1)
		  FROM file_replacements r
		  LEFT JOIN user_files uf ON uf.id = r.old_user_file_id
		 WHERE r.old_file_id = $1::uuid`, id, replacementChainDepth).Scan(&kbID, &name, &mimeType, &path, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ResolveReplaced: %w", err)
	}
	rep := &Replacement{KbID: kbID}
	if current != nil {
		rep.CurrentID = *current
	}
	if path != nil {
		rep.Old = &FileInfo{ID: id, KbID: kbID, Name: name, Type: mimeType, StoragePath: path}
	}
	return rep, nil
}

// MarkPendingReplace records that copy newCopy takes the place of oldCopy,
// with the swap's delete intent — only when newCopy has no swap pending
// already (another replace targeting the same copy). Reports whether it
// marked; false also when newCopy is gone.
func (s *PGStore) MarkPendingReplace(ctx context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE files SET pending_replace_of = $2::uuid, replace_delete_old = $3
		WHERE id = $1::uuid AND (pending_replace_of IS NULL OR pending_replace_of = $2::uuid)`, newCopy, oldCopy, deleteOld)
	if err != nil {
		return false, fmt.Errorf("MarkPendingReplace: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
