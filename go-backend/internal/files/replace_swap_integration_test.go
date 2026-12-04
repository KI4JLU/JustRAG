//go:build integration

package files_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/files"
)

// fakeSwapDeleter deletes KB rows directly, in a transaction with the
// finalizer's writes like cascade.DeleteFilesWith (the real cascade also
// cleans the index, which this test does not seed), and reports the
// unused-file check.
type fakeSwapDeleter struct {
	pool    *pgxpool.Pool
	unused  []string
	deleted []string
	fail    error // returned once before anything is deleted, then cleared
}

func (d *fakeSwapDeleter) DeleteFilesWith(ctx context.Context, ids []string, inTx func(context.Context, pgx.Tx, []cascade.DeletedFile) error) error {
	if err := d.fail; err != nil {
		d.fail = nil
		return err
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM files WHERE id = ANY($1::uuid[])
			RETURNING id::text, kb_id::text, name, COALESCE(type, ''), user_file_id::text`, ids)
		if err != nil {
			return err
		}
		removed, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cascade.DeletedFile, error) {
			var f cascade.DeletedFile
			return f, r.Scan(&f.ID, &f.KbID, &f.Name, &f.Mime, &f.UserFileID)
		})
		if err != nil {
			return err
		}
		for _, f := range removed {
			d.deleted = append(d.deleted, f.ID)
		}
		return inTx(ctx, tx, removed)
	})
}

func (d *fakeSwapDeleter) DeleteUserFileIfUnused(_ context.Context, _, id string) (bool, error) {
	d.unused = append(d.unused, id)
	return false, nil
}

// Oracle: migration 0117's comment — the old copy stays until the new copy
// is indexed (completed/partial); a failed new copy keeps it; the finalizer
// clears the mark and is idempotent; the swap's delete intent triggers the
// unused-file delete of the old library file.
func TestSwapFinalizer(t *testing.T) {
	ctx := context.Background()
	pool := openMainPool(t)
	store := files.NewStore(pool)
	userID, oldUF, kbs := seedLibraryKBs(t, pool, 1)
	_, newUF, _ := seedLibraryKBs(t, pool, 0)
	// The second library file must belong to the same user for the copy.
	if _, err := pool.Exec(ctx, `UPDATE user_files SET owner_user_id = $1::uuid WHERE id = $2::uuid`, userID, newUF); err != nil {
		t.Fatal(err)
	}
	oldCopy := seedCopy(t, store, kbs[0], userID, oldUF)
	newCopy := seedCopy(t, store, kbs[0], userID, newUF)
	if ok, err := store.MarkPendingReplace(ctx, newCopy, oldCopy, true); err != nil || !ok {
		t.Fatalf("mark: %v %v", ok, err)
	}
	// A second replace may not take over the same target.
	if ok, err := store.MarkPendingReplace(ctx, newCopy, newCopy, false); err != nil || ok {
		t.Fatalf("busy target marked: %v %v", ok, err)
	}
	// One successor per copy: a second replace of the same old copy is busy.
	_, rivalUF, _ := seedLibraryKBs(t, pool, 0)
	if _, err := pool.Exec(ctx, `UPDATE user_files SET owner_user_id = $1::uuid WHERE id = $2::uuid`, userID, rivalUF); err != nil {
		t.Fatal(err)
	}
	rival := seedCopy(t, store, kbs[0], userID, rivalUF)
	if ok, err := store.MarkPendingReplace(ctx, rival, oldCopy, false); err != nil || ok {
		t.Fatalf("second successor marked: %v %v", ok, err)
	}
	// A copy still taking another's place cannot be replaced itself yet.
	if ok, err := store.MarkPendingReplace(ctx, rival, newCopy, false); err != nil || ok {
		t.Fatalf("replacing copy claimed: %v %v", ok, err)
	}
	del := &fakeSwapDeleter{pool: pool}
	fin := files.NewSwapFinalizer(pool, del)

	// Still pending ingest: nothing happens.
	if err := fin.FinalizeReplace(ctx, newCopy); err != nil || len(del.deleted) != 0 {
		t.Fatalf("pending: %v %v", err, del.deleted)
	}
	// Failed: the old copy stays.
	if _, err := pool.Exec(ctx, `UPDATE files SET status = 'error' WHERE id = $1::uuid`, newCopy); err != nil {
		t.Fatal(err)
	}
	if err := fin.FinalizeReplace(ctx, newCopy); err != nil || len(del.deleted) != 0 {
		t.Fatalf("error: %v %v", err, del.deleted)
	}
	// Indexed: the old copy goes, the mark clears, the old file is offered for deletion.
	if _, err := pool.Exec(ctx, `UPDATE files SET status = 'completed' WHERE id = $1::uuid`, newCopy); err != nil {
		t.Fatal(err)
	}
	// The delete fails: nothing is recorded, so the old copy's id never
	// resolves while the copy is still there (and after a later ordinary
	// removal it reads as deleted, not as the library file).
	del.fail = errors.New("boom")
	if err := fin.FinalizeReplace(ctx, newCopy); err == nil {
		t.Fatal("finalize with a failing delete: want an error")
	}
	var recorded int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM file_replacements WHERE old_file_id = $1::uuid`, oldCopy).Scan(&recorded); err != nil || recorded != 0 {
		t.Fatalf("recorded before the delete: %d %v", recorded, err)
	}
	if err := fin.FinalizeReplace(ctx, newCopy); err != nil {
		t.Fatal(err)
	}
	if len(del.deleted) != 1 || del.deleted[0] != oldCopy || len(del.unused) != 1 || del.unused[0] != oldUF {
		t.Fatalf("completed: deleted %v unused %v", del.deleted, del.unused)
	}
	var pending *string
	if err := pool.QueryRow(ctx, `SELECT pending_replace_of::text FROM files WHERE id = $1::uuid`, newCopy).Scan(&pending); err != nil || pending != nil {
		t.Fatalf("mark not cleared: %v %v", pending, err)
	}
	// Idempotent.
	if err := fin.FinalizeReplace(ctx, newCopy); err != nil || len(del.deleted) != 1 {
		t.Fatalf("second run: %v %v", err, del.deleted)
	}

	// Migration 0118: the removed copy resolves to the old version (its
	// library file still exists) and to the copy that took its place.
	rep, err := store.ResolveReplaced(ctx, oldCopy)
	if err != nil || rep == nil {
		t.Fatalf("resolve: %v %v", rep, err)
	}
	if rep.KbID != kbs[0] || rep.CurrentID != newCopy || rep.CurrentName != "a.pdf" || rep.CurrentMime != "application/pdf" || rep.Old == nil ||
		rep.Old.ID != oldCopy || rep.Old.Name != "a.pdf" || *rep.Old.StoragePath != "users/"+userID+"/"+oldUF {
		t.Fatalf("resolve = %+v (old %+v), want kb %s, current %s, the old blob", rep, rep.Old, kbs[0], newCopy)
	}
	if rep, err := store.ResolveReplaced(ctx, newCopy); err != nil || rep != nil {
		t.Fatalf("a current copy resolved as replaced: %+v %v", rep, err)
	}

	// A later replace of the new copy: the chain leads to the third copy.
	_, thirdUF, _ := seedLibraryKBs(t, pool, 0)
	if _, err := pool.Exec(ctx, `UPDATE user_files SET owner_user_id = $1::uuid WHERE id = $2::uuid`, userID, thirdUF); err != nil {
		t.Fatal(err)
	}
	third := seedCopy(t, store, kbs[0], userID, thirdUF)
	if ok, err := store.MarkPendingReplace(ctx, third, newCopy, false); err != nil || !ok {
		t.Fatalf("mark third: %v %v", ok, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE files SET status = 'completed' WHERE id = $1::uuid`, third); err != nil {
		t.Fatal(err)
	}
	if err := fin.FinalizeReplace(ctx, third); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.ResolveReplaced(ctx, oldCopy); err != nil || rep == nil || rep.CurrentID != third {
		t.Fatalf("chain: %+v %v, want current %s", rep, err, third)
	}

	// The older library file deleted: the old version is gone, the
	// current copy still resolves. Every copy deleted: nothing is current.
	if _, err := pool.Exec(ctx, `DELETE FROM user_files WHERE id = $1::uuid`, oldUF); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.ResolveReplaced(ctx, oldCopy); err != nil || rep == nil || rep.Old != nil || rep.CurrentID != third {
		t.Fatalf("old file deleted: %+v %v", rep, err)
	}
	if err := store.DeleteFileRecord(ctx, third); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.ResolveReplaced(ctx, oldCopy); err != nil || rep == nil || rep.CurrentID != "" {
		t.Fatalf("all copies gone: %+v %v", rep, err)
	}
}

// Oracle: migration 0118 — a record exists only for a copy the swap itself
// deleted. An old copy an ordinary removal took first stays a deleted
// source (its id never reads as the library file), and the mark clears.
func TestSwapFinalizer_OldCopyRemovedFirst(t *testing.T) {
	ctx := context.Background()
	pool := openMainPool(t)
	store := files.NewStore(pool)
	userID, oldUF, kbs := seedLibraryKBs(t, pool, 1)
	_, newUF, _ := seedLibraryKBs(t, pool, 0)
	if _, err := pool.Exec(ctx, `UPDATE user_files SET owner_user_id = $1::uuid WHERE id = $2::uuid`, userID, newUF); err != nil {
		t.Fatal(err)
	}
	oldCopy := seedCopy(t, store, kbs[0], userID, oldUF)
	newCopy := seedCopy(t, store, kbs[0], userID, newUF)
	if ok, err := store.MarkPendingReplace(ctx, newCopy, oldCopy, false); err != nil || !ok {
		t.Fatalf("mark: %v %v", ok, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE files SET status = 'completed' WHERE id = $1::uuid`, newCopy); err != nil {
		t.Fatal(err)
	}
	if successor, replacing, err := store.PendingReplace(ctx, oldCopy); err != nil || successor != newCopy || replacing {
		t.Fatalf("pending: %q %v %v", successor, replacing, err)
	}
	if _, replacing, err := store.PendingReplace(ctx, newCopy); err != nil || !replacing {
		t.Fatalf("new copy not reported as replacing: %v %v", replacing, err)
	}
	if err := store.DeleteFileRecord(ctx, oldCopy); err != nil {
		t.Fatal(err)
	}
	if err := files.NewSwapFinalizer(pool, &fakeSwapDeleter{pool: pool}).FinalizeReplace(ctx, newCopy); err != nil {
		t.Fatal(err)
	}
	if rep, err := store.ResolveReplaced(ctx, oldCopy); err != nil || rep != nil {
		t.Fatalf("a copy removed by hand resolved as replaced: %+v %v", rep, err)
	}
}
