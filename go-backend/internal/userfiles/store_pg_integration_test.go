//go:build integration

package userfiles_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/userfiles"
)

func newFile(owner, sha string, size int64) userfiles.NewUserFile {
	id := uuid.NewString()
	return userfiles.NewUserFile{
		ID: id, OwnerUserID: owner, Name: "f-" + sha[:4] + ".pdf", Mime: "application/pdf",
		Size: size, SHA256: sha, StoragePath: "users/" + owner + "/" + id,
	}
}

func sha(c string) string {
	s := ""
	for len(s) < 64 {
		s += c
	}
	return s[:64]
}

func mustInsert(t *testing.T, st *userfiles.PGStore, f userfiles.NewUserFile) *userfiles.UserFile {
	t.Helper()
	row, _, err := st.Insert(context.Background(), f)
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	p := openMainPool(t)
	t.Cleanup(func() {
		p.Exec(context.Background(), `DELETE FROM files WHERE user_file_id = $1::uuid`, row.ID) //nolint:errcheck
		p.Exec(context.Background(), `DELETE FROM user_files WHERE id = $1::uuid`, row.ID)      //nolint:errcheck
	})
	return row
}

func seedKBNamed(t *testing.T, pool *pgxpool.Pool, name, vis string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO knowledge_bases (name, visibility) VALUES ($1, $2) RETURNING id::text`, name, vis).Scan(&id); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), `DELETE FROM knowledge_bases WHERE id=$1::uuid`, id) }) //nolint:errcheck
	return id
}

func addCopy(t *testing.T, pool *pgxpool.Pool, kbID, ufID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO files (kb_id, name, type, status, storage_path, user_file_id)
		VALUES ($1::uuid, 'a.pdf', 'application/pdf', 'completed', 'p', $2::uuid) RETURNING id::text`,
		kbID, ufID).Scan(&id); err != nil {
		t.Fatalf("insert copy: %v", err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), `DELETE FROM files WHERE id=$1::uuid`, id) }) //nolint:errcheck
	return id
}

func TestStoreInsert(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)

	first := mustInsert(t, st, newFile(o1, sha("a"), 5))
	again, created, err := st.Insert(ctx, newFile(o1, sha("a"), 5))
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("dup: created=%v row=%v want %v err=%v", created, again, first.ID, err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM user_files WHERE owner_user_id=$1::uuid`, o1).Scan(&n) //nolint:errcheck
	if n != 1 {
		t.Fatalf("rows=%d want 1", n)
	}
	other, created, err := st.Insert(ctx, newFile(o2, sha("a"), 5))
	if err != nil || !created {
		t.Fatalf("other owner: created=%v err=%v", created, err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM user_files WHERE id=$1::uuid`, other.ID) }) //nolint:errcheck
	if first.KBs == nil || len(first.KBs) != 0 {
		t.Fatalf("KBs must be non-nil empty, got %#v", first.KBs)
	}
	// A dedup hit reports the KBs the file is already in.
	kb := seedKBNamed(t, pool, "dedup-kb", "private")
	copyID := addCopy(t, pool, kb, first.ID)
	linked, created, err := st.Insert(ctx, newFile(o1, sha("a"), 5))
	if err != nil || created || len(linked.KBs) != 1 || linked.KBs[0].FileID != copyID {
		t.Fatalf("dedup KBs: created=%v kbs=%#v err=%v", created, linked.KBs, err)
	}
}

func TestStoreGet(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)
	f := mustInsert(t, st, newFile(o1, sha("b"), 5))

	got, err := st.Get(ctx, o1, f.ID)
	if err != nil || got.KBs == nil || len(got.KBs) != 0 {
		t.Fatalf("Get own: %#v %v", got, err)
	}
	for _, c := range []struct{ owner, id string }{{o2, f.ID}, {o1, uuid.NewString()}, {o1, "not-a-uuid"}} {
		if _, err := st.Get(ctx, c.owner, c.id); !errors.Is(err, userfiles.ErrNotFound) {
			t.Fatalf("Get(%q) err=%v want ErrNotFound", c.id, err)
		}
	}
}

func TestStoreList(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o := seedUser(t, pool)
	a := mustInsert(t, st, newFile(o, sha("1"), 1))
	b := mustInsert(t, st, newFile(o, sha("2"), 2))
	c := mustInsert(t, st, newFile(o, sha("3"), 3))
	kb := seedKBNamed(t, pool, "dedup-kb", "private")
	fid := addCopy(t, pool, kb, a.ID)

	items, total, err := st.List(ctx, o, 10, 0)
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("List: %d/%d %v", len(items), total, err)
	}
	if items[0].ID != c.ID || items[1].ID != b.ID || items[2].ID != a.ID {
		t.Fatalf("order wrong: %v %v %v", items[0].ID, items[1].ID, items[2].ID)
	}
	if len(items[0].KBs) != 0 || items[0].KBs == nil {
		t.Fatalf("KBs nil/non-empty: %#v", items[0].KBs)
	}
	if len(items[2].KBs) != 1 || items[2].KBs[0] != (userfiles.KBLink{KBID: kb, FileID: fid, Status: "completed"}) {
		t.Fatalf("KBs: %#v", items[2].KBs)
	}
	page, total, err := st.List(ctx, o, 1, 1)
	if err != nil || total != 3 || len(page) != 1 || page[0].ID != b.ID {
		t.Fatalf("page: %#v %d %v", page, total, err)
	}
	empty, total, err := st.List(ctx, seedUser(t, pool), 10, 0)
	if err != nil || total != 0 || empty == nil || len(empty) != 0 {
		t.Fatalf("empty: %#v %d %v", empty, total, err)
	}
}

func TestStoreRename(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)
	f := mustInsert(t, st, newFile(o1, sha("c"), 5))

	got, err := st.Rename(ctx, o1, f.ID, "  neu.pdf ")
	if err != nil || got.Name != "neu.pdf" {
		t.Fatalf("Rename: %#v %v", got, err)
	}
	if got, err := st.Rename(ctx, o1, f.ID, "Andere.PDF"); err != nil || got.Name != "Andere.PDF" {
		t.Fatalf("case-only ext change must pass: %#v %v", got, err)
	}
	if _, err := st.Rename(ctx, o2, f.ID, "x"); !errors.Is(err, userfiles.ErrNotFound) {
		t.Fatalf("other owner: %v", err)
	}
	if _, err := st.Rename(ctx, o1, "nope", "x"); !errors.Is(err, userfiles.ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
	for _, n := range []string{"", "   ", fmt.Sprintf("%0256d", 1),
		"neu.csv", "neu.PDF.svg", "neu", "neu.exe", "neu.html", "neu.docx"} {
		if _, err := st.Rename(ctx, o1, f.ID, n); !errors.Is(err, userfiles.ErrInvalidName) {
			t.Fatalf("name %q: %v", n, err)
		}
	}
}

func TestStoreUsage(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)
	f := mustInsert(t, st, newFile(o1, sha("d"), 5))

	none, err := st.Usage(ctx, o1, f.ID)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("no copies: %#v %v", none, err)
	}
	kbA := seedKBNamed(t, pool, "a-kb", "private")
	kbB := seedKBNamed(t, pool, "b-kb", "public")
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid,$2::uuid,'admin')`, kbA, o1); err != nil {
		t.Fatalf("member: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id=$1::uuid`, kbA) }) //nolint:errcheck
	addCopy(t, pool, kbA, f.ID)
	addCopy(t, pool, kbB, f.ID)

	rows, err := st.Usage(ctx, o1, f.ID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("usage: %#v %v", rows, err)
	}
	if rows[0].ID != kbA || rows[0].Name != "a-kb" || rows[0].Visibility != "private" || rows[0].MemberCount != 1 {
		t.Fatalf("row0: %#v", rows[0])
	}
	if rows[1].ID != kbB || rows[1].Visibility != "public" || rows[1].MemberCount != 0 {
		t.Fatalf("row1: %#v", rows[1])
	}
	if rows[0].CitedOnly || rows[1].CitedOnly {
		t.Fatalf("copies listed as cited only: %#v", rows)
	}

	// Migration 0118: a topic that only cites a removed copy whose old
	// version is f comes last, marked; a topic with a copy is not repeated.
	kbC := seedKBNamed(t, pool, "c-kb", "private")
	for _, kb := range []string{kbA, kbC} {
		if _, err := pool.Exec(ctx, `INSERT INTO file_replacements (old_file_id, kb_id, new_file_id, old_user_file_id, old_name)
			VALUES (gen_random_uuid(), $1::uuid, gen_random_uuid(), $2::uuid, 'old.pdf')`, kb, f.ID); err != nil {
			t.Fatalf("seed replacement: %v", err)
		}
	}
	rows, err = st.Usage(ctx, o1, f.ID)
	if err != nil || len(rows) != 3 || rows[2].ID != kbC || !rows[2].CitedOnly || rows[0].CitedOnly {
		t.Fatalf("usage with citations: %#v %v", rows, err)
	}
	if _, err := st.Usage(ctx, o2, f.ID); !errors.Is(err, userfiles.ErrNotFound) {
		t.Fatalf("other owner: %v", err)
	}
	if _, err := st.Usage(ctx, o1, "junk"); !errors.Is(err, userfiles.ErrNotFound) {
		t.Fatalf("junk id: %v", err)
	}
}

func TestStoreUsedBytes(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)
	if n, err := st.UsedBytes(ctx, o1); err != nil || n != 0 {
		t.Fatalf("empty: %d %v", n, err)
	}
	a := mustInsert(t, st, newFile(o1, sha("e"), 100))
	mustInsert(t, st, newFile(o1, sha("f"), 20))
	mustInsert(t, st, newFile(o2, sha("e"), 999))
	addCopy(t, pool, seedKB(t, pool), a.ID)
	addCopy(t, pool, seedKB(t, pool), a.ID)
	if n, err := st.UsedBytes(ctx, o1); err != nil || n != 120 {
		t.Fatalf("used=%d err=%v want 120", n, err)
	}
	chat := newFile(o1, sha("g"), 7)
	chat.Scope = userfiles.ScopeChat
	mustInsert(t, st, chat)
	if n, err := st.UsedBytes(ctx, o1); err != nil || n != 127 {
		t.Fatalf("used=%d err=%v want 127 (chat attachments count)", n, err)
	}
	if n, err := st.ChatAttachmentBytes(ctx, o1); err != nil || n != 7 {
		t.Fatalf("chat bytes=%d err=%v want 7", n, err)
	}
}

func TestStoreQuotaOverride(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o := seedUser(t, pool)
	if q, err := st.QuotaOverride(ctx, o); err != nil || q != nil {
		t.Fatalf("default: %v %v", q, err)
	}
	pool.Exec(ctx, `UPDATE users SET file_quota_bytes=10 WHERE id=$1::uuid`, o) //nolint:errcheck
	if q, err := st.QuotaOverride(ctx, o); err != nil || q == nil || *q != 10 {
		t.Fatalf("set: %v %v", q, err)
	}
}

func TestStoreListIDsByOwner(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	o1, o2 := seedUser(t, pool), seedUser(t, pool)
	a := mustInsert(t, st, newFile(o1, sha("7"), 1))
	b := mustInsert(t, st, newFile(o1, sha("8"), 1))
	mustInsert(t, st, newFile(o2, sha("9"), 1))
	ids, err := st.ListIDsByOwner(ctx, o1)
	if err != nil || len(ids) != 2 {
		t.Fatalf("ids: %v %v", ids, err)
	}
	if !((ids[0] == a.ID && ids[1] == b.ID) || (ids[0] == b.ID && ids[1] == a.ID)) {
		t.Fatalf("ids mismatch: %v", ids)
	}
	if ids, err := st.ListIDsByOwner(ctx, seedUser(t, pool)); err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("empty: %#v %v", ids, err)
	}
}

func TestListedByHash(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	owner, other := seedUser(t, pool), seedUser(t, pool)
	kb := seedKBNamed(t, pool, "linked topic", "public")
	listed := mustInsert(t, st, newFile(owner, sha("1"), 5))
	copyID := addCopy(t, pool, kb, listed.ID)
	attachment := newFile(owner, sha("2"), 5)
	attachment.Scope = userfiles.ScopeChat
	mustInsert(t, st, attachment)
	page := newFile(owner, sha("3"), 5)
	page.Origin = userfiles.OriginURL
	mustInsert(t, st, page)
	pageCopy := addCopy(t, pool, kb, page.ID)
	if _, err := pool.Exec(ctx, `UPDATE files SET origin='url' WHERE id=$1`, pageCopy); err != nil {
		t.Fatal(err)
	}

	got, err := st.ListedByHash(ctx, owner, listed.SHA256, "")
	if err != nil || got.ID != listed.ID || got.Name != listed.Name || !got.CreatedAt.Equal(listed.CreatedAt) ||
		len(got.KBs) != 1 || got.KBs[0] != (userfiles.KBLink{KBID: kb, FileID: copyID, Status: "completed"}) {
		t.Fatalf("listed file = %+v, err %v", got, err)
	}
	for _, tc := range []struct{ owner, hash string }{{other, listed.SHA256}, {owner, attachment.SHA256}, {owner, page.SHA256}, {owner, sha("4")}} {
		if _, err := st.ListedByHash(ctx, tc.owner, tc.hash, listed.ID); !errors.Is(err, userfiles.ErrNotFound) {
			t.Fatalf("lookup %+v: %v", tc, err)
		}
	}
}

func TestSeparateCopiesAndOrdinaryDedup(t *testing.T) {
	pool := openMainPool(t)
	st := userfiles.NewStore(pool)
	ctx := context.Background()
	owner := seedUser(t, pool)
	hash := sha("d")
	copyFile := newFile(owner, hash, 5)
	copyFile.SeparateCopy = true
	first := mustInsert(t, st, copyFile)
	copyFile = newFile(owner, hash, 5)
	copyFile.SeparateCopy = true
	second := mustInsert(t, st, copyFile)
	check := func(preferred, id string) {
		t.Helper()
		got, err := st.ListedByHash(ctx, owner, hash, preferred)
		if err != nil || got.ID != id {
			t.Fatalf("listed match for %q = %+v, %v; want %s", preferred, got, err, id)
		}
	}
	check("", first.ID)
	check(second.ID, second.ID)
	ordinary := mustInsert(t, st, newFile(owner, hash, 5))
	check("", ordinary.ID)
	if candidates, err := st.VersionCandidates(ctx, owner, ordinary.ID); err != nil || len(candidates) != 0 {
		t.Fatalf("identical versions = %v, %v", candidates, err)
	}
	check(uuid.NewString(), ordinary.ID)
	check(first.ID, first.ID)
	got, created, err := st.Insert(ctx, newFile(owner, hash, 5))
	if err != nil || created || got.ID != ordinary.ID {
		t.Fatalf("ordinary dedup = %+v, %v, %v", got, created, err)
	}
	found, err := userfiles.NewAdoptStore(pool).FindBySHA(ctx, owner, hash)
	if err != nil || found.ID != ordinary.ID {
		t.Fatalf("adoption = %+v, %v", found, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM user_files WHERE id=$1`, ordinary.ID); err != nil {
		t.Fatal(err)
	}
	check("", first.ID)
	found, err = userfiles.NewAdoptStore(pool).FindBySHA(ctx, owner, hash)
	if err != nil || found != nil {
		t.Fatalf("adoption with only separate copies = %+v, %v", found, err)
	}
	next := mustInsert(t, st, newFile(owner, hash, 5))
	if next.ID == ordinary.ID || next.ID == first.ID || next.ID == second.ID {
		t.Fatal("ordinary upload reused a separate or deleted row")
	}
	check("", next.ID)
}
