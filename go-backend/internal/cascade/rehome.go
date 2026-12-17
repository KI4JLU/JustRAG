package cascade

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// webOriginsSQL are the files.origin values of fetched web pages (a URL
// import, a crawled or searched page). Their library file belongs to the
// topic's owner (Atlas#241), unlike uploads and texts, which stay with their
// author.
const webOriginsSQL = `('url','crawl')`

// rehomeAttempts bounds how often a move follows a topic whose owner changed
// meanwhile (overlapping transfers).
const rehomeAttempts = 3

// snapshotCopy is one KB copy of a web snapshot that has to change owner.
type snapshotCopy struct {
	FileID       string // files.id (the KB copy)
	UserFileID   string // the current owner's library file
	Name, Mime   string // the KB copy's name and type, never the owner's library name
	Size         int64
	SHA256       string
	StoragePath  string
	Origin       string // the KB copy's origin, url or crawl: the moved library file's origin
	SeparateCopy bool   // defensive: only pasted text makes separate copies today, never a web snapshot
	Busy         bool   // pending or processing: its ingest may still read the old blob
}

// errDuplicateInKB: the topic already holds the new owner's copy of the same
// bytes, so this copy cannot be relinked.
var errDuplicateInKB = errors.New("topic already holds the new owner's copy of these bytes")

// errOwnerChanged: the topic's owner is no longer the move's target.
var errOwnerChanged = errors.New("topic owner changed meanwhile")

// RehomeWebSnapshots gives the web snapshots in kbID that from owns to to,
// the topic's owner after a transfer. Each KB copy is relinked to to's
// library file with the same bytes (an existing one, or a fresh copy of the
// blob, named after the KB copy), and from's file is deleted once nothing
// references it any more. Snapshots from also uses elsewhere stay with from,
// so the copy keeps both sides whole.
//
// A relink only lands while to still owns the topic; when the topic moved on
// meanwhile, the copy follows its current owner. The new owner's quota is not
// checked: the move keeps a surviving topic intact, it is not an upload.
// Copies are handled one by one; it returns how many moved, and an error
// naming how many could not. A copy whose bytes the topic already holds in
// to's library is not an error: it stays with from.
func (d *Deleter) RehomeWebSnapshots(ctx context.Context, kbID, from, to string) (int, error) {
	return d.rehome(ctx, kbID, from, to, false)
}

// rehome moves kbID's web snapshots of from to to. public: to is the heir of
// an ownerless public topic, and a relink requires the topic to stay
// ownerless; otherwise it requires to to own it.
func (d *Deleter) rehome(ctx context.Context, kbID, from, to string, public bool) (int, error) {
	if from == to {
		return 0, nil
	}
	for _, id := range []string{kbID, from, to} {
		if _, err := uuid.Parse(id); err != nil {
			return 0, fmt.Errorf("cascade RehomeWebSnapshots: invalid id %q", id)
		}
	}
	copies, err := d.webSnapshotCopies(ctx, kbID, from)
	if err != nil {
		return 0, err
	}
	moved, failed := 0, 0
	for _, c := range copies {
		relinked, err := d.rehomeFollowingOwner(ctx, kbID, from, to, public, c)
		switch {
		case err == nil:
			if relinked {
				moved++
			}
		case errors.Is(err, errDuplicateInKB):
			slog.InfoContext(ctx, "cascade: web snapshot stays with its owner: the topic holds the new owner's copy",
				"kb_id", kbID, "file_id", c.FileID)
		default:
			failed++
			slog.WarnContext(ctx, "cascade: rehome web snapshot failed",
				"kb_id", kbID, "file_id", c.FileID, "user_file_id", c.UserFileID, "error", err)
		}
	}
	if failed > 0 {
		return moved, fmt.Errorf("cascade RehomeWebSnapshots: %d of %d copies not moved", failed, len(copies))
	}
	return moved, nil
}

func (d *Deleter) webSnapshotCopies(ctx context.Context, kbID, owner string) ([]snapshotCopy, error) {
	rows, err := d.mainDB.Query(ctx, `
		SELECT f.id::text, uf.id::text, f.name, f.type, uf.size, uf.sha256, uf.storage_path, f.origin, uf.separate_copy_id IS NOT NULL,
		       COALESCE(f.status, '') IN ('pending','processing')
		FROM files f JOIN user_files uf ON uf.id = f.user_file_id
		WHERE f.kb_id = $1::uuid AND uf.owner_user_id = $2::uuid AND f.origin IN `+webOriginsSQL,
		kbID, owner)
	if err != nil {
		return nil, fmt.Errorf("cascade RehomeWebSnapshots: list: %w", err)
	}
	copies, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (snapshotCopy, error) {
		var c snapshotCopy
		err := r.Scan(&c.FileID, &c.UserFileID, &c.Name, &c.Mime, &c.Size, &c.SHA256, &c.StoragePath, &c.Origin, &c.SeparateCopy, &c.Busy)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("cascade RehomeWebSnapshots: scan: %w", err)
	}
	return copies, nil
}

// rehomeFollowingOwner moves c to to; when the topic changed owner meanwhile
// (a later transfer), it retries towards the current owner.
func (d *Deleter) rehomeFollowingOwner(ctx context.Context, kbID, from, to string, public bool, c snapshotCopy) (bool, error) {
	for attempt := 1; ; attempt++ {
		relinked, err := d.rehomeOne(ctx, kbID, from, to, public, c)
		if !errors.Is(err, errOwnerChanged) || attempt >= rehomeAttempts {
			return relinked, err
		}
		var owner *string
		if err := d.mainDB.QueryRow(ctx, `SELECT user_id::text FROM knowledge_bases WHERE id = $1::uuid`, kbID).Scan(&owner); err != nil {
			return false, fmt.Errorf("re-read topic owner: %w", err)
		}
		switch {
		case owner == nil:
			// Published (or still ownerless) meanwhile: an ownerless topic's
			// snapshots move only on account deletion, to its heir.
			return false, err
		case *owner == from:
			return false, nil // back with from: nothing to move
		}
		to, public = *owner, false
	}
}

// relinkOwnerCheck locks the topic row and checks that it is still the
// move's target: owned by $2, or (public) still ownerless.
const (
	relinkOwnerCheck  = `SELECT 1 FROM knowledge_bases WHERE id = $1::uuid AND user_id = $2::uuid FOR UPDATE`
	relinkPublicCheck = `SELECT 1 FROM knowledge_bases WHERE id = $1::uuid AND user_id IS NULL AND $2::uuid IS NOT NULL FOR UPDATE`
)

// rehomeOne moves one copy; relinked reports whether it really moved.
func (d *Deleter) rehomeOne(ctx context.Context, kbID, from, to string, public bool, c snapshotCopy) (relinked bool, err error) {
	target, newBlob, err := d.targetFile(ctx, to, c)
	if err != nil {
		return false, err
	}
	check := relinkOwnerCheck
	if public {
		check = relinkPublicCheck
	}
	// The topic row is locked, so a concurrent transfer either committed
	// before (and the check sees it) or waits for this relink.
	err = pgx.BeginFunc(ctx, d.mainDB, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, check, kbID, to).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
			return errOwnerChanged
		} else if err != nil {
			return fmt.Errorf("lock topic: %w", err)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE files SET user_file_id = $1::uuid, storage_path = $2
			WHERE id = $3::uuid AND kb_id = $4::uuid AND user_file_id = $5::uuid`,
			target.ID, target.StoragePath, c.FileID, kbID, c.UserFileID)
		if err != nil {
			if pgxutil.IsUniqueViolation(err) {
				return errDuplicateInKB
			}
			return fmt.Errorf("relink: %w", err)
		}
		relinked = tag.RowsAffected() == 1
		if !relinked {
			return nil
		}
		// A KB copy depends on it now: a chat attachment becomes a library
		// file — only here, so a relink that fails promotes nothing.
		if _, err := tx.Exec(ctx, `UPDATE user_files SET scope = 'library' WHERE id = $1::uuid AND scope <> 'library'`, target.ID); err != nil {
			return fmt.Errorf("promote target: %w", err)
		}
		return nil
	})
	if err != nil || !relinked {
		d.dropUnusedTarget(ctx, to, target.ID, newBlob)
		return false, err // nil: the copy changed meanwhile (deleted, relinked), nothing left to move
	}
	if c.SeparateCopy {
		// The former owner explicitly kept this independent library file.
		return true, nil
	}
	if c.Busy {
		// Its ingest may still read the old blob or write the old file's parse
		// cache: leave from's file in place (an unused file costs quota only).
		return true, nil
	}
	if _, err := d.deleteUserFileIfUnreferenced(ctx, from, c.UserFileID); err != nil {
		slog.WarnContext(ctx, "cascade: rehome: old snapshot kept", "user_file_id", c.UserFileID, "error", err)
	}
	return true, nil
}

// rehomeTarget is the new owner's library file for a moved snapshot.
type rehomeTarget struct{ ID, StoragePath string }

// targetFile returns to's file with c's bytes: an existing one, or a new
// library row over a copy of c's blob. An existing chat attachment keeps its
// scope here; rehomeOne promotes it with the relink. newBlob is the path this
// call wrote and owns, "" when an existing row won.
func (d *Deleter) targetFile(ctx context.Context, to string, c snapshotCopy) (rehomeTarget, string, error) {
	var t rehomeTarget
	// Preserve independent snapshots across owners, even if the destination
	// already has an ordinary file with the same bytes.
	if !c.SeparateCopy {
		err := d.mainDB.QueryRow(ctx, `
		SELECT id::text, storage_path FROM ordinary_user_file_hashes
		WHERE owner_user_id = $1::uuid AND sha256 = $2`, to, c.SHA256).Scan(&t.ID, &t.StoragePath)
		if err == nil {
			return t, "", nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return t, "", fmt.Errorf("find target: %w", err)
		}
	}

	id := uuid.NewString()
	path := "users/" + to + "/" + id
	rc, err := d.storage.ReadFileStream(ctx, c.StoragePath)
	if err != nil {
		return t, "", fmt.Errorf("open blob: %w", err)
	}
	defer rc.Close()
	if err := d.storage.StoreFileFromReader(ctx, path, rc, c.Mime); err != nil {
		d.deleteBlob(ctx, path)
		return t, "", fmt.Errorf("copy blob: %w", err)
	}
	// A concurrent insert of the same bytes (say a chat upload) wins the
	// conflict and is returned by the same statement (the no-op update makes
	// RETURNING see it); rehomeOne promotes it with the relink.
	err = d.mainDB.QueryRow(ctx, `
		INSERT INTO user_files (id, owner_user_id, name, mime, size, sha256, storage_path, scope, origin, separate_copy_id)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, 'library', $8, CASE WHEN $9 THEN $1::uuid END)
		ON CONFLICT ON CONSTRAINT user_files_owner_sha256_key DO UPDATE SET scope = user_files.scope
		RETURNING id::text, storage_path`,
		id, to, c.Name, c.Mime, c.Size, c.SHA256, path, c.Origin, c.SeparateCopy).Scan(&t.ID, &t.StoragePath)
	if err != nil {
		d.deleteBlob(ctx, path)
		return t, "", fmt.Errorf("insert target: %w", err)
	}
	if t.ID != id {
		d.deleteBlob(ctx, path)
		return t, "", nil
	}
	return t, path, nil
}

func (d *Deleter) deleteBlob(ctx context.Context, path string) {
	if err := d.storage.DeleteFile(context.WithoutCancel(ctx), path); err != nil {
		slog.WarnContext(ctx, "cascade: rehome: delete copied blob (best-effort)", "path", path, "error", err)
	}
}

// dropUnusedTarget undoes a target row this move created when the relink did
// not happen. A pre-existing row (newBlob == "") is left alone.
func (d *Deleter) dropUnusedTarget(ctx context.Context, to, userFileID, newBlob string) {
	if newBlob == "" {
		return
	}
	if _, err := d.deleteUserFileIfUnreferenced(context.WithoutCancel(ctx), to, userFileID); err != nil {
		slog.WarnContext(ctx, "cascade: rehome: drop unused target", "user_file_id", userFileID, "error", err)
	}
}

// deleteUserFileIfUnreferenced deletes the owner's library file only when
// nothing references it: no KB copy, no replacement citation that opens it
// as an old version (migration 0118), no newer library version pointing at
// it (migration 0117), no chat attachment, library chat or Open WebUI handle. The row is locked first and every check runs in the same
// transaction, so a reference added meanwhile either committed before the
// check (and keeps the file) or waits on the lock and fails its foreign key.
func (d *Deleter) deleteUserFileIfUnreferenced(ctx context.Context, ownerID, userFileID string) (bool, error) {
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
		var used bool
		if err := tx.QueryRow(ctx, `SELECT
			EXISTS (SELECT 1 FROM files WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM file_replacements WHERE old_user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM user_files WHERE replaces_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM message_attachments WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM chat_file_refs WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM owui_files WHERE user_file_id = $1::uuid)
			OR EXISTS (SELECT 1 FROM agent_pending_code_outputs WHERE user_id = $2 AND user_file_id = $1::uuid)`, userFileID, ownerID).Scan(&used); err != nil {
			return fmt.Errorf("check references: %w", err)
		}
		if used {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_files WHERE id = $1::uuid`, userFileID); err != nil {
			return fmt.Errorf("delete row: %w", err)
		}
		deleted = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("cascade deleteUserFileIfUnreferenced: %w", err)
	}
	if deleted {
		d.deleteUserFileObjects(ctx, ownerID, userFileID, storagePath)
	}
	return deleted, nil
}

// rehomeSurvivingWebSnapshots runs before an account's library is deleted:
// web snapshots the user owns in topics that outlive the account (owned by
// someone else, or public) move to the topic's owner — for a public topic,
// which has none, to its longest-standing admin or editor, else to the
// longest-standing superadmin. A copy that could not be moved, or one still
// being ingested, is an error, so the account deletion stops before it
// deletes the copy with the library and can be retried. Two kinds stay behind by design and go with the account: a
// copy whose bytes the topic already holds in the heir's library, and the
// snapshots of a public topic without any heir.
func (d *Deleter) rehomeSurvivingWebSnapshots(ctx context.Context, userID string) error {
	rows, err := d.mainDB.Query(ctx, `
		SELECT DISTINCT kb.id::text, COALESCE(kb.user_id::text, '')
		FROM files f
		JOIN user_files uf ON uf.id = f.user_file_id
		JOIN knowledge_bases kb ON kb.id = f.kb_id
		WHERE uf.owner_user_id = $1::uuid AND f.origin IN `+webOriginsSQL+`
		  AND kb.user_id IS DISTINCT FROM $1::uuid`, userID)
	if err != nil {
		return fmt.Errorf("list surviving topics: %w", err)
	}
	type topic struct{ id, owner string }
	topics, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (topic, error) {
		var t topic
		err := r.Scan(&t.id, &t.owner)
		return t, err
	})
	if err != nil {
		return fmt.Errorf("scan surviving topics: %w", err)
	}
	// A copy still ingesting may read the blob that deleting the library
	// takes: the deletion waits until those ingests end (retry).
	var busy int
	if err := d.mainDB.QueryRow(ctx, `
		SELECT count(*) FROM files f
		JOIN user_files uf ON uf.id = f.user_file_id
		JOIN knowledge_bases kb ON kb.id = f.kb_id
		WHERE uf.owner_user_id = $1::uuid AND f.origin IN `+webOriginsSQL+`
		  AND kb.user_id IS DISTINCT FROM $1::uuid AND f.status IN ('pending','processing')`, userID).Scan(&busy); err != nil {
		return fmt.Errorf("count busy snapshots: %w", err)
	}
	if busy > 0 {
		return fmt.Errorf("%d web snapshots in surviving topics are still being ingested; retry when they finish", busy)
	}
	for _, t := range topics {
		heir, public := t.owner, t.owner == ""
		if public {
			heir, err = d.publicTopicHeir(ctx, t.id, userID)
			if err != nil {
				return err
			}
			if heir == "" {
				slog.WarnContext(ctx, "cascade: no heir for web snapshots of a public topic; they go with the account",
					"kb_id", t.id, "user_id", userID)
				continue
			}
		}
		if _, err := d.rehome(ctx, t.id, userID, heir, public); err != nil {
			return fmt.Errorf("topic %s: %w", t.id, err)
		}
	}
	return nil
}

// publicTopicHeir picks who takes over a public topic's web snapshots from a
// leaving user: its longest-standing admin, then editor, else the
// longest-standing superadmin. "" when there is none.
func (d *Deleter) publicTopicHeir(ctx context.Context, kbID, leaving string) (string, error) {
	var heir string
	err := d.mainDB.QueryRow(ctx, `
		SELECT user_id::text FROM (
			SELECT m.user_id, CASE m.role WHEN 'admin' THEN 0 ELSE 1 END AS rank, m.created_at
			FROM kb_members m
			WHERE m.kb_id = $1::uuid AND m.user_id <> $2::uuid AND m.role IN ('admin','edit')
			UNION ALL
			SELECT u.id, 2, u.created_at::timestamptz FROM users u
			WHERE u.role = 'superadmin' AND u.id <> $2::uuid
		) c ORDER BY rank, created_at, user_id LIMIT 1`, kbID, leaving).Scan(&heir)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("public topic heir: %w", err)
	}
	return heir, nil
}
