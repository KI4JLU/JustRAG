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
	var oldKB, oldName, oldMime string
	err = s.pool.QueryRow(ctx, `
		SELECT f.user_file_id::text, uf.owner_user_id::text, f.kb_id::text, f.name, COALESCE(f.type, '')
		  FROM files f LEFT JOIN user_files uf ON uf.id = f.user_file_id
		 WHERE f.id = $1::uuid`, *oldCopy).Scan(&oldUF, &owner, &oldKB, &oldName, &oldMime)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("finalize replace: load old copy: %w", err)
	}
	if err == nil {
		if err := s.del.DeleteFiles(ctx, []string{*oldCopy}); err != nil {
			return fmt.Errorf("finalize replace: delete old copy: %w", err)
		}
		// Recorded only once the old copy is gone, so a record never
		// outlives a copy that is still there (a failed delete, then an
		// ordinary removal, must not leave its id readable). The price: a
		// failure between the two loses the record, and that citation
		// reads as a deleted source — as before migration 0111.
		if _, err := s.pool.Exec(ctx, recordReplacementSQL, *oldCopy, oldKB, fileID, oldUF, oldName, oldMime); err != nil {
			return fmt.Errorf("finalize replace: record replacement: %w", err)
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

// recordReplacementSQL writes removed copy $1's file_replacements row (its
// topic $2, the copy $3 that takes its place, the library file $4 whose
// blob it shared, its name $5 and type $6) and points every earlier record
// that led to $1 at $3, so each record names the current copy directly
// (ResolveReplaced reads one row, however many replaces followed).
const recordReplacementSQL = `
	WITH forward AS (
	    UPDATE file_replacements SET new_file_id = $3::uuid WHERE new_file_id = $1::uuid
	)
	INSERT INTO file_replacements (old_file_id, kb_id, new_file_id, old_user_file_id, old_name, old_mime)
	VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6)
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

// ResolveReplaced looks up the removed copy id in file_replacements; nil
// when it was never replaced (a deleted file, a wrong id). The record names
// the current copy directly (recordReplacementSQL forwards older records);
// it counts only while it is still in the same topic.
func (s *PGStore) ResolveReplaced(ctx context.Context, id string) (*Replacement, error) {
	var kbID, name, mimeType string
	var path, current *string
	err := s.pool.QueryRow(ctx, `
		SELECT r.kb_id::text, r.old_name, r.old_mime, NULLIF(uf.storage_path, ''), f.id::text
		  FROM file_replacements r
		  LEFT JOIN user_files uf ON uf.id = r.old_user_file_id
		  LEFT JOIN files f ON f.id = r.new_file_id AND f.kb_id = r.kb_id
		 WHERE r.old_file_id = $1::uuid`, id).Scan(&kbID, &name, &mimeType, &path, &current)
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
// already (another replace targeting the same copy) and no other copy is
// pending to take oldCopy's place (two replaces of one file at once): one
// successor per copy, so an old citation has one current copy. A
// transaction-scoped advisory lock on oldCopy serialises the check with
// the write. Reports whether it marked; false also when newCopy is gone.
func (s *PGStore) MarkPendingReplace(ctx context.Context, newCopy, oldCopy string, deleteOld bool) (bool, error) {
	var marked bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('files.replace:' || $1, 0))`, oldCopy); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		tag, err := tx.Exec(ctx, `UPDATE files SET pending_replace_of = $2::uuid, replace_delete_old = $3
			WHERE id = $1::uuid AND (pending_replace_of IS NULL OR pending_replace_of = $2::uuid)
			  AND NOT EXISTS (SELECT 1 FROM files o WHERE o.pending_replace_of = $2::uuid AND o.id <> $1::uuid)`,
			newCopy, oldCopy, deleteOld)
		if err != nil {
			return err
		}
		marked = tag.RowsAffected() == 1
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("MarkPendingReplace: %w", err)
	}
	return marked, nil
}
