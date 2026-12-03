//go:build integration

// The JLU dictionary's owner (migration 0115 seeds the glossary, ensureGlossaryOwner names its
// owner) against a live main Postgres; skipped when DB_* env is unset. Everything runs in a
// transaction that is rolled back.

package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestEnsureGlossaryOwner(t *testing.T) {
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("requires DB_* env (main Postgres)")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// One snapshot for the whole test: other packages' integration tests run alongside and create
	// superadmins, which a fresh snapshot per statement would see after "no superadmin at all".
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() }) //nolint:errcheck

	raw, err := os.ReadFile("../../migrations/main/0115_jlu_dictionary_glossary.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(strings.TrimPrefix(string(raw), "-- +goose Up\n"), "-- +goose Down")
	must := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%.60s: %v", query, err)
		}
	}
	owner := func() (id string, n int) {
		t.Helper()
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(user_id::text), ''), count(*) FROM glossary_members
			WHERE glossary_id = $1::uuid AND role = 'owner'`, JLUDictionaryGlossaryID).Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		return id, n
	}
	user := func(username, role, created string) string {
		t.Helper()
		var id string
		if err := tx.QueryRowContext(ctx, `INSERT INTO users (username, password_hash, role, created_at)
			VALUES ($1, 'x-not-a-real-hash', $2, $3::timestamp) RETURNING id::text`, username, role, created).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// A database as the test wants it: the glossary just seeded, and no superadmin at all.
	must(`DELETE FROM glossaries WHERE id = $1::uuid`, JLUDictionaryGlossaryID)
	must(up)
	must(`UPDATE users SET role = 'user' WHERE role = 'superadmin'`)

	if err := ensureGlossaryOwner(ctx, tx, JLUDictionaryGlossaryID); err != nil {
		t.Fatal(err)
	}
	if _, n := owner(); n != 0 {
		t.Fatalf("no superadmin: %d owners, want none (the next run tries again)", n)
	}

	oldest := user("go-old-superadmin", "superadmin", "2001-01-01")
	user("go-new-superadmin", "superadmin", "2002-01-01")
	for run := 1; run <= 2; run++ {
		if err := ensureGlossaryOwner(ctx, tx, JLUDictionaryGlossaryID); err != nil {
			t.Fatal(err)
		}
		if id, n := owner(); id != oldest || n != 1 {
			t.Fatalf("run %d: owner %q (%d), want the oldest superadmin %q alone", run, id, n, oldest)
		}
	}

	// A superadmin the glossary was shared with already is promoted, not tripped over.
	must(`DELETE FROM glossary_members WHERE glossary_id = $1::uuid`, JLUDictionaryGlossaryID)
	must(`INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'viewer')`, JLUDictionaryGlossaryID, oldest)
	if err := ensureGlossaryOwner(ctx, tx, JLUDictionaryGlossaryID); err != nil {
		t.Fatal(err)
	}
	if id, n := owner(); id != oldest || n != 1 {
		t.Fatalf("a member: owner %q (%d), want the oldest superadmin %q alone", id, n, oldest)
	}

	// A transfer sticks: the glossary has an owner, so nothing changes.
	other := user("go-other", "user", "2003-01-01")
	must(`UPDATE glossary_members SET role = 'admin' WHERE glossary_id = $1::uuid AND user_id = $2::uuid`, JLUDictionaryGlossaryID, oldest)
	must(`INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, JLUDictionaryGlossaryID, other)
	if err := ensureGlossaryOwner(ctx, tx, JLUDictionaryGlossaryID); err != nil {
		t.Fatal(err)
	}
	if id, n := owner(); id != other || n != 1 {
		t.Fatalf("after a transfer: owner %q (%d), want %q alone", id, n, other)
	}
}

// Several runs at once (rolling deploys, an init container beside a pod) end with one owner and no error.
func TestEnsureGlossaryOwnerConcurrently(t *testing.T) {
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("requires DB_* env (main Postgres)")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var superadmins int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'superadmin'`).Scan(&superadmins); err != nil {
		t.Fatal(err)
	}
	if superadmins == 0 {
		t.Skip("needs a superadmin in the database")
	}
	// A glossary of its own, so the test touches nothing that exists; deleting it removes its members.
	var id string
	if err := db.QueryRowContext(ctx, `INSERT INTO glossaries (name) VALUES ('go-owner-race') RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.ExecContext(ctx, `DELETE FROM glossaries WHERE id = $1::uuid`, id) }) //nolint:errcheck

	const runs = 10
	errs := make(chan error, runs)
	start := make(chan struct{})
	for range runs {
		go func() {
			<-start
			errs <- ensureGlossaryOwner(ctx, db, id)
		}()
	}
	close(start)
	for range runs {
		if err := <-errs; err != nil {
			t.Errorf("a concurrent run failed: %v", err)
		}
	}
	var owners int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM glossary_members WHERE glossary_id = $1::uuid AND role = 'owner'`, id).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if owners != 1 {
		t.Errorf("%d owners, want 1", owners)
	}
}
