//go:build integration

package notifications_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/notifications"
)

// TestConfirmEmailChange_SpendsLinkIssuedUnderLock_PG: an admin issues a
// setup or reset link (a transaction holding the user row's lock) while the
// account confirms a new address. The confirmation waits for that lock and
// must then spend the link the issuer committed meanwhile. Oracle: the rule
// that a new address leaves no open link, checked on user_password_tokens
// after both transactions finished. Run concurrently: the confirmation is
// started while the issuer holds the lock, and the issuer commits only once
// Postgres reports the confirmation waiting on a lock.
func TestConfirmEmailChange_SpendsLinkIssuedUnderLock_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	userID := makeUser(t, pool, "old@example.org")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM notification_email_verifications WHERE user_id = $1`, userID)
	})
	verify := fmt.Sprintf("verify-%d", time.Now().UnixNano())
	if err := s.StartVerification(ctx, userID, "new@example.org", localauth.HashToken(verify)); err != nil {
		t.Fatal(err)
	}

	// The issuer: user lock first, then the new link, as IssuePasswordLink does.
	issuer, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = issuer.Rollback(ctx) }()
	if _, err := issuer.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatal(err)
	}
	linkHash := fmt.Sprintf("race-link-%d", time.Now().UnixNano())
	if _, err := issuer.Exec(ctx, `
		INSERT INTO user_password_tokens (user_id, token_hash, purpose, expires_at)
		VALUES ($1, $2, 'reset', now() + interval '1 hour')`, userID, linkHash); err != nil {
		t.Fatal(err)
	}

	type result struct {
		changed bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		changed, err := s.ConfirmEmailChange(ctx, userID, localauth.HashToken(verify))
		done <- result{changed, err}
	}()

	// Wait until the confirmation blocks on the user row's lock.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			 WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case r := <-done:
			t.Fatalf("the confirmation did not wait for the issuer's lock: %+v", r)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the confirmation never waited on a lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := issuer.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	r := <-done
	if r.err != nil || !r.changed {
		t.Fatalf("ConfirmEmailChange = %v, %v; want changed", r.changed, r.err)
	}
	var open int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_password_tokens
		WHERE user_id = $1 AND used_at IS NULL`, userID).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Errorf("open links after the address change = %d, want 0 (the link issued under the lock survived)", open)
	}
}
