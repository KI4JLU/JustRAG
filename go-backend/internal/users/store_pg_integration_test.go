//go:build integration

package users

import (
	"context"
	"errors"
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

// TestUpdateUserGuarded_PG checks the guarded write against Postgres. Oracle:
// the row as another connection reads it — the hook runs before the commit
// (the new hash is not visible yet), a hook error rolls the write back, and a
// guard that no longer matches writes nothing and skips the hook.
func TestUpdateUserGuarded_PG(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	store := NewStore(pool)
	newHash := "new-hash"
	update := UserUpdate{PasswordHash: &newHash}

	t.Run("hook runs before commit, then the write lands", func(t *testing.T) {
		id := insertLocalUser(t, pool, "old-hash", "user")
		var seenDuringHook string
		row, err := store.UpdateUserGuarded(ctx, id, update, UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: "local"},
			func(context.Context) error { seenDuringHook = storedHash(t, pool, id); return nil })
		if err != nil || row == nil {
			t.Fatalf("row=%v err=%v", row, err)
		}
		if seenDuringHook != "old-hash" {
			t.Errorf("hook saw %q from another connection, want the uncommitted old hash", seenDuringHook)
		}
		if got := storedHash(t, pool, id); got != newHash {
			t.Errorf("after commit hash = %q, want %q", got, newHash)
		}
	})

	t.Run("hook error rolls back", func(t *testing.T) {
		id := insertLocalUser(t, pool, "old-hash", "user")
		_, err := store.UpdateUserGuarded(ctx, id, update, UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: "local"},
			func(context.Context) error { return errors.New("redis down") })
		if err == nil {
			t.Fatal("want the hook error")
		}
		if got := storedHash(t, pool, id); got != "old-hash" {
			t.Errorf("hash = %q after a failed hook, want old-hash", got)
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
			hookRan := false
			row, err := store.UpdateUserGuarded(ctx, id, update, tc.guard, func(context.Context) error { hookRan = true; return nil })
			if err != nil || row != nil {
				t.Fatalf("row=%v err=%v, want nil, nil", row, err)
			}
			if hookRan {
				t.Error("hook ran although the guard matched nothing")
			}
			if got := storedHash(t, pool, id); got != "old-hash" {
				t.Errorf("hash = %q, want old-hash", got)
			}
		})
	}
}

// TestUpdateUserGuarded_SpendsLinks_PG: a password set through the profile
// route ends every open setup or reset link (migration 0109), so a link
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
		UserGuard{PasswordHash: "old-hash", Role: "user", AuthMethod: AuthMethodLocal},
		func(context.Context) error { return nil }); err != nil {
		t.Fatalf("UpdateUserGuarded: %v", err)
	}
	var open int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_password_tokens WHERE user_id = $1 AND used_at IS NULL`, id).Scan(&open)
	if open != 0 {
		t.Errorf("open links = %d, want 0", open)
	}
}
