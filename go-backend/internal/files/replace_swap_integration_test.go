//go:build integration

package files_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/files"
)

// fakeSwapDeleter deletes KB rows directly (the real cascade also cleans the
// index, which this test does not seed) and reports the unused-file check.
type fakeSwapDeleter struct {
	store   *files.PGStore
	unused  []string
	deleted []string
}

func (d *fakeSwapDeleter) DeleteFiles(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if err := d.store.DeleteFileRecord(ctx, id); err != nil {
			return err
		}
		d.deleted = append(d.deleted, id)
	}
	return nil
}

func (d *fakeSwapDeleter) DeleteUserFileIfUnused(_ context.Context, _, id string) (bool, error) {
	d.unused = append(d.unused, id)
	return false, nil
}

// Oracle: migration 0110's comment — the old copy stays until the new copy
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
	del := &fakeSwapDeleter{store: store}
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
}
