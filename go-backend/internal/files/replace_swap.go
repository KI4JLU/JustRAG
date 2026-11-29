package files

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"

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
// any file.
func (s *SwapFinalizer) FinalizeReplace(ctx context.Context, fileID string) error {
	var oldCopy *string
	var status string
	err := s.pool.QueryRow(ctx, `SELECT pending_replace_of::text, status::text FROM files WHERE id = $1::uuid`, fileID).Scan(&oldCopy, &status)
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
	var deleteAfter bool
	err = s.pool.QueryRow(ctx, `
		SELECT f.user_file_id::text, uf.owner_user_id::text, COALESCE(uf.delete_after_replace, false)
		  FROM files f LEFT JOIN user_files uf ON uf.id = f.user_file_id
		 WHERE f.id = $1::uuid`, *oldCopy).Scan(&oldUF, &owner, &deleteAfter)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("finalize replace: load old copy: %w", err)
	}
	if err == nil {
		if err := s.del.DeleteFiles(ctx, []string{*oldCopy}); err != nil {
			return fmt.Errorf("finalize replace: delete old copy: %w", err)
		}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE files SET pending_replace_of = NULL WHERE id = $1::uuid`, fileID); err != nil {
		return fmt.Errorf("finalize replace: clear: %w", err)
	}
	if deleteAfter && oldUF != nil && owner != nil {
		if _, err := s.del.DeleteUserFileIfUnused(ctx, *owner, *oldUF); err != nil {
			logctx.From(ctx).Warn("finalize replace: delete old library file", "userFileId", *oldUF, "error", err)
		}
	}
	return nil
}

// MarkPendingReplace records that copy newCopy takes the place of oldCopy.
func (s *PGStore) MarkPendingReplace(ctx context.Context, newCopy, oldCopy string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE files SET pending_replace_of = $2::uuid WHERE id = $1::uuid`, newCopy, oldCopy); err != nil {
		return fmt.Errorf("MarkPendingReplace: %w", err)
	}
	return nil
}

// MarkDeleteAfterReplace asks the finalizer to delete the owner's library
// file once no topic uses it.
func (s *PGStore) MarkDeleteAfterReplace(ctx context.Context, ownerID, userFileID string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE user_files SET delete_after_replace = true
		WHERE id = $1::uuid AND owner_user_id = $2::uuid`, userFileID, ownerID); err != nil {
		return fmt.Errorf("MarkDeleteAfterReplace: %w", err)
	}
	return nil
}

// LockLibraryReplace serialises the replaces of one owner (session-level
// advisory lock on a dedicated connection): two replaces of the same file
// must not each act on the same stale list of topics. unlock releases it.
func (s *PGStore) LockLibraryReplace(ctx context.Context, ownerID string) (unlock func(), err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("LockLibraryReplace: acquire: %w", err)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("library-replace:" + ownerID))
	key := int64(h.Sum64())
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		conn.Release()
		return nil, fmt.Errorf("LockLibraryReplace: lock: %w", err)
	}
	return func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, key)
		conn.Release()
	}, nil
}
