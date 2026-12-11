//go:build integration

// Cascade-delete tests require a live Postgres (knowledge_bases, files,
// chats, etc.). Gated by the `integration` build tag so `go test ./...`
// without the tag stays runnable on machines without docker.

package cascade_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/storage"
	"github.com/justrag/go-backend/internal/tabular"
)

// ---------------------------------------------------------------------------
// Test infrastructure — connects to the test main + vector DBs the same way
// internal/kg and internal/vector do. Skipped when the env vars are unset
// (e.g. `go test ./...` on a dev machine without the docker compose stack).
// ---------------------------------------------------------------------------

func openTestPools(t *testing.T) (mainPool *pgxpool.Pool, vectorPool *pgxpool.Pool) {
	t.Helper()
	mainPool = openPool(t, "DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME")
	if mainPool == nil {
		t.Skip("cascade DB tests require DB_* env (main Postgres)")
	}
	vectorPool = openPool(t, "VECTOR_DB_HOST", "VECTOR_DB_PORT", "VECTOR_DB_USER", "VECTOR_DB_PASSWORD", "VECTOR_DB_NAME")
	if vectorPool == nil {
		// Fall back to the main pool — ChunkService only needs information_schema
		// access to enumerate dimension tables; on a single-DB dev setup this works.
		vectorPool = mainPool
	}
	return mainPool, vectorPool
}

func openPool(t *testing.T, hostEnv, portEnv, userEnv, passEnv, nameEnv string) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv(hostEnv), os.Getenv(portEnv), os.Getenv(nameEnv)
	if host == "" || port == "" || name == "" {
		return nil
	}
	user := os.Getenv(userEnv)
	pass := os.Getenv(passEnv)
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(user), url.QueryEscape(pass), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New (%s): %v", nameEnv, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// seedFixture creates a unique user + KB + a few files/chats/generated_content
// rows. Returns the IDs and a cleanup func that nukes the user (FK cascades
// take care of any leftovers if the test fails mid-flight).
func seedFixture(t *testing.T, pool *pgxpool.Pool, kbIsGlobal bool) (userID, kbID string, fileIDs []string) {
	t.Helper()
	ctx := context.Background()

	username := fmt.Sprintf("cascade-test-%d-%d", os.Getpid(), nextSerial())
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'x')
		RETURNING id::text`, username).Scan(&userID)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() {
		// Best-effort: the cascade test should already have deleted the user.
		// If not, the FK cascade on users → KBs → files cleans up leftovers.
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1::uuid`, userID)
	})

	// Two KBs per fixture so DeleteUser tests can verify multi-KB cleanup.
	err = pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, user_id, description, visibility)
		VALUES ($1, $2::uuid, 'fixture', CASE WHEN $3 THEN 'public' ELSE 'private' END)
		RETURNING id::text`, "cascade-kb-"+username, userID, kbIsGlobal).Scan(&kbID)
	if err != nil {
		t.Fatalf("insert kb: %v", err)
	}

	// Insert 2 files with storage paths to verify storage cleanup.
	for i := range 2 {
		var id string
		err = pool.QueryRow(ctx, `
			INSERT INTO files (kb_id, name, type, storage_path)
			VALUES ($1::uuid, $2, 'text/plain', $3)
			RETURNING id::text`,
			kbID, fmt.Sprintf("file-%d.txt", i),
			fmt.Sprintf("%s/%s/file-%d.txt", username, kbID, i)).Scan(&id)
		if err != nil {
			t.Fatalf("insert file: %v", err)
		}
		fileIDs = append(fileIDs, id)
	}

	// Add a chat — exercises the chats delete step and proves messages are
	// FK-cascaded out.
	_, err = pool.Exec(ctx, `
		INSERT INTO chats (kb_id, user_id, title) VALUES ($1::uuid, $2::uuid, 'fixture')`,
		kbID, userID)
	if err != nil {
		t.Fatalf("insert chat: %v", err)
	}

	// generated_content + share so we test those steps too.
	_, err = pool.Exec(ctx, `
		INSERT INTO generated_content (kb_id, user_id, type, title, content)
		VALUES ($1::uuid, $2::uuid, 'note', 't', '{}'::jsonb)`, kbID, userID)
	if err != nil {
		t.Fatalf("insert generated_content: %v", err)
	}

	// Need a second user to share with — knowledge_base_shares has user_id FK.
	var shareeID string
	shareeName := username + "-sharee"
	err = pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'x')
		RETURNING id::text`, shareeName).Scan(&shareeID)
	if err != nil {
		t.Fatalf("insert sharee: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1::uuid`, shareeID)
	})
	_, err = pool.Exec(ctx, `
		INSERT INTO knowledge_base_shares (kb_id, user_id, permission)
		VALUES ($1::uuid, $2::uuid, 'view')`, kbID, shareeID)
	if err != nil {
		t.Fatalf("insert share: %v", err)
	}

	if kbIsGlobal {
		_, err = pool.Exec(ctx, `
			INSERT INTO global_kb_editors (kb_id, user_id) VALUES ($1::uuid, $2::uuid)`,
			kbID, shareeID)
		if err != nil {
			t.Fatalf("insert global_kb_editor: %v", err)
		}
	}

	return userID, kbID, fileIDs
}

var serialCounter uint64

func nextSerial() uint64 { return atomic.AddUint64(&serialCounter, 1) }

// localFS returns a Storage rooted in t.TempDir() and pre-populates it with
// the two storage paths the fixture inserts into files. The deleter must
// remove these.
func localFS(t *testing.T, mainPool *pgxpool.Pool, kbID string) storage.Storage {
	t.Helper()
	dir := t.TempDir()
	stor, err := storage.New(storage.Config{DataDir: dir})
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	// Mirror the storage layout the fixture promised by inserting empty
	// files at each storage_path. Then DeleteFile will actually delete
	// something instead of silently no-op'ing.
	rows, err := mainPool.Query(context.Background(),
		`SELECT storage_path FROM files WHERE kb_id = $1::uuid AND storage_path IS NOT NULL`, kbID)
	if err != nil {
		t.Fatalf("read storage paths: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			t.Fatalf("scan path: %v", err)
		}
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte("contents"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	return stor
}

// spyInvalidator records every call to InvalidateQueryCache so tests can
// assert the cascade hook fired.
type spyInvalidator struct {
	calls []string
	err   error
}

func (s *spyInvalidator) InvalidateQueryCache(_ context.Context, kbID string) error {
	s.calls = append(s.calls, kbID)
	return s.err
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestDeleteKB_RemovesAllAssets(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	userID, kbID, _ := seedFixture(t, mainPool, false)
	stor := localFS(t, mainPool, kbID)

	d := cascade.New(mainPool, vectorPool, stor)
	spy := &spyInvalidator{}
	d.SetQueryCacheInvalidator(spy)

	if err := d.DeleteKB(context.Background(), kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}

	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM files WHERE kb_id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM chats WHERE kb_id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM generated_content WHERE kb_id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_base_shares WHERE kb_id = $1::uuid`, kbID)
	// User must remain (we deleted a single KB, not the user).
	assertCountOne(t, mainPool, `SELECT count(*) FROM users WHERE id = $1::uuid`, userID)

	if len(spy.calls) != 1 || spy.calls[0] != kbID {
		t.Errorf("query cache invalidator: calls=%v, want [%s]", spy.calls, kbID)
	}
}

// Best-effort: even if the invalidator returns an error, DeleteKB must
// still succeed. The cache-invalidation hook is documented as fail-safe.
func TestDeleteKB_InvalidatorErrorIsNonFatal(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	_, kbID, _ := seedFixture(t, mainPool, false)
	stor := localFS(t, mainPool, kbID)

	d := cascade.New(mainPool, vectorPool, stor)
	d.SetQueryCacheInvalidator(&spyInvalidator{err: errors.New("redis down")})

	if err := d.DeleteKB(context.Background(), kbID); err != nil {
		t.Fatalf("DeleteKB should swallow invalidator error, got %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kbID)
}

// Nil invalidator is a no-op. The KB still gets torn down.
func TestDeleteKB_NilInvalidatorIsNoOp(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	_, kbID, _ := seedFixture(t, mainPool, false)
	stor := localFS(t, mainPool, kbID)

	d := cascade.New(mainPool, vectorPool, stor)
	// Intentionally do NOT call SetQueryCacheInvalidator.

	if err := d.DeleteKB(context.Background(), kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kbID)
}

// DeleteUser must cascade through every KB the user owns, plus drop the
// user's row, plus invalidate every owned KB's query cache.
func TestDeleteUser_RemovesAllOwnedKBs(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	userID, kb1, _ := seedFixture(t, mainPool, false)

	// Add a second KB to the same user (different fixture would create a new
	// user, so insert directly here).
	var kb2 string
	err := mainPool.QueryRow(context.Background(),
		`INSERT INTO knowledge_bases (name, user_id, description)
		 VALUES ($1, $2::uuid, 'fixture-2') RETURNING id::text`,
		"second-kb-"+userID, userID).Scan(&kb2)
	if err != nil {
		t.Fatalf("second kb: %v", err)
	}

	stor := localFS(t, mainPool, kb1)
	d := cascade.New(mainPool, vectorPool, stor)
	spy := &spyInvalidator{}
	d.SetQueryCacheInvalidator(spy)

	if err := d.DeleteUser(context.Background(), userID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	assertCountZero(t, mainPool, `SELECT count(*) FROM users WHERE id = $1::uuid`, userID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kb1)
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kb2)

	// Both KBs should have triggered an invalidation. Order isn't
	// guaranteed; check set membership.
	got := map[string]bool{}
	for _, c := range spy.calls {
		got[c] = true
	}
	if len(got) != 2 || !got[kb1] || !got[kb2] {
		t.Errorf("invalidator calls = %v, want both %s and %s", spy.calls, kb1, kb2)
	}
}

func TestDeleteGlobalKB(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	_, kbID, _ := seedFixture(t, mainPool, true) // is_global = true
	stor := localFS(t, mainPool, kbID)

	d := cascade.New(mainPool, vectorPool, stor)
	if err := d.DeleteGlobalKB(context.Background(), kbID); err != nil {
		t.Fatalf("DeleteGlobalKB: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM global_kb_editors WHERE kb_id = $1::uuid`, kbID)
}

// DeleteGlobalKB must NOT delete a non-global KB even if the ID matches —
// the SQL is guarded by `WHERE id = $1 AND visibility = 'public'`. A bug that
// drops that guard would let any caller delete any KB by id.
func TestDeleteGlobalKB_RefusesNonGlobalKB(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	_, kbID, _ := seedFixture(t, mainPool, false) // is_global = false
	stor := localFS(t, mainPool, kbID)

	d := cascade.New(mainPool, vectorPool, stor)
	// DeleteGlobalKB runs the file/chunk/storage cleanup before the
	// guarded DB transaction, so files + storage CAN be removed even if
	// the KB row stays. The contract we're pinning is: the
	// knowledge_bases row remains.
	_ = d.DeleteGlobalKB(context.Background(), kbID)

	assertCountOne(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kbID)
}

// TestCascadeDropsTabularTables verifies that when a KB is deleted, the
// per-sheet tabular tables created for its files are physically dropped.
// tabular_catalog rows cascade via FK, but the DDL tables must be dropped
// explicitly — this test guards against regressions.
func TestCascadeDropsTabularTables(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)

	// Seed user + KB + files via the shared fixture. We'll reuse the first
	// seeded file ID for the tabular table.
	_, kbID, fileIDs := seedFixture(t, mainPool, false)
	fileID := fileIDs[0]

	ctx := context.Background()

	// Ruling R10: Phase-1's Materialize is gone (internal/tabular Task 4), so
	// this test creates the physical table + catalog row directly instead of
	// materializing a real spreadsheet — the cascade contract under test is
	// "the DDL table gets dropped on KB delete", not the materializer itself
	// (that's covered by internal/tabular's own integration tests).
	tableName := tabular.TableNameForRegion(fileID, 0, 0)
	if _, err := mainPool.Exec(ctx, fmt.Sprintf(
		`CREATE TABLE tabular.%q ("_rowid" bigint PRIMARY KEY, "product" text, "units" numeric)`, tableName)); err != nil {
		t.Fatalf("create tabular table: %v", err)
	}
	if err := tabular.NewCatalog(mainPool).Insert(ctx, tabular.CatalogEntry{
		FileID: fileID, KBID: kbID, SheetName: "data", TableName: tableName, FileName: "data.csv",
		Columns: []tabular.ColumnSpec{
			{Original: "Product", Name: "product", Type: tabular.TypeText},
			{Original: "Units", Name: "units", Type: tabular.TypeNumeric},
		},
		RowCount: 2, SheetKind: "table", HeaderRow: 0,
	}); err != nil {
		t.Fatalf("catalog insert: %v", err)
	}

	// Confirm the physical table exists before deletion.
	var existsBefore bool
	err := mainPool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables
		 WHERE table_schema='tabular' AND table_name=$1)`,
		tableName).Scan(&existsBefore)
	if err != nil {
		t.Fatalf("pre-delete existence check: %v", err)
	}
	if !existsBefore {
		t.Fatalf("tabular table %q should exist before KB deletion", tableName)
	}

	// Delete the KB via the cascade Deleter (same path as TestDeleteKB_RemovesAllAssets).
	stor := localFS(t, mainPool, kbID)
	d := cascade.New(mainPool, vectorPool, stor)
	if err := d.DeleteKB(ctx, kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}

	// After cascade-deleting the KB, the per-sheet table must not exist.
	var existsAfter bool
	err = mainPool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables
		 WHERE table_schema='tabular' AND table_name=$1)`,
		tableName).Scan(&existsAfter)
	if err != nil {
		t.Fatalf("post-delete existence check: %v", err)
	}
	if existsAfter {
		t.Fatalf("tabular table %q should have been dropped on KB delete", tableName)
	}
}

// Ein Einladungslink haengt an der KB und muss mit ihr verschwinden — das ist
// die Anforderung, die dieser Test als Regression pinnt. Heute wird das von
// ZWEI voneinander unabhaengigen Mechanismen garantiert, von denen jeder
// allein ausreicht: dem FK (kb_id ... ON DELETE CASCADE) und der expliziten
// DELETE-Zeile in deleteKBTransaction. Beide laufen in derselben Transaktion,
// es gibt keinen beobachtbaren Zwischenzustand — dieser Test kann deshalb
// NICHT erkennen, wenn die explizite Zeile allein entfernt wird (mutationsgetestet:
// sie bleibt gruen). Das ist hier akzeptabel, weil die Zeile ohnehin nur die
// Aufzaehlungs-Konvention dieser Datei erfuellt, nicht die Faelligkeit der
// Loeschung selbst — die haengt am FK. Ein Test, der beide Mechanismen
// zugleich pruefen will, muesste den FK vorruebergehend auf NO ACTION
// umstellen; das ist keine Aussage ueber den Produktionscode und wird bewusst
// nicht als staendiger Test gefuehrt (siehe Mutationsnachweis im Task-1-Report).
func TestDeleteKB_RemovesInviteLinks(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	_, kbID, _ := seedFixture(t, mainPool, false)
	stor := localFS(t, mainPool, kbID)

	ctx := context.Background()
	if _, err := mainPool.Exec(ctx, `
		INSERT INTO kb_invite_links (kb_id, token, role)
		VALUES ($1::uuid, 'cascade-test-token', 'view')`, kbID); err != nil {
		t.Fatalf("insert invite link: %v", err)
	}

	d := cascade.New(mainPool, vectorPool, stor)
	if err := d.DeleteKB(ctx, kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}

	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_invite_links WHERE kb_id = $1::uuid`, kbID)
}

// TestDeleteKBAndUser_RemoveInviteLinkRedemptions: the redemption records
// (migration 0087) leave with the KB whose link was redeemed and with the user
// who redeemed it. Like the tests around it, this pins the end state and
// cannot tell the explicit DELETE steps from the FKs' ON DELETE CASCADE.
// Oracle: raw COUNT(*) queries against rows this test inserted by hand.
func TestDeleteKBAndUser_RemoveInviteLinkRedemptions(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	ctx := context.Background()
	userID, kbID, _ := seedFixture(t, mainPool, false)

	var joiner string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id::text`,
		fmt.Sprintf("cascade-redeem-joiner-%d-%d", os.Getpid(), nextSerial())).Scan(&joiner); err != nil {
		t.Fatalf("insert joiner: %v", err)
	}
	t.Cleanup(func() { _, _ = mainPool.Exec(context.Background(), `DELETE FROM users WHERE id = $1::uuid`, joiner) })

	redeemed := func(kb string) {
		t.Helper()
		var linkID string
		if err := mainPool.QueryRow(ctx, `
			INSERT INTO kb_invite_links (kb_id, token, role) VALUES ($1::uuid, $2, 'view') RETURNING id::text`,
			kb, fmt.Sprintf("cascade-redeem-%d-%d", os.Getpid(), nextSerial())).Scan(&linkID); err != nil {
			t.Fatalf("insert link: %v", err)
		}
		if _, err := mainPool.Exec(ctx, `
			INSERT INTO kb_invite_link_redemptions (link_id, user_id) VALUES ($1::uuid, $2::uuid)`, linkID, joiner); err != nil {
			t.Fatalf("insert redemption: %v", err)
		}
	}

	redeemed(kbID)
	d := cascade.New(mainPool, vectorPool, localFS(t, mainPool, kbID))
	if err := d.DeleteKB(ctx, kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_invite_link_redemptions WHERE user_id = $1::uuid`, joiner)

	// The user side: the joiner redeems a link of another KB, then is deleted.
	var kb2 string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, user_id) VALUES ('cascade-redeem-kb2', $1::uuid) RETURNING id::text`,
		userID).Scan(&kb2); err != nil {
		t.Fatalf("insert kb2: %v", err)
	}
	redeemed(kb2)
	if err := d.DeleteUser(ctx, joiner); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_invite_link_redemptions WHERE user_id = $1::uuid`, joiner)
	// The link itself stays with its KB.
	assertCountOne(t, mainPool, `SELECT count(*) FROM kb_invite_links WHERE kb_id = $1::uuid`, kb2)
}

// TestDeleteKBAndUser_RemoveTopicFilters: the per-user topic filters
// (migration 0086) leave with the KB they point at and with the user who
// owns them. Like TestDeleteKB_RemovesInviteLinks above, this pins the end
// state and cannot tell the explicit DELETE steps from the FKs' ON DELETE
// CASCADE — the explicit lines follow this file's enumeration convention.
// Oracle: raw COUNT(*) queries against rows this test inserted by hand.
func TestDeleteKBAndUser_RemoveTopicFilters(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	ctx := context.Background()

	userID, kbID, _ := seedFixture(t, mainPool, false)
	// A second user who starred and tagged the first user's KB, so the KB
	// delete has someone else's rows to remove.
	var fan string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id::text`,
		fmt.Sprintf("cascade-filters-fan-%d-%d", os.Getpid(), nextSerial())).Scan(&fan); err != nil {
		t.Fatalf("insert fan: %v", err)
	}
	t.Cleanup(func() { _, _ = mainPool.Exec(context.Background(), `DELETE FROM users WHERE id = $1::uuid`, fan) })

	tag := func(user, kb string) {
		t.Helper()
		var catID string
		if err := mainPool.QueryRow(ctx, `
			INSERT INTO kb_user_categories (user_id, name) VALUES ($1::uuid, $2) RETURNING id::text`,
			user, "cascade-cat-"+kb).Scan(&catID); err != nil {
			t.Fatalf("insert category: %v", err)
		}
		if _, err := mainPool.Exec(ctx, `INSERT INTO kb_favorites (user_id, kb_id) VALUES ($1::uuid, $2::uuid)`, user, kb); err != nil {
			t.Fatalf("insert favorite: %v", err)
		}
		if _, err := mainPool.Exec(ctx, `
			INSERT INTO kb_user_category_links (user_id, category_id, kb_id) VALUES ($1::uuid, $2::uuid, $3::uuid)`,
			user, catID, kb); err != nil {
			t.Fatalf("insert link: %v", err)
		}
	}
	tag(fan, kbID)

	d := cascade.New(mainPool, vectorPool, localFS(t, mainPool, kbID))
	if err := d.DeleteKB(ctx, kbID); err != nil {
		t.Fatalf("DeleteKB: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_favorites WHERE kb_id = $1::uuid`, kbID)
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_user_category_links WHERE kb_id = $1::uuid`, kbID)
	// The fan's category is theirs, not the KB's.
	assertCountOne(t, mainPool, `SELECT count(*) FROM kb_user_categories WHERE user_id = $1::uuid`, fan)

	// Now the user side: the fan stars a KB of the fixture user, then the fan
	// is deleted. Their rows must go; the KB must stay.
	var kb2 string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, user_id) VALUES ('cascade-filters-kb2', $1::uuid) RETURNING id::text`,
		userID).Scan(&kb2); err != nil {
		t.Fatalf("insert kb2: %v", err)
	}
	tag(fan, kb2)
	if _, err := mainPool.Exec(ctx, `
		INSERT INTO kb_user_order (user_id, view_name, kb_ids) VALUES ($1::uuid, 'shared', ARRAY[$2::uuid])`,
		fan, kb2); err != nil {
		t.Fatalf("insert order: %v", err)
	}
	if err := d.DeleteUser(ctx, fan); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_favorites WHERE user_id = $1::uuid`, fan)
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_user_category_links WHERE user_id = $1::uuid`, fan)
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_user_categories WHERE user_id = $1::uuid`, fan)
	assertCountZero(t, mainPool, `SELECT count(*) FROM kb_user_order WHERE user_id = $1::uuid`, fan)
	assertCountOne(t, mainPool, `SELECT count(*) FROM knowledge_bases WHERE id = $1::uuid`, kb2)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func assertCountZero(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query: %v", err)
	}
	if n != 0 {
		t.Errorf("expected 0 rows for %q, got %d", query, n)
	}
}

func assertCountOne(t *testing.T, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count query: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 row for %q, got %d", query, n)
	}
}

// Deleting a user removes the glossaries they own with their members, pending
// invites, invite links and redemptions, and their own memberships in other
// people's glossaries, which stay (migration 0114).
func TestDeleteUser_GlossaryCleanup(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	ctx := context.Background()
	fixtureUser, kbID, _ := seedFixture(t, mainPool, false)

	newUser := func(suffix string) string {
		var id string
		if err := mainPool.QueryRow(ctx, `
			INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id::text`,
			fmt.Sprintf("cascade-gl-%s-%d-%d", suffix, os.Getpid(), nextSerial())).Scan(&id); err != nil {
			t.Fatalf("insert user: %v", err)
		}
		t.Cleanup(func() { mainPool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
		return id
	}
	gone, member := newUser("gone"), newUser("member")
	newGlossary := func(owner string) string {
		var id string
		if err := mainPool.QueryRow(ctx, `INSERT INTO glossaries (name) VALUES ('cascade') RETURNING id::text`).Scan(&id); err != nil {
			t.Fatalf("insert glossary: %v", err)
		}
		t.Cleanup(func() { mainPool.Exec(ctx, `DELETE FROM glossaries WHERE id = $1::uuid`, id) }) //nolint:errcheck
		if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, id, owner); err != nil {
			t.Fatalf("owner row: %v", err)
		}
		return id
	}
	owned, others := newGlossary(gone), newGlossary(fixtureUser)

	var link string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO glossary_invite_links (glossary_id, token, role) VALUES ($1::uuid, $2, 'viewer') RETURNING id::text`,
		owned, "cascade-token-"+owned).Scan(&link); err != nil {
		t.Fatalf("insert link: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'editor')`, owned, member); err != nil {
		t.Fatalf("member of the owned glossary: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_invite_redemptions (link_id, user_id) VALUES ($1::uuid, $2::uuid)`, link, member); err != nil {
		t.Fatalf("redemption of the owned glossary's link: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_pending_invites (glossary_id, username, role) VALUES ($1::uuid, 'someone', 'viewer')`, owned); err != nil {
		t.Fatalf("pending: %v", err)
	}
	// The user to delete also belongs to somebody else's glossary and used a link of it.
	var otherLink string
	if err := mainPool.QueryRow(ctx, `
		INSERT INTO glossary_invite_links (glossary_id, token, role) VALUES ($1::uuid, $2, 'viewer') RETURNING id::text`,
		others, "cascade-token-"+others).Scan(&otherLink); err != nil {
		t.Fatalf("insert other link: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'viewer')`, others, gone); err != nil {
		t.Fatalf("membership in the other glossary: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_invite_redemptions (link_id, user_id) VALUES ($1::uuid, $2::uuid)`, otherLink, gone); err != nil {
		t.Fatalf("redemption: %v", err)
	}

	d := cascade.New(mainPool, vectorPool, localFS(t, mainPool, kbID))
	if err := d.DeleteUser(ctx, gone); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	assertCountZero(t, mainPool, `SELECT count(*) FROM glossaries WHERE id = $1::uuid`, owned)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_members WHERE glossary_id = $1::uuid`, owned)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_invite_links WHERE glossary_id = $1::uuid`, owned)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_pending_invites WHERE glossary_id = $1::uuid`, owned)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_invite_redemptions WHERE link_id = $1::uuid`, link)
	// What was theirs in other people's glossaries goes; the glossary stays.
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_members WHERE user_id = $1::uuid`, gone)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_invite_redemptions WHERE user_id = $1::uuid`, gone)
	assertCountOne(t, mainPool, `SELECT count(*) FROM glossaries WHERE id = $1::uuid`, others)
	assertCountOne(t, mainPool, `SELECT count(*) FROM glossary_invite_links WHERE id = $1::uuid`, otherLink)
}

// A global glossary is everyone's reference: deleting its owner's account
// hands it to its oldest other admin, else to the oldest active superadmin,
// instead of deleting it with the account.
func TestDeleteUser_GlobalGlossaryHandedOn(t *testing.T) {
	mainPool, vectorPool := openTestPools(t)
	ctx := context.Background()
	_, kbID, _ := seedFixture(t, mainPool, false)

	newUser := func(suffix, role string) string {
		var id string
		if err := mainPool.QueryRow(ctx, `
			INSERT INTO users (username, password_hash, role) VALUES ($1, 'x', $2) RETURNING id::text`,
			fmt.Sprintf("cascade-glg-%s-%d-%d", suffix, os.Getpid(), nextSerial()), role).Scan(&id); err != nil {
			t.Fatalf("insert user: %v", err)
		}
		t.Cleanup(func() { mainPool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
		return id
	}
	gone := newUser("gone", "superadmin")
	admin, viewer := newUser("admin", "user"), newUser("viewer", "user")
	newGlobal := func() string {
		var id string
		if err := mainPool.QueryRow(ctx, `INSERT INTO glossaries (name, visibility) VALUES ('cascade-global', 'global') RETURNING id::text`).Scan(&id); err != nil {
			t.Fatalf("insert glossary: %v", err)
		}
		t.Cleanup(func() { mainPool.Exec(ctx, `DELETE FROM glossaries WHERE id = $1::uuid`, id) }) //nolint:errcheck
		if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, id, gone); err != nil {
			t.Fatalf("owner row: %v", err)
		}
		return id
	}
	withAdmin, withoutAdmin := newGlobal(), newGlobal()
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'admin'), ($1::uuid, $3::uuid, 'viewer')`, withAdmin, admin, viewer); err != nil {
		t.Fatalf("members: %v", err)
	}
	if _, err := mainPool.Exec(ctx, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'viewer')`, withoutAdmin, viewer); err != nil {
		t.Fatalf("members: %v", err)
	}
	var superadmins int
	if err := mainPool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'superadmin' AND disabled_at IS NULL AND id <> $1::uuid`, gone).Scan(&superadmins); err != nil {
		t.Fatal(err)
	}

	d := cascade.New(mainPool, vectorPool, localFS(t, mainPool, kbID))
	if err := d.DeleteUser(ctx, gone); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}

	assertCountOne(t, mainPool, `SELECT count(*) FROM glossaries WHERE id = $1::uuid`, withAdmin)
	assertCountOne(t, mainPool, `SELECT count(*) FROM glossaries WHERE id = $1::uuid`, withoutAdmin)
	var owner string
	if err := mainPool.QueryRow(ctx, `SELECT user_id::text FROM glossary_members WHERE glossary_id = $1::uuid AND role = 'owner'`, withAdmin).Scan(&owner); err != nil || owner != admin {
		t.Errorf("owner of the glossary with an admin = %q, %v; want the admin %q", owner, err, admin)
	}
	if superadmins > 0 {
		var role string
		if err := mainPool.QueryRow(ctx, `
			SELECT u.role FROM glossary_members m JOIN users u ON u.id = m.user_id
			WHERE m.glossary_id = $1::uuid AND m.role = 'owner'`, withoutAdmin).Scan(&role); err != nil || role != "superadmin" {
			t.Errorf("owner of the glossary without an admin: role %q, %v; want a superadmin", role, err)
		}
	}
	assertCountOne(t, mainPool, `SELECT count(*) FROM glossary_members WHERE glossary_id = $1::uuid AND user_id = $2::uuid AND role = 'viewer'`, withAdmin, viewer)
	assertCountZero(t, mainPool, `SELECT count(*) FROM glossary_members WHERE user_id = $1::uuid`, gone)
}
