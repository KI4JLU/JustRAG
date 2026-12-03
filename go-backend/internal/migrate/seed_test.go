package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// envFunc builds a getenv func over a fixed map so the cases below need no
// t.Setenv and can run in parallel.
func envFunc(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestSeedUsers(t *testing.T) {
	t.Parallel()

	t.Run("no passwords set seeds nobody", func(t *testing.T) {
		t.Parallel()
		if got := seedUsers(envFunc(nil)); len(got) != 0 {
			t.Errorf("seedUsers() = %+v, want empty", got)
		}
	})

	t.Run("admin only", func(t *testing.T) {
		t.Parallel()
		got := seedUsers(envFunc(map[string]string{"ADMIN_PASSWORD": "a"}))
		if len(got) != 1 {
			t.Fatalf("seedUsers() = %+v, want 1 user", got)
		}
		if got[0].username != "admin" || got[0].role != "superadmin" || got[0].password != "a" {
			t.Errorf("admin seed wrong: %+v", got[0])
		}
		if !got[0].resetRole {
			t.Error("admin must reset its role on conflict so a demoted admin is recoverable")
		}
		if !got[0].reenable {
			t.Error("admin must be re-enabled on conflict so a disabled admin is recoverable")
		}
	})

	// Local test accounts are created in the admin users panel now; the old
	// TESTER_PASSWORD seed is gone and must not come back unnoticed.
	t.Run("TESTER_PASSWORD seeds nothing", func(t *testing.T) {
		t.Parallel()
		got := seedUsers(envFunc(map[string]string{"TESTER_PASSWORD": "p"}))
		if len(got) != 0 {
			t.Fatalf("seedUsers() = %+v, want none", got)
		}
	})

	// The ILIAS LfAssistant plugin talks to /owui with one service user's API
	// key, and that user owns every KB the plugin creates. No other path
	// creates a local account, so the seeder is how that user comes to exist.
	t.Run("owui service user is seeded from OWUI_SERVICE_PASSWORD", func(t *testing.T) {
		t.Parallel()
		got := seedUsers(envFunc(map[string]string{"OWUI_SERVICE_PASSWORD": "s"}))
		if len(got) != 1 {
			t.Fatalf("seedUsers() = %+v, want the owui service user alone", got)
		}
		svc := got[0]
		if svc.username != "ilias-lfassistant" || svc.password != "s" {
			t.Errorf("owui service seed wrong: %+v", svc)
		}
		if svc.role != "api-user" {
			t.Errorf("owui service role = %q, want %q", svc.role, "api-user")
		}
		if !svc.resetRole {
			t.Error("owui service user must reset its role on conflict: its key is handed to an external system, so a promotion must not survive a re-seed")
		}
		if svc.reenable {
			t.Error("owui service user must stay disabled across a re-seed: disabling it is how an admin cuts off the plugin")
		}
	})

	t.Run("both in a stable order", func(t *testing.T) {
		t.Parallel()
		got := seedUsers(envFunc(map[string]string{
			"ADMIN_PASSWORD": "a", "TESTER_PASSWORD": "p", "OWUI_SERVICE_PASSWORD": "s",
		}))
		var names []string
		for _, u := range got {
			names = append(names, u.username)
		}
		want := []string{"admin", "ilias-lfassistant"}
		if len(names) != len(want) {
			t.Fatalf("seedUsers() usernames = %v, want %v", names, want)
		}
		for i := range want {
			if names[i] != want[i] {
				t.Fatalf("seedUsers() usernames = %v, want %v", names, want)
			}
		}
	})
}

// TestSeedChanges pins what a re-seed changes on an existing row. Oracle:
// seedUser's flags and the stored state — the password only when the stored
// hash does not match it, the role only for resetRole and a different role,
// the enabled state only for reenable and a disabled row; nothing (and so no
// new session generation) for a re-run that finds everything as configured.
func TestSeedChanges(t *testing.T) {
	t.Parallel()
	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	admin := seedUser{role: "superadmin", password: "pw", resetRole: true, reenable: true}
	service := seedUser{role: "api-user", password: "pw", resetRole: true}
	row := func(role string, disabled bool, h string) seedRow {
		return seedRow{id: "1", authMethod: "local", passwordHash: h, role: role, disabled: disabled}
	}
	for _, tc := range []struct {
		name string
		u    seedUser
		row  seedRow
		want seedChange
	}{
		{"unchanged admin", admin, row("superadmin", false, string(hash)), seedChange{}},
		{"rotated password", seedUser{role: "superadmin", password: "other", resetRole: true}, row("superadmin", false, string(hash)), seedChange{password: true}},
		{"no password yet", admin, row("superadmin", false, ""), seedChange{password: true}},
		{"demoted admin", admin, row("admin", false, string(hash)), seedChange{role: true}},
		{"disabled admin", admin, row("superadmin", true, string(hash)), seedChange{enable: true}},
		{"disabled service user stays disabled", service, row("api-user", true, string(hash)), seedChange{}},
		{"role kept without resetRole", seedUser{role: "user", password: "pw"}, row("admin", false, string(hash)), seedChange{}},
	} {
		if got := seedChanges(tc.u, tc.row); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestSeedSQL(t *testing.T) {
	t.Parallel()
	if !umContains(seedInsertSQL, "ON CONFLICT (username) DO NOTHING") || !umContains(seedInsertSQL, "RETURNING id") {
		t.Errorf("insert must be conflict-safe and return the new row: %s", seedInsertSQL)
	}
	if !umContains(seedLockSQL, "FOR UPDATE") {
		t.Errorf("the compared row must be locked: %s", seedLockSQL)
	}
	// Oracle: an applied change ends the sessions issued before it, in the
	// same statement.
	if !umContains(seedUpdateSQL, "session_version = session_version + 1") {
		t.Errorf("update must raise the session generation: %s", seedUpdateSQL)
	}
}

func TestSeedSpendLinksSQL(t *testing.T) {
	t.Parallel()
	if !umContains(seedSpendLinksSQL, "UPDATE user_password_tokens SET used_at = now()") ||
		!umContains(seedSpendLinksSQL, "user_id = $1 AND used_at IS NULL") {
		t.Errorf("seed must spend the account's open password links: %s", seedSpendLinksSQL)
	}
}

// TestSeedOne_PasswordTooLong. Oracle: bcrypt's 72-byte limit — an oversized
// password is an error before any database work (db is nil here), as hashing
// it always was, never compared as its first 72 bytes.
func TestSeedOne_PasswordTooLong(t *testing.T) {
	t.Parallel()
	u := seedUser{username: "admin", role: "superadmin", password: strings.Repeat("a", 73)}
	if _, err := seedOne(context.Background(), nil, u); !errors.Is(err, bcrypt.ErrPasswordTooLong) {
		t.Errorf("err = %v, want ErrPasswordTooLong", err)
	}
}
