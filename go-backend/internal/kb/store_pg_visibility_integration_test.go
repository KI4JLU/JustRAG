//go:build integration

// Integration tests for migration 0065: visibility as the write-side truth,
// is_global as a generated mirror, and membership-based public listings.
// Require a live main Postgres; skipped when DB_* env is unset. Pool/skip
// pattern follows internal/kbmembers/store_pg_integration_test.go.

package kb_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/adminglobalkbs"
	"github.com/justrag/go-backend/internal/kb"
)

func visPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("migration 0065 tests require DB_* env (main Postgres)")
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// insertVisKB inserts a KB with the given visibility and returns its id.
func insertVisKB(t *testing.T, pool *pgxpool.Pool, name, visibility string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	err := pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, visibility)
		VALUES ($1, $2) RETURNING id::text`, name, visibility).Scan(&id)
	if err != nil {
		t.Fatalf("insert kb %s: %v", name, err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, id) //nolint:errcheck
	})
	return id
}

// TestIsGlobalMirrorsVisibility pins the generated column's contract: it is a
// pure function of visibility, in both directions, without any application
// write.
func TestIsGlobalMirrorsVisibility(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()
	id := insertVisKB(t, pool, "mig0065-public", "public")

	var isGlobal bool
	if err := pool.QueryRow(ctx,
		`SELECT is_global FROM knowledge_bases WHERE id = $1::uuid`, id).Scan(&isGlobal); err != nil {
		t.Fatalf("select is_global: %v", err)
	}
	if !isGlobal {
		t.Fatal("visibility='public' must yield is_global=true")
	}

	if _, err := pool.Exec(ctx,
		`UPDATE knowledge_bases SET visibility = 'private' WHERE id = $1::uuid`, id); err != nil {
		t.Fatalf("update visibility: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT is_global FROM knowledge_bases WHERE id = $1::uuid`, id).Scan(&isGlobal); err != nil {
		t.Fatalf("re-select is_global: %v", err)
	}
	if isGlobal {
		t.Fatal("visibility='private' must yield is_global=false")
	}
}

// TestIsGlobalNotWritable is the guard that keeps a stale write path from
// silently diverging: any INSERT/UPDATE naming is_global must fail loudly.
func TestIsGlobalNotWritable(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()
	// Cleanup vor der Pruefung registrieren: schlaegt der Guard fehl, existiert
	// die Zeile, und ein t.Fatal danach wuerde sie sonst liegen lassen. Genau
	// das ist in der RED-Phase von Task 1 passiert.
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE name = 'mig0065-write'`) //nolint:errcheck
	})
	_, err := pool.Exec(ctx,
		`INSERT INTO knowledge_bases (name, is_global) VALUES ('mig0065-write', true)`)
	if err == nil {
		t.Fatal("writing the generated is_global column must fail")
	}
	if !strings.Contains(err.Error(), "generated") && !strings.Contains(err.Error(), "428C9") {
		t.Fatalf("expected a generated-column error, got: %v", err)
	}
}

// TestBackfillInvariant asserts what the backfill guarantees for every
// pre-existing row: is_global and visibility agree. A row where they disagree
// means the backfill missed it.
func TestBackfillInvariant(t *testing.T) {
	pool := visPool(t)
	var mismatches int
	if err := pool.QueryRow(context.Background(), `
		SELECT COUNT(*)::int FROM knowledge_bases
		WHERE is_global <> (visibility = 'public')`).Scan(&mismatches); err != nil {
		t.Fatalf("count mismatches: %v", err)
	}
	if mismatches != 0 {
		t.Fatalf("%d rows where is_global and visibility disagree", mismatches)
	}
}

// TestCreateGlobalKBWritesVisibility pins that the admin create path writes
// the new column, not the generated one. Before this task it fails against
// the 0065 schema — which is exactly why the write path cannot lag behind.
func TestCreateGlobalKBWritesVisibility(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()

	store := adminglobalkbs.NewStore(pool)
	row, err := store.CreateGlobalKB(ctx, adminglobalkbs.GlobalKBCreate{Name: "mig0065-create"})
	if err != nil {
		t.Fatalf("CreateGlobalKB: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, row.ID) //nolint:errcheck
	})

	var visibility string
	var isGlobal bool
	if err := pool.QueryRow(ctx,
		`SELECT visibility, is_global FROM knowledge_bases WHERE id = $1::uuid`,
		row.ID).Scan(&visibility, &isGlobal); err != nil {
		t.Fatalf("select: %v", err)
	}
	if visibility != "public" || !isGlobal {
		t.Fatalf("want visibility=public/is_global=true, got %q/%v", visibility, isGlobal)
	}
}

func TestGlobalListUsesMembership(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()
	store := kb.NewStore(pool)
	user := insertUser(t, pool, "kb-global-list-user")

	joined := insertPublicKB(t, pool, "kb-global-joined", true)
	staged := insertPublicKB(t, pool, "kb-global-staged", false)
	unjoined := insertPublicKB(t, pool, "kb-global-unjoined", true)
	hidden := insertPublicKB(t, pool, "kb-global-hidden-staged", false)
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role)
		VALUES ($1, $3, 'view'), ($2, $3, 'admin')`, joined, staged, user)

	rows, err := store.ListGlobalKnowledgeBases(ctx, user, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{joined, staged} {
		if !containsKBID(rows, id) {
			t.Errorf("public membership %s is missing", id)
		}
	}
	for _, id := range []string{unjoined, hidden} {
		if containsKBID(rows, id) {
			t.Errorf("public KB %s is listed without membership", id)
		}
	}

	adminRows, err := store.ListGlobalKnowledgeBases(ctx, user, true)
	if err != nil {
		t.Fatal(err)
	}
	// A system admin chats with a staged topic through their rung, with a
	// published one only once joined (kbaccess.RequiresJoin).
	for _, id := range []string{joined, staged, hidden} {
		if !containsKBID(adminRows, id) {
			t.Errorf("public KB %s is missing from admin models", id)
		}
	}
	if containsKBID(adminRows, unjoined) {
		t.Errorf("published public KB %s is listed for a system admin without membership", unjoined)
	}
}

func containsKBID(rows []kb.KBRow, id string) bool {
	for _, r := range rows {
		if r.ID == id {
			return true
		}
	}
	return false
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// TestGetKnowledgeBaseReturnsUnjoinedPublicKB pins the reason
// GetKnowledgeBase exists at all: the discovery panel opens public KBs the
// caller has *not* joined, and those are absent from
// ListGlobalKnowledgeBases by construction. A mocked handler test cannot
// catch a regression here — it would stub out the very predicate at issue,
// namely that this query carries no visibility filter of its own (access is
// the route chain's job).
func TestGetKnowledgeBaseReturnsUnjoinedPublicKB(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()
	store := kb.NewStore(pool)

	var userID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role)
		VALUES ('kbget-stranger', 'x-not-a-real-hash', 'user') RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, userID) }) //nolint:errcheck

	kbID := insertVisKB(t, pool, "kbget-published", "public")
	mustExec(t, pool, `UPDATE knowledge_bases SET is_published = true WHERE id = $1::uuid`, kbID)

	// Precondition: the list endpoint genuinely hides it from this caller.
	listed, err := store.ListGlobalKnowledgeBases(ctx, userID, false)
	if err != nil {
		t.Fatalf("ListGlobalKnowledgeBases: %v", err)
	}
	for _, r := range listed {
		if r.ID == kbID {
			t.Fatal("fixture is wrong: the KB is already in the caller's list, so this proves nothing")
		}
	}

	row, err := store.GetKnowledgeBase(ctx, kbID, userID)
	if err != nil {
		t.Fatalf("GetKnowledgeBase: %v", err)
	}
	if row == nil {
		t.Fatal("GetKnowledgeBase returned no row — the discovery panel could not open this KB")
	}
	if row.ID != kbID || row.Visibility != "public" {
		t.Fatalf("got id=%s visibility=%s, want id=%s visibility=public", row.ID, row.Visibility, kbID)
	}
	// my_role is the caller's own membership; a stranger has none.
	if row.MyRole != nil {
		t.Errorf("myRole = %q, want nil for a caller with no kb_members row", *row.MyRole)
	}
}

// A row that does not exist is (nil, nil), not an error — the handler turns
// that into 404.
func TestGetKnowledgeBaseMissingRow(t *testing.T) {
	pool := visPool(t)
	ctx := context.Background()
	store := kb.NewStore(pool)

	row, err := store.GetKnowledgeBase(ctx, "00000000-0000-0000-0000-000000000000", "00000000-0000-0000-0000-000000000000")
	if err != nil {
		t.Fatalf("GetKnowledgeBase: %v", err)
	}
	if row != nil {
		t.Fatalf("expected nil row, got %+v", row)
	}
}
