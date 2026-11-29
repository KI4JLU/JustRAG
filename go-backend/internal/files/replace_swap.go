package files

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/logctx"
)

// SwapDeleter is what finishing a replace deletes with (*cascade.Deleter):
// the old copy blob-safely, in a transaction the swap writes its record in,
// and a library file only while nothing uses it.
type SwapDeleter interface {
	DeleteFilesWith(ctx context.Context, fileIDs []string, inTx func(ctx context.Context, tx pgx.Tx, deleted []cascade.DeletedFile) error) error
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
	// The old copy's row goes in one transaction with the swap's record and
	// the cleared mark, so a record exists exactly for a copy this swap
	// removed: a copy an ordinary removal took first is not recorded (its id
	// stays a deleted source), and a failure leaves everything as it was.
	var oldUF, owner *string
	err = s.del.DeleteFilesWith(ctx, []string{*oldCopy}, func(ctx context.Context, tx pgx.Tx, deleted []cascade.DeletedFile) error {
		// The new copy must still be there: removed meanwhile, the swap is
		// abandoned and the old copy stays. (Its mark cannot be checked
		// here: deleting the old copy just set it NULL, the 0110 foreign
		// key. Nor need it be: the mark is cleared only when the old copy
		// goes, and then this delete removed nothing.)
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM files WHERE id = $1::uuid FOR UPDATE`, fileID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSwapSettled
		}
		if err != nil {
			return fmt.Errorf("lock new copy: %w", err)
		}
		// The old copy was gone already (another run finished this swap, or
		// it was removed by hand): nothing to record, and the mark is not
		// this run's to clear — it may belong to a newer swap by now (the
		// foreign key cleared this one's when the old copy went).
		if len(deleted) == 0 {
			return errSwapSettled
		}
		for _, f := range deleted {
			if err := recordReplacement(ctx, tx, f, fileID); err != nil {
				return err
			}
			oldUF = f.UserFileID
		}
		if oldUF != nil {
			if err := tx.QueryRow(ctx, `SELECT owner_user_id::text FROM user_files WHERE id = $1::uuid`, *oldUF).Scan(&owner); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("load old file owner: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE files SET pending_replace_of = NULL, replace_delete_old = false
			WHERE id = $1::uuid`, fileID); err != nil {
			return fmt.Errorf("clear: %w", err)
		}
		return nil
	})
	if errors.Is(err, errSwapSettled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("finalize replace: %w", err)
	}
	if deleteOld && oldUF != nil && owner != nil {
		if _, err := s.del.DeleteUserFileIfUnused(ctx, *owner, *oldUF); err != nil {
			logctx.From(ctx).Warn("finalize replace: delete old library file", "userFileId", *oldUF, "error", err)
		}
	}
	return nil
}

// errSwapSettled rolls a finalizer's transaction back when the swap was
// settled meanwhile: its new copy removed, or its old copy already gone.
var errSwapSettled = errors.New("swap settled meanwhile")

// recordReplacement writes the file_replacements row of old copy f, which
// this transaction deleted, taken over by newCopy. Records of one topic are
// written one at a time (an advisory lock on the topic), and each names the
// latest copy directly: f's own successor if newCopy was itself replaced
// already, and every earlier record that led to f is forwarded to it, so
// ResolveReplaced reads one row however many replaces followed.
func recordReplacement(ctx context.Context, tx pgx.Tx, f cascade.DeletedFile, newCopy string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('files.replace.kb:' || $1, 0))`, f.KbID); err != nil {
		return fmt.Errorf("record replacement: lock: %w", err)
	}
	target := newCopy
	var later string
	err := tx.QueryRow(ctx, `SELECT new_file_id::text FROM file_replacements WHERE old_file_id = $1::uuid`, newCopy).Scan(&later)
	if err == nil {
		target = later
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("record replacement: successor: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE file_replacements SET new_file_id = $2::uuid WHERE new_file_id = $1::uuid`, f.ID, target); err != nil {
		return fmt.Errorf("record replacement: forward: %w", err)
	}
	// The row was deleted in this transaction, so no other record of it
	// can exist; DO NOTHING only guards a replayed id.
	if _, err := tx.Exec(ctx, `
		INSERT INTO file_replacements (old_file_id, kb_id, new_file_id, old_user_file_id, old_name, old_mime)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6)
		ON CONFLICT (old_file_id) DO NOTHING`, f.ID, f.KbID, target, f.UserFileID, f.Name, f.Mime); err != nil {
		return fmt.Errorf("record replacement: insert: %w", err)
	}
	return nil
}

// Replacement is what a removed copy's file_replacements row resolves to
// (ResolveReplaced).
type Replacement struct {
	// KbID is the topic the removed copy was in: access is checked there.
	KbID string
	// CurrentID is the copy that holds its place now, following later
	// replaces; "" when none of them is left in the topic.
	CurrentID string
	// CurrentName and CurrentMime are that copy's name and type: a replace
	// may change the format (a PDF replaced by a Word file).
	CurrentName, CurrentMime string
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
	var path, current, currentName, currentMime *string
	err := s.pool.QueryRow(ctx, `
		SELECT r.kb_id::text, r.old_name, r.old_mime, NULLIF(uf.storage_path, ''), f.id::text, f.name, COALESCE(f.type, '')
		  FROM file_replacements r
		  LEFT JOIN user_files uf ON uf.id = r.old_user_file_id
		  LEFT JOIN files f ON f.id = r.new_file_id AND f.kb_id = r.kb_id
		 WHERE r.old_file_id = $1::uuid`, id).Scan(&kbID, &name, &mimeType, &path, &current, &currentName, &currentMime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ResolveReplaced: %w", err)
	}
	rep := &Replacement{KbID: kbID}
	if current != nil {
		rep.CurrentID = *current
		if currentName != nil {
			rep.CurrentName = *currentName
		}
		if currentMime != nil {
			rep.CurrentMime = *currentMime
		}
	}
	if path != nil {
		rep.Old = &FileInfo{ID: id, KbID: kbID, Name: name, Type: mimeType, StoragePath: path}
	}
	return rep, nil
}

// MarkPendingReplace records that copy newCopy takes the place of oldCopy,
// with the swap's delete intent — only when newCopy has no swap pending
// already (another replace targeting the same copy), no other copy is
// pending to take oldCopy's place (two replaces of one file at once: one
// successor per copy, so an old citation has one current copy), and
// oldCopy is not itself still taking another copy's place (that swap would
// be stranded). A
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
			  AND NOT EXISTS (SELECT 1 FROM files o WHERE o.pending_replace_of = $2::uuid AND o.id <> $1::uuid)
			  AND NOT EXISTS (SELECT 1 FROM files b WHERE b.id = $2::uuid AND b.pending_replace_of IS NOT NULL)`,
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

// PendingReplace reports the copy pending to take oldCopy's place ("" for
// none; files_pending_replace_of_idx) and whether oldCopy is itself still
// pending to take another copy's place.
func (s *PGStore) PendingReplace(ctx context.Context, oldCopy string) (string, bool, error) {
	var successor *string
	var replacing bool
	err := s.pool.QueryRow(ctx, `
		SELECT (SELECT id::text FROM files WHERE pending_replace_of = $1::uuid LIMIT 1),
		       EXISTS (SELECT 1 FROM files WHERE id = $1::uuid AND pending_replace_of IS NOT NULL)`, oldCopy).Scan(&successor, &replacing)
	if err != nil {
		return "", false, fmt.Errorf("PendingReplace: %w", err)
	}
	if successor == nil {
		return "", replacing, nil
	}
	return *successor, replacing, nil
}
