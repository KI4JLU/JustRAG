//go:build integration

package users

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || name == "" {
		t.Skip("DB_HOST/DB_NAME not set")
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

// insertLocalUser creates a local user with the given hash and role.
func insertLocalUser(t *testing.T, pool *pgxpool.Pool, hash, role string) string {
	t.Helper()
	var id string
	username := fmt.Sprintf("pwguard-%s-%d", t.Name(), time.Now().UnixNano())
	if len(username) > 50 {
		username = username[len(username)-50:]
	}
	err := pool.QueryRow(context.Background(),
		`INSERT INTO users (username, password_hash, role) VALUES ($1, $2, $3) RETURNING id`,
		username, hash, role).Scan(&id)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id) })
	return id
}

func storedHash(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var h string
	if err := pool.QueryRow(context.Background(), `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&h); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return h
}

func sessionVersion(t *testing.T, pool *pgxpool.Pool, id string) int64 {
	t.Helper()
	var v int64
	if err := pool.QueryRow(context.Background(), `SELECT session_version FROM users WHERE id = $1`, id).Scan(&v); err != nil {
		t.Fatalf("read session_version: %v", err)
	}
	return v
}

// TestUpdateUserGuarded_PG checks the guarded write against Postgres. Oracle:
// the row as another connection reads it — a matching guard writes the new
// hash and raises the session generation by one in the same statement (the
// returned row carries it); a guard that no longer matches writes nothing
// and leaves the generation; a profile-only change leaves it too.
func TestUpdateUserGuarded_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	store := NewStore(pool)
	newHash := "new-hash"
	update := UserUpdate{PasswordHash: &newHash}

	t.Run("password lands with a new generation", func(t *testing.T) {
		id := insertLocalUser(t, pool, "old-hash", "user")
		before := sessionVersion(t, pool, id)
		row, err := store.UpdateUserGuarded(ctx, id, update, UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: "local"})
		if err != nil || row == nil {
			t.Fatalf("row=%v err=%v", row, err)
		}
		if got := storedHash(t, pool, id); got != newHash {
			t.Errorf("after commit hash = %q, want %q", got, newHash)
		}
		if got := sessionVersion(t, pool, id); got != before+1 || row.SessionVersion != before+1 {
			t.Errorf("session_version = %d (returned %d), want %d", got, row.SessionVersion, before+1)
		}
	})

	t.Run("profile-only change keeps the generation", func(t *testing.T) {
		id := insertLocalUser(t, pool, "old-hash", "user")
		before := sessionVersion(t, pool, id)
		name := "Alicia"
		if _, err := store.UpdateUser(ctx, id, UserUpdate{FirstName: &name}); err != nil {
			t.Fatal(err)
		}
		if got := sessionVersion(t, pool, id); got != before {
			t.Errorf("session_version = %d, want %d", got, before)
		}
	})

	for _, tc := range []struct {
		name  string
		guard UserGuard
	}{
		{"password changed meanwhile", UserGuard{PasswordHash: "other-hash", Role: "user", AuthMethod: "local"}},
		{"promoted meanwhile", UserGuard{PasswordHash: "old-hash", Role: "admin", AuthMethod: "local"}},
		{"not local", UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: "ldap"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := insertLocalUser(t, pool, "old-hash", "user")
			before := sessionVersion(t, pool, id)
			row, err := store.UpdateUserGuarded(ctx, id, update, tc.guard)
			if err != nil || row != nil {
				t.Fatalf("row=%v err=%v, want nil, nil", row, err)
			}
			if got := storedHash(t, pool, id); got != "old-hash" {
				t.Errorf("hash = %q, want old-hash", got)
			}
			if got := sessionVersion(t, pool, id); got != before {
				t.Errorf("session_version = %d, want %d", got, before)
			}
		})
	}
}

// TestSessionVersion_PG: the auth middleware's generation read. Oracle: the
// column as written — a present user's value with found=true; a missing or
// disabled user found=false without an error (neither holds a session).
func TestSessionVersion_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	store := NewStore(pool)
	id := insertLocalUser(t, pool, "old-hash", "user")
	if _, err := pool.Exec(ctx, `UPDATE users SET session_version = 7 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	v, found, err := store.SessionVersion(ctx, id)
	if err != nil || !found || v != 7 {
		t.Errorf("SessionVersion = %d, %v, %v; want 7, true, nil", v, found, err)
	}
	v, found, err = store.SessionVersion(ctx, "00000000-0000-0000-0000-00000000beef")
	if err != nil || found || v != 0 {
		t.Errorf("missing user = %d, %v, %v; want 0, false, nil", v, found, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, found, err = store.SessionVersion(ctx, id); err != nil || found {
		t.Errorf("disabled user: found %v, %v; want false, nil", found, err)
	}
}

// TestUpdateUserGuarded_SpendsLinks_PG: a password set through the profile
// route ends every open setup or reset link (migration 0111), so a link
// handed out earlier cannot overwrite it.
func TestUpdateUserGuarded_SpendsLinks_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	id := insertLocalUser(t, pool, "old-hash", "user")
	if _, err := pool.Exec(ctx, `INSERT INTO user_password_tokens (user_id, token_hash, purpose, expires_at)
		VALUES ($1, $2, 'reset', now() + interval '1 hour')`, id, fmt.Sprintf("h-%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}
	newHash := "new-hash"
	s := NewStore(pool)
	if _, err := s.UpdateUserGuarded(ctx, id, UserUpdate{PasswordHash: &newHash},
		UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: AuthMethodLocal}); err != nil {
		t.Fatalf("UpdateUserGuarded: %v", err)
	}
	var open int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_password_tokens WHERE user_id = $1 AND used_at IS NULL`, id).Scan(&open)
	if open != 0 {
		t.Errorf("open links = %d, want 0", open)
	}
}

// TestSessionVersionTrigger_PG: the trigger of migration 0113 for writers
// that do not raise the generation themselves (a server of the previous
// version, ad-hoc SQL). Oracle: the migration's rule — a raw change of the
// password hash, role or username, or a disable, raises it by exactly one;
// a profile edit, an enable, and a statement that sets session_version
// itself (the application's own bump: no second raise) do not add to it.
func TestSessionVersionTrigger_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	id := insertLocalUser(t, pool, "old-hash", "user")
	for _, tc := range []struct {
		name string
		sql  string
		add  int64
	}{
		{"password hash", `UPDATE users SET password_hash = 'raw-hash' WHERE id = $1`, 1},
		{"role", `UPDATE users SET role = 'api-user' WHERE id = $1`, 1},
		{"username", `UPDATE users SET username = username || '-r' WHERE id = $1`, 1},
		{"disable", `UPDATE users SET disabled_at = now() WHERE id = $1`, 1},
		{"disable again", `UPDATE users SET disabled_at = now() WHERE id = $1`, 0},
		{"enable", `UPDATE users SET disabled_at = NULL WHERE id = $1`, 0},
		{"profile names", `UPDATE users SET first_name = 'Ada', last_name = 'L', email = 'ada@example.org' WHERE id = $1`, 0},
		{"same role", `UPDATE users SET role = 'api-user' WHERE id = $1`, 0},
		{"app bump with a password", `UPDATE users SET password_hash = 'app-hash', session_version = session_version + 1 WHERE id = $1`, 1},
		{"app bump with a role", `UPDATE users SET role = 'user', session_version = session_version + 1 WHERE id = $1`, 1},
	} {
		before := sessionVersion(t, pool, id)
		if _, err := pool.Exec(ctx, tc.sql, id); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := sessionVersion(t, pool, id); got != before+tc.add {
			t.Errorf("%s: session_version %d, want %d", tc.name, got, before+tc.add)
		}
	}
}
