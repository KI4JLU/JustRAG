//go:build integration

package authhandler_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/users"
)

// Oracle: CreateUser (the OIDC first login's insert) waits for the per-name
// advisory lock the admin account routes and LDAP provisioning hold while
// they write, and then refuses a username that exists in another letter
// case: the unique constraint alone is case-sensitive and would admit both.
func TestCreateUser_CaseVariants(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)
	ctx := context.Background()
	name := "oidcrace" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE LOWER(username) = $1`, name)
	})
	create := func(username string) error {
		sub := "sub-" + uuid.NewString()
		_, err := store.CreateUser(ctx, users.UserCreate{
			Username: username, PasswordHash: "$oidc$provisioned", AuthMethod: "oidc", Role: "user", ExternalID: &sub,
		})
		return err
	}

	// Another writer holds the lock and inserts one spelling.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('justrag.username:' || LOWER($1), 0))`, name); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users (username, password_hash, auth_method, role) VALUES ($1, 'x', 'local', 'user')`, strings.ToUpper(name)); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- create(name) }()
	select {
	case err := <-done:
		t.Fatalf("CreateUser returned (%v) while another writer held the name's lock", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, authhandler.ErrUsernameTaken) {
		t.Fatalf("after the other writer committed: err = %v, want ErrUsernameTaken", err)
	}

	if err := create(strings.ToUpper(name[:1]) + name[1:]); !errors.Is(err, authhandler.ErrUsernameTaken) {
		t.Fatalf("later case variant: err = %v, want ErrUsernameTaken", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(username) = $1`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d rows for the name, want 1", n)
	}
}
