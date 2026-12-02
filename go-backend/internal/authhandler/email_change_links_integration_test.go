//go:build integration

package authhandler_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/users"
)

// TestRedeemAfterEmailCorrection_PG: a setup or reset link may have been
// mailed to a wrong address; once the address is corrected, that link must
// not set the password. Oracle: the redeem route itself (the real handler on
// the real store) — it accepts the link before the correction and answers
// 410 setup_link_used after it, for each way an address changes: the admin
// users panel, PATCH /api/users/{id}, and the account's own confirmed
// change. A change of letter case only is the same mailbox and keeps the
// link.
func TestRedeemAfterEmailCorrection_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	h := authhandler.NewHandler(authhandler.NewStore(pool), testSecret, auth.NewBlacklist(newMockBlacklistStore(), false))

	redeem := func(t *testing.T, check bool, token string) *httptest.ResponseRecorder {
		t.Helper()
		body := `{"token":"` + token + `","password":"new-password-1"}`
		rr := httptest.NewRecorder()
		if check {
			h.CheckPasswordSetup(rr, makeRequest(http.MethodPost, "/x", `{"token":"`+token+`"}`, ""))
		} else {
			h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x", body, ""))
		}
		return rr
	}
	// newAccount is a local account without a password, at old@example.org,
	// with one open setup link; it returns the account id and the token.
	newAccount := func(t *testing.T) (string, string) {
		t.Helper()
		id := insertUser(t, pool, fmt.Sprintf("mailfix-%d", time.Now().UnixNano()))
		if _, err := pool.Exec(ctx, `UPDATE users SET password_hash = '', email = 'old@example.org' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE target_id = $1`, id) })
		tok := fmt.Sprintf("mailfix-tok-%d", time.Now().UnixNano())
		insertLink(t, pool, id, tok, time.Now().Add(time.Hour))
		if rr := redeem(t, true, tok); rr.Code != http.StatusOK {
			t.Fatalf("before the correction the link must work: %d %s", rr.Code, rr.Body)
		}
		return id, tok
	}
	wantSpent := func(t *testing.T, tok string) {
		t.Helper()
		rr := redeem(t, false, tok)
		if rr.Code != http.StatusGone || codeOf(rr) != "setup_link_used" {
			t.Fatalf("redeem after the correction = %d %q, want 410 setup_link_used: %s", rr.Code, codeOf(rr), rr.Body)
		}
	}
	accept := func(u *adminusers.UserListRow) error {
		if u == nil {
			return fmt.Errorf("missing")
		}
		return nil
	}
	noop := func(context.Context, *adminusers.UserListRow) error { return nil }
	operator := insertUser(t, pool, fmt.Sprintf("mailfix-op-%d", time.Now().UnixNano()))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE operator_id = $1::uuid`, operator) })

	t.Run("admin users panel", func(t *testing.T) {
		id, tok := newAccount(t)
		addr := "new@example.org"
		if _, err := adminusers.NewStore(pool).UpdateAccount(ctx, id, adminusers.AccountUpdate{Email: &addr}, operator, accept, noop); err != nil {
			t.Fatal(err)
		}
		wantSpent(t, tok)
	})

	t.Run("admin users panel, letter case only", func(t *testing.T) {
		id, tok := newAccount(t)
		addr := "Old@Example.org"
		if _, err := adminusers.NewStore(pool).UpdateAccount(ctx, id, adminusers.AccountUpdate{Email: &addr}, operator, accept, noop); err != nil {
			t.Fatal(err)
		}
		if rr := redeem(t, false, tok); rr.Code != http.StatusNoContent {
			t.Fatalf("a case-only change must keep the link: %d %s", rr.Code, rr.Body)
		}
	})

	t.Run("PATCH /api/users/{id}", func(t *testing.T) {
		id, tok := newAccount(t)
		addr := "new@example.org"
		got, err := users.NewStore(pool).UpdateUserGuarded(ctx, id, users.UserUpdate{Email: &addr},
			users.UserGuard{PasswordHash: "", Role: "user", AuthMethod: "local"},
			func(context.Context) error { return nil })
		if err != nil || got == nil {
			t.Fatalf("UpdateUserGuarded = %+v, %v", got, err)
		}
		wantSpent(t, tok)
	})

	t.Run("own confirmed change", func(t *testing.T) {
		id, tok := newAccount(t)
		ns := notifications.NewStore(pool)
		verify := fmt.Sprintf("verify-%d", time.Now().UnixNano())
		if err := ns.StartVerification(ctx, id, "new@example.org", localauth.HashToken(verify)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM notification_email_verifications WHERE user_id = $1`, id) })
		changed, err := ns.ConfirmEmailChange(ctx, id, localauth.HashToken(verify))
		if err != nil || !changed {
			t.Fatalf("ConfirmEmailChange = %v, %v; want changed", changed, err)
		}
		wantSpent(t, tok)
	})
}
