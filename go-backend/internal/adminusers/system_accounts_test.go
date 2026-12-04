package adminusers_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/localauth"
)

const (
	seedAdminID = "cccccccc-0000-0000-0000-000000000001"
	seedOwuiID  = "cccccccc-0000-0000-0000-000000000002"
	ldapAdminID = "cccccccc-0000-0000-0000-000000000003"
)

// systemEnv adds the two seed accounts of cmd/migrate (local) and an LDAP
// account that happens to be named like one.
func systemEnv(t *testing.T) (*accountEnv, *mockCascadeDeleter) {
	t.Helper()
	e := newAccountEnv(fakeConfig{})
	seed := func(id, name, role string) adminusers.UserListRow {
		u := makeUser(id, name, role)
		u.AuthMethod = "local"
		u.HasPassword = true
		return u
	}
	ldap := makeUser(ldapAdminID, "Admin", "user")
	ldap.AuthMethod = "ldap"
	e.store.users = append(e.store.users,
		seed(seedAdminID, "admin", auth.RoleSuperAdmin),
		seed(seedOwuiID, "ilias-lfassistant", auth.RoleAPIUser),
		ldap)
	deleter := &mockCascadeDeleter{}
	e.h = adminusers.NewHandler(e.store, auth.NewBlacklist(e.bl, false), deleter)
	e.h.SetConfigReader(fakeConfig{})
	return e, deleter
}

// Oracle: the seed list in cmd/migrate (admin, ilias-lfassistant, both local)
// and the rule that the deployment, not the app, manages those accounts: no
// password link, disable, role change or delete; names, e-mail and enable
// stay open. An LDAP account with a seed name is an ordinary account.
func TestSystemAccountsRefuseManagement(t *testing.T) {
	cases := []struct {
		name   string
		call   func(e *accountEnv) *httptest.ResponseRecorder
		target string
	}{
		{"password link", func(e *accountEnv) *httptest.ResponseRecorder {
			return do(e.h.IssuePasswordLink, http.MethodPost, "/x", seedOwuiID, callerSuperID, auth.RoleSuperAdmin, "")
		}, seedOwuiID},
		{"disable", func(e *accountEnv) *httptest.ResponseRecorder {
			return do(e.h.DisableUser, http.MethodPost, "/x", seedOwuiID, callerAdminID, auth.RoleAdmin, "")
		}, seedOwuiID},
		{"role change", func(e *accountEnv) *httptest.ResponseRecorder {
			return do(e.h.UpdateUserRole, http.MethodPatch, "/x", seedOwuiID, callerSuperID, auth.RoleSuperAdmin, `{"role":"user"}`)
		}, seedOwuiID},
		{"disable the seed admin", func(e *accountEnv) *httptest.ResponseRecorder {
			return do(e.h.DisableUser, http.MethodPost, "/x", seedAdminID, callerSuperID, auth.RoleSuperAdmin, "")
		}, seedAdminID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := systemEnv(t)
			rr := tc.call(e)
			if rr.Code != http.StatusConflict || errorCode(t, rr) != "system_account" {
				t.Fatalf("answer = %d %q, want 409 system_account", rr.Code, errorCode(t, rr))
			}
			if len(e.store.links) != 0 || len(e.store.disabledCalls) != 0 || e.store.lastUpdateRole != "" {
				t.Errorf("store changed: links %d, disabled %v, role %q", len(e.store.links), e.store.disabledCalls, e.store.lastUpdateRole)
			}
			if e.revoked(tc.target) {
				t.Error("sessions revoked for a refused change")
			}
		})
	}

	t.Run("delete", func(t *testing.T) {
		e, deleter := systemEnv(t)
		rr := do(e.h.DeleteUser, http.MethodDelete, "/x", seedOwuiID, callerSuperID, auth.RoleSuperAdmin, "")
		if rr.Code != http.StatusConflict || errorCode(t, rr) != "system_account" {
			t.Fatalf("delete = %d %q, want 409 system_account", rr.Code, errorCode(t, rr))
		}
		if deleter.deletedUserID != "" {
			t.Errorf("cascade delete ran for %q", deleter.deletedUserID)
		}
	})

	t.Run("refusals carry the code", func(t *testing.T) {
		e, _ := systemEnv(t)
		rr := do(e.h.IssuePasswordLink, http.MethodPost, "/x", seedOwuiID, callerSuperID, auth.RoleSuperAdmin, "")
		if got := errorCode(t, rr); got != "system_account" {
			t.Errorf("code = %q, want system_account", got)
		}
	})
}

func TestSystemAccountsKeepNamesAndEnable(t *testing.T) {
	e, _ := systemEnv(t)
	rr := do(e.h.UpdateUser, http.MethodPatch, "/x", seedOwuiID, callerAdminID, auth.RoleAdmin, `{"email":"lms@example.org"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("e-mail change = %d, want 200: %s", rr.Code, rr.Body)
	}
	if len(e.store.updates) != 1 || e.store.updates[0].Email == nil || *e.store.updates[0].Email != "lms@example.org" {
		t.Fatalf("e-mail change not submitted: %+v", e.store.updates)
	}

	// An account disabled before the rule existed can still be recovered.
	at := time.Now()
	for i := range e.store.users {
		if e.store.users[i].ID == seedOwuiID {
			e.store.users[i].DisabledAt = &at
		}
	}
	rr = do(e.h.EnableUser, http.MethodPost, "/x", seedOwuiID, callerAdminID, auth.RoleAdmin, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("enable = %d, want 200: %s", rr.Code, rr.Body)
	}
	if len(e.store.disabledCalls) != 1 || e.store.disabledCalls[0] {
		t.Fatalf("enable not submitted: %v", e.store.disabledCalls)
	}
}

func TestLDAPAccountWithSeedNameIsNoSystemAccount(t *testing.T) {
	e, deleter := systemEnv(t)
	if rr := do(e.h.DisableUser, http.MethodPost, "/x", ldapAdminID, callerSuperID, auth.RoleSuperAdmin, ""); rr.Code != http.StatusOK {
		t.Errorf("disable = %d, want 200: %s", rr.Code, rr.Body)
	}
	if rr := do(e.h.DeleteUser, http.MethodDelete, "/x", ldapAdminID, callerSuperID, auth.RoleSuperAdmin, ""); rr.Code != http.StatusNoContent {
		t.Errorf("delete = %d, want 204: %s", rr.Code, rr.Body)
	}
	if deleter.deletedUserID != ldapAdminID {
		t.Errorf("deleted %q, want %q", deleter.deletedUserID, ldapAdminID)
	}
}

func TestIsSystemAccount(t *testing.T) {
	cases := []struct {
		username, method string
		want             bool
	}{
		{"admin", "local", true},
		{"ilias-lfassistant", "local", true},
		{"Admin", "local", false}, // the seed's upsert matches exactly: a legacy „Admin" is ordinary
		{"admin", "ldap", false},
		{"ilias-lfassistant", "oidc", false},
		{"alice", "local", false},
	}
	for _, tc := range cases {
		if got := localauth.IsSystemAccount(tc.username, tc.method); got != tc.want {
			t.Errorf("IsSystemAccount(%q, %q) = %v, want %v", tc.username, tc.method, got, tc.want)
		}
	}
}
