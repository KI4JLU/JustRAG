//go:build integration

package cascade_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/storage"
)

// seedSnapshot inserts a library file of owner (named private-name.md, as
// the owner may rename it) with a blob and one ingested KB copy (page.md) per
// kbID, all with origin, and returns the library file id and the copy ids.
func seedSnapshot(t *testing.T, pool *pgxpool.Pool, stor storage.Storage, owner, origin string, kbIDs ...string) (ufID string, copies []string) {
	t.Helper()
	ctx := context.Background()
	blob := fmt.Sprintf("users/%s/snap-%d", owner, nextSerial())
	sha := strings.Repeat("b", 60) + fmt.Sprintf("%04d", nextSerial())
	if err := pool.QueryRow(ctx, `
		INSERT INTO user_files (owner_user_id, name, mime, size, sha256, storage_path)
		VALUES ($1::uuid, 'private-name.md', 'text/markdown', 8, $2, $3)
		RETURNING id::text`, owner, sha, blob).Scan(&ufID); err != nil {
		t.Fatalf("insert user_files: %v", err)
	}
	writeBlob(t, stor, blob)
	for _, kbID := range kbIDs {
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO files (kb_id, name, type, storage_path, user_file_id, origin, status)
			VALUES ($1::uuid, 'page.md', 'text/markdown', $2, $3::uuid, $4, 'completed')
			RETURNING id::text`, kbID, blob, ufID, origin).Scan(&id); err != nil {
			t.Fatalf("insert copy: %v", err)
		}
		copies = append(copies, id)
	}
	return ufID, copies
}

// cleanupLibrary removes users' library rows before seedFixture's user
// cleanup runs (LIFO): user_files is RESTRICT.
func cleanupLibrary(t *testing.T, pool *pgxpool.Pool, users ...string) {
	t.Cleanup(func() {
		ctx := context.Background()
		for _, u := range users {
			_, _ = pool.Exec(ctx, `DELETE FROM files WHERE user_file_id IN (SELECT id FROM user_files WHERE owner_user_id = $1::uuid)`, u)
			_, _ = pool.Exec(ctx, `DELETE FROM user_files WHERE owner_user_id = $1::uuid`, u)
		}
	})
}

// copyOwner returns the owner of the library file a KB copy points to, and
// that file's blob path.
func copyOwner(t *testing.T, pool *pgxpool.Pool, fileID string) (owner, blob string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `
		SELECT uf.owner_user_id::text, f.storage_path FROM files f JOIN user_files uf ON uf.id = f.user_file_id
		WHERE f.id = $1::uuid`, fileID).Scan(&owner, &blob); err != nil {
		t.Fatalf("copy owner of %s: %v", fileID, err)
	}
	return owner, blob
}

func tempStorage(t *testing.T) storage.Storage {
	t.Helper()
	stor, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return stor
}

// Oracle: Atlas#249 — a transfer moves the topic's web snapshots to the new
// owner; a snapshot the old owner also uses in another topic stays theirs
// too (copied), one used only here leaves their library, and uploads stay
// with their author.
func TestRehomeWebSnapshots_MovesTheTopicsWebCopies(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, kbA, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB)

	shared, sharedCopies := seedSnapshot(t, mp, stor, userA, "crawl", kbA, kbB) // also in A's own topic
	only, onlyCopies := seedSnapshot(t, mp, stor, userA, "url", kbB)            // only in the transferred topic
	upload, uploadCopies := seedSnapshot(t, mp, stor, userA, "upload", kbB)     // not a web page

	d := cascade.New(mp, vp, stor)
	moved, err := d.RehomeWebSnapshots(ctx, kbB, userA, userB)
	if err != nil {
		t.Fatalf("RehomeWebSnapshots: %v", err)
	}
	if moved != 2 {
		t.Errorf("moved = %d, want 2", moved)
	}

	for _, c := range []string{sharedCopies[1], onlyCopies[0]} {
		owner, blob := copyOwner(t, mp, c)
		if owner != userB {
			t.Errorf("copy %s owned by %s, want new owner %s", c, owner, userB)
		}
		if ok, _ := stor.FileExists(ctx, blob); !ok {
			t.Errorf("copy %s: blob %s missing", c, blob)
		}
		// The new owner sees the topic's name, never the old owner's own.
		var name string
		if err := mp.QueryRow(ctx, `SELECT uf.name FROM files f JOIN user_files uf ON uf.id = f.user_file_id WHERE f.id = $1::uuid`, c).Scan(&name); err != nil {
			t.Fatal(err)
		}
		if name != "page.md" {
			t.Errorf("copy %s: new library name %q, want the KB copy's page.md", c, name)
		}
	}
	// The moved library file keeps saying it is a web page (migration 0122).
	for c, want := range map[string]string{sharedCopies[1]: "crawl", onlyCopies[0]: "url"} {
		var origin string
		if err := mp.QueryRow(ctx, `SELECT uf.origin FROM files f JOIN user_files uf ON uf.id = f.user_file_id WHERE f.id = $1::uuid`, c).Scan(&origin); err != nil {
			t.Fatal(err)
		}
		if origin != want {
			t.Errorf("copy %s: new library file's origin %q, want %q", c, origin, want)
		}
	}
	if owner, _ := copyOwner(t, mp, sharedCopies[0]); owner != userA {
		t.Errorf("A's own topic copy owned by %s, want %s", owner, userA)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id = $1::uuid`, shared)
	assertCountZero(t, mp, `SELECT count(*) FROM user_files WHERE id = $1::uuid`, only)
	if owner, _ := copyOwner(t, mp, uploadCopies[0]); owner != userA {
		t.Errorf("upload copy owned by %s, want its author %s", owner, userA)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id = $1::uuid`, upload)

	// Idempotent: nothing of A's is left to move.
	if moved, err := d.RehomeWebSnapshots(ctx, kbB, userA, userB); err != nil || moved != 0 {
		t.Errorf("second run: moved=%d err=%v, want 0, nil", moved, err)
	}
}

// Oracle: Atlas#249 — the new owner already has the same bytes: the copy is
// relinked to that file, no second row or blob is made.
func TestRehomeWebSnapshots_ReusesTheNewOwnersFile(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, _, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB)

	_, copies := seedSnapshot(t, mp, stor, userA, "crawl", kbB)
	var sha, existing string
	if err := mp.QueryRow(ctx, `SELECT uf.sha256 FROM files f JOIN user_files uf ON uf.id = f.user_file_id WHERE f.id = $1::uuid`, copies[0]).Scan(&sha); err != nil {
		t.Fatal(err)
	}
	if err := mp.QueryRow(ctx, `
		INSERT INTO user_files (owner_user_id, name, mime, size, sha256, storage_path, scope)
		VALUES ($1::uuid, 'same.md', 'text/markdown', 8, $2, $3, 'chat') RETURNING id::text`,
		userB, sha, "users/"+userB+"/same").Scan(&existing); err != nil {
		t.Fatal(err)
	}

	if _, err := cascade.New(mp, vp, stor).RehomeWebSnapshots(ctx, kbB, userA, userB); err != nil {
		t.Fatalf("RehomeWebSnapshots: %v", err)
	}
	var linked, scope string
	if err := mp.QueryRow(ctx, `SELECT f.user_file_id::text, uf.scope FROM files f JOIN user_files uf ON uf.id = f.user_file_id WHERE f.id = $1::uuid`, copies[0]).Scan(&linked, &scope); err != nil {
		t.Fatal(err)
	}
	if linked != existing {
		t.Errorf("copy linked to %s, want B's existing file %s", linked, existing)
	}
	if scope != "library" {
		t.Errorf("B's file scope = %s, want library (a topic copy depends on it)", scope)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE owner_user_id = $1::uuid`, userB)
}

// Oracle: Atlas#249 — deleting the importer's account keeps web snapshots in
// topics that survive: another user's topic gets them in its owner's
// library, a public topic in its admin's.
func TestDeleteUser_KeepsWebSnapshotsInSurvivingTopics(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, kbA, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	userC, _, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB, userC)

	var public string
	if err := mp.QueryRow(ctx, `INSERT INTO knowledge_bases (name, description, visibility)
		VALUES ($1, 'fixture', 'public') RETURNING id::text`, fmt.Sprintf("cascade-public-%d", nextSerial())).Scan(&public); err != nil {
		t.Fatalf("insert public kb: %v", err)
	}
	t.Cleanup(func() {
		_, _ = mp.Exec(context.Background(), `DELETE FROM files WHERE kb_id = $1::uuid`, public)
		_, _ = mp.Exec(context.Background(), `DELETE FROM kb_members WHERE kb_id = $1::uuid`, public)
		_, _ = mp.Exec(context.Background(), `DELETE FROM knowledge_bases WHERE id = $1::uuid`, public)
	})
	if _, err := mp.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'admin')`, public, userC); err != nil {
		t.Fatalf("insert admin: %v", err)
	}

	_, ownTopic := seedSnapshot(t, mp, stor, userA, "crawl", kbA)
	_, others := seedSnapshot(t, mp, stor, userA, "url", kbB, public)

	if err := cascade.New(mp, vp, stor).DeleteUser(ctx, userA); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	assertCountZero(t, mp, `SELECT count(*) FROM files WHERE id = $1::uuid`, ownTopic[0])
	if owner, blob := copyOwner(t, mp, others[0]); owner != userB {
		t.Errorf("B's topic copy owned by %s, want %s", owner, userB)
	} else if ok, _ := stor.FileExists(ctx, blob); !ok {
		t.Errorf("B's copy blob %s missing", blob)
	}
	if owner, _ := copyOwner(t, mp, others[1]); owner != userC {
		t.Errorf("public topic copy owned by %s, want its admin %s", owner, userC)
	}
	assertCountZero(t, mp, `SELECT count(*) FROM user_files WHERE owner_user_id = $1::uuid`, userA)
}

// Oracle: Atlas#249 review — the move keeps what it must not break: a copy
// still ingesting leaves the old file in place; a topic that already holds
// the new owner's copy of the same bytes keeps this copy with the old owner;
// a topic that moved on to another owner meanwhile sends the copy there.
func TestRehomeWebSnapshots_EdgeCases(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, _, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	userC, kbC, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB, userC)
	d := cascade.New(mp, vp, stor)

	t.Run("busy copy keeps the old file", func(t *testing.T) {
		uf, copies := seedSnapshot(t, mp, stor, userA, "url", kbB)
		if _, err := mp.Exec(ctx, `UPDATE files SET status = 'processing' WHERE id = $1::uuid`, copies[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := d.RehomeWebSnapshots(ctx, kbB, userA, userB); err != nil {
			t.Fatalf("RehomeWebSnapshots: %v", err)
		}
		if owner, _ := copyOwner(t, mp, copies[0]); owner != userB {
			t.Errorf("busy copy owned by %s, want %s", owner, userB)
		}
		assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id = $1::uuid`, uf)
	})

	t.Run("duplicate in the topic stays", func(t *testing.T) {
		uf, copies := seedSnapshot(t, mp, stor, userA, "crawl", kbB)
		var sha string
		if err := mp.QueryRow(ctx, `SELECT sha256 FROM user_files WHERE id = $1::uuid`, uf).Scan(&sha); err != nil {
			t.Fatal(err)
		}
		var bFile string
		if err := mp.QueryRow(ctx, `INSERT INTO user_files (owner_user_id, name, mime, size, sha256, storage_path)
			VALUES ($1::uuid, 'b.md', 'text/markdown', 8, $2, $3) RETURNING id::text`, userB, sha, "users/"+userB+"/dup").Scan(&bFile); err != nil {
			t.Fatal(err)
		}
		if _, err := mp.Exec(ctx, `INSERT INTO files (kb_id, name, type, storage_path, user_file_id, origin, status)
			VALUES ($1::uuid, 'b.md', 'text/markdown', $2, $3::uuid, 'upload', 'completed')`, kbB, "users/"+userB+"/dup", bFile); err != nil {
			t.Fatal(err)
		}
		if _, err := d.RehomeWebSnapshots(ctx, kbB, userA, userB); err != nil {
			t.Fatalf("RehomeWebSnapshots: %v, want no error for a duplicate", err)
		}
		if owner, _ := copyOwner(t, mp, copies[0]); owner != userA {
			t.Errorf("duplicate copy owned by %s, want it left with %s", owner, userA)
		}
	})

	t.Run("topic moved on follows the current owner", func(t *testing.T) {
		_, copies := seedSnapshot(t, mp, stor, userA, "url", kbC)
		// kbC is C's: a move "to B" (an older transfer) lands with C.
		if _, err := d.RehomeWebSnapshots(ctx, kbC, userA, userB); err != nil {
			t.Fatalf("RehomeWebSnapshots: %v", err)
		}
		if owner, _ := copyOwner(t, mp, copies[0]); owner != userC {
			t.Errorf("copy owned by %s, want the topic's current owner %s", owner, userC)
		}
	})
}

// Oracle: Atlas#249 review — a copy that cannot be moved (its blob is
// unreadable) stops the account deletion before the copy goes with the
// library; the account stays, to be deleted again.
func TestDeleteUser_StopsWhenASnapshotCannotMove(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, _, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB)

	uf, copies := seedSnapshot(t, mp, stor, userA, "url", kbB)
	var blob string
	if err := mp.QueryRow(ctx, `SELECT storage_path FROM user_files WHERE id = $1::uuid`, uf).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if err := stor.DeleteFile(ctx, blob); err != nil {
		t.Fatal(err)
	}

	if err := cascade.New(mp, vp, stor).DeleteUser(ctx, userA); err == nil {
		t.Fatal("DeleteUser succeeded, want an error while a snapshot cannot move")
	}
	assertCountOne(t, mp, `SELECT count(*) FROM users WHERE id = $1::uuid`, userA)
	assertCountOne(t, mp, `SELECT count(*) FROM files WHERE id = $1::uuid`, copies[0])
}

// Oracle: Atlas#249 review round 2 — a newer library version that points at
// the old snapshot keeps it after its last topic copy moved, and an account
// deletion waits while a surviving copy is still being ingested.
func TestRehome_VersionLinkAndBusyDeletion(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	userA, _, _ := seedFixture(t, mp, false)
	userB, kbB, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, userA, userB)
	d := cascade.New(mp, vp, stor)

	old, _ := seedSnapshot(t, mp, stor, userA, "url", kbB)
	newer, _ := seedSnapshot(t, mp, stor, userA, "upload")
	if _, err := mp.Exec(ctx, `UPDATE user_files SET replaces_id = $1::uuid WHERE id = $2::uuid`, old, newer); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RehomeWebSnapshots(ctx, kbB, userA, userB); err != nil {
		t.Fatalf("RehomeWebSnapshots: %v", err)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id = $1::uuid`, old)

	_, busy := seedSnapshot(t, mp, stor, userA, "crawl", kbB)
	if _, err := mp.Exec(ctx, `UPDATE files SET status = 'pending' WHERE id = $1::uuid`, busy[0]); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteUser(ctx, userA); err == nil {
		t.Fatal("DeleteUser succeeded while a surviving copy is still ingesting")
	}
	assertCountOne(t, mp, `SELECT count(*) FROM users WHERE id = $1::uuid`, userA)
}

func TestRehomeIndependentSnapshotKeepsBothOwnersFiles(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor := tempStorage(t)
	from, _, _ := seedFixture(t, mp, false)
	to, kb, _ := seedFixture(t, mp, false)
	cleanupLibrary(t, mp, from, to)
	original, copies := seedSnapshot(t, mp, stor, from, "url", kb)
	if _, err := mp.Exec(ctx, `UPDATE user_files SET separate_copy_id=id WHERE id=$1`, original); err != nil {
		t.Fatal(err)
	}
	_, oldPath := copyOwner(t, mp, copies[0])
	ordinary, _ := seedSnapshot(t, mp, stor, to, "url")
	if _, err := mp.Exec(ctx, `UPDATE user_files SET sha256=(SELECT sha256 FROM user_files WHERE id=$1) WHERE id=$2`, original, ordinary); err != nil {
		t.Fatal(err)
	}
	if n, err := cascade.New(mp, vp, stor).RehomeWebSnapshots(ctx, kb, from, to); err != nil || n != 1 {
		t.Fatalf("moved %d: %v", n, err)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id=$1 AND separate_copy_id=id`, original)
	var id, path string
	if err := mp.QueryRow(ctx, `SELECT uf.id::text, uf.storage_path FROM files f JOIN user_files uf ON uf.id=f.user_file_id
		WHERE f.id=$1 AND uf.owner_user_id=$2 AND uf.separate_copy_id=uf.id`, copies[0], to).Scan(&id, &path); err != nil {
		t.Fatal(err)
	}
	if path != "users/"+to+"/"+id {
		t.Fatalf("unexpected path %s", path)
	}
	assertCountOne(t, mp, `SELECT count(*) FROM user_files WHERE id=$1 AND separate_copy_id IS NULL`, ordinary)
	for _, blob := range []string{oldPath, path} {
		if _, err := stor.ReadFile(ctx, blob); err != nil {
			t.Fatal(err)
		}
	}
}
