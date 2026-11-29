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
