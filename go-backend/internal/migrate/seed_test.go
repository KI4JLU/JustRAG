package migrate

import "testing"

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

func TestSeedUpsertSQL(t *testing.T) {
	t.Parallel()

	reset := seedUpsertSQL(seedUser{role: "superadmin", resetRole: true})
	if !umContains(reset, "ON CONFLICT") {
		t.Errorf("upsert must be conflict-safe: %s", reset)
	}
	if !umContains(reset, "role          = EXCLUDED.role") {
		t.Errorf("resetRole upsert must overwrite the existing role: %s", reset)
	}

	if umContains(reset, "disabled_at") {
		t.Errorf("upsert without reenable must not touch disabled_at: %s", reset)
	}
	enable := seedUpsertSQL(seedUser{role: "superadmin", resetRole: true, reenable: true})
	if !umContains(enable, "disabled_at   = NULL") {
		t.Errorf("reenable upsert must clear disabled_at: %s", enable)
	}

	keep := seedUpsertSQL(seedUser{role: "user", resetRole: false})
	if !umContains(keep, "ON CONFLICT") {
		t.Errorf("upsert must be conflict-safe: %s", keep)
	}
	if umContains(keep, "EXCLUDED.role") {
		t.Errorf("non-resetRole upsert must not touch the existing role: %s", keep)
	}
	if !umContains(keep, "password_hash = EXCLUDED.password_hash") {
		t.Errorf("every upsert must still refresh the password: %s", keep)
	}
	for _, q := range []string{reset, keep} {
		if !umContains(q, "WHERE users.auth_method = 'local'") {
			t.Errorf("upsert must never overwrite an LDAP or OIDC account: %s", q)
		}
		if !umContains(q, "RETURNING id") {
			t.Errorf("upsert must return the written row for the link spend: %s", q)
		}
	}
}

func TestSeedSpendLinksSQL(t *testing.T) {
	t.Parallel()
	if !umContains(seedSpendLinksSQL, "UPDATE user_password_tokens SET used_at = now()") ||
		!umContains(seedSpendLinksSQL, "user_id = $1 AND used_at IS NULL") {
		t.Errorf("seed must spend the account's open password links: %s", seedSpendLinksSQL)
	}
}
