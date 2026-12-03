//go:build integration

package authhandler_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/localauth"
)

func insertLink(t *testing.T, pool *pgxpool.Pool, userID, token string, expires time.Time) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO user_password_tokens (user_id, token_hash, purpose, expires_at)
		VALUES ($1, $2, 'setup', $3)`, userID, localauth.HashToken(token), expires); err != nil {
		t.Fatalf("insert link: %v", err)
	}
}

func openLinks(t *testing.T, pool *pgxpool.Pool, userID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM user_password_tokens WHERE user_id = $1 AND used_at IS NULL`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestSetPasswordByToken_PG checks the link transaction against Postgres.
// Oracle: migration 0111's contract — one use, every open link of the user
// spent, an audit row, and nothing written when the check refuses — plus
// migration 0113's: the set password raises users.session_version by one in
// the same transaction, a refused one leaves it.
func TestSetPasswordByToken_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := authhandler.NewStore(pool)
	userID := insertUser(t, pool, fmt.Sprintf("pwsetup-%d", time.Now().UnixNano()))
	if _, err := pool.Exec(ctx, `UPDATE users SET password_hash = '', first_name = 'Tess', last_name = NULL, email = 'tess@example.org' WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	tok := fmt.Sprintf("tok-%d", time.Now().UnixNano())
	insertLink(t, pool, userID, tok, time.Now().Add(time.Hour))
	insertLink(t, pool, userID, tok+"-older", time.Now().Add(time.Hour))

	got, err := store.GetPasswordToken(ctx, localauth.HashToken(tok))
	if err != nil || got == nil || got.UserID != userID || got.Purpose != "setup" || got.UsedAt != nil || got.AuthMethod != "local" {
		t.Fatalf("GetPasswordToken = %+v, %v", got, err)
	}
	if got.FirstName != "Tess" || got.LastName != "" || got.Email != "tess@example.org" {
		t.Errorf("profile = %q %q %q, want Tess, empty (NULL), tess@example.org", got.FirstName, got.LastName, got.Email)
	}
	if miss, err := store.GetPasswordToken(ctx, localauth.HashToken("nope")); err != nil || miss != nil {
		t.Fatalf("unknown token = %+v, %v; want nil", miss, err)
	}

	accept := func(t *authhandler.PasswordToken) error {
		if t == nil || t.UsedAt != nil {
			return errors.New("refused")
		}
		return nil
	}

	generation := func() int64 {
		var v int64
		if err := pool.QueryRow(ctx, `SELECT session_version FROM users WHERE id = $1`, userID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := generation()

	// A refused check writes nothing.
	refusedErr := errors.New("no")
	err = store.SetPasswordByToken(ctx, localauth.HashToken(tok), "hash-1",
		func(*authhandler.PasswordToken) error { return refusedErr })
	if !errors.Is(err, refusedErr) {
		t.Fatalf("refused = %v, want %v", err, refusedErr)
	}
	var hash string
	_ = pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash)
	if hash != "" || openLinks(t, pool, userID) != 2 || generation() != before {
		t.Fatalf("after refusal: hash %q, open links %d, generation %d; want unchanged", hash, openLinks(t, pool, userID), generation())
	}

	if err := store.SetPasswordByToken(ctx, localauth.HashToken(tok), "hash-1", accept); err != nil {
		t.Fatalf("SetPasswordByToken: %v", err)
	}
	_ = pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash)
	if hash != "hash-1" || openLinks(t, pool, userID) != 0 {
		t.Errorf("after set: hash %q, open links %d; want hash-1 and none", hash, openLinks(t, pool, userID))
	}
	if got := generation(); got != before+1 {
		t.Errorf("after set: generation %d, want %d", got, before+1)
	}
	var audits int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_logs
		WHERE action = 'user.password_set' AND target_id = $1 AND operator_id = $1::uuid
		  AND diff->>'purpose' = 'setup'`, userID).Scan(&audits)
	if audits != 1 {
		t.Errorf("audit rows = %d, want 1", audits)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE target_id = $1`, userID) })

	// The same link again: the check sees it spent.
	err = store.SetPasswordByToken(ctx, localauth.HashToken(tok), "hash-2", accept)
	if err == nil || err.Error() != "refused" {
		t.Errorf("second use = %v, want refused", err)
	}
}
