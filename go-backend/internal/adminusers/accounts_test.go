package adminusers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminusers"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/localauth"
)

const (
	callerAdminID = "aaaaaaaa-0000-0000-0000-000000000001"
	callerSuperID = "aaaaaaaa-0000-0000-0000-000000000002"
	userID        = "bbbbbbbb-0000-0000-0000-000000000001"
	adminID       = "bbbbbbbb-0000-0000-0000-000000000002"
	ldapID        = "bbbbbbbb-0000-0000-0000-000000000003"
	newID         = "bbbbbbbb-0000-0000-0000-000000000004"
	disabledID    = "bbbbbbbb-0000-0000-0000-000000000005"
	superID       = "bbbbbbbb-0000-0000-0000-000000000006"
	missingID     = "bbbbbbbb-0000-0000-0000-0000000000ff"
)

// fakeConfig is a site_config reader over a map.
type fakeConfig map[string]string

func (f fakeConfig) GetSiteConfigValue(_ context.Context, key string) (*string, error) {
	v, ok := f[key]
	if !ok {
		return nil, nil
	}
	return &v, nil
}

// failingBlacklistStore refuses every write, so a revocation fails.
type failingBlacklistStore struct{ mockBlacklistStore }

func (failingBlacklistStore) Set(context.Context, string, any, time.Duration) error {
	return errors.New("redis down")
}

func accountUsers() []adminusers.UserListRow {
	local := func(id, name, role string, hasPassword bool) adminusers.UserListRow {
		u := makeUser(id, name, role)
		u.AuthMethod = "local"
		u.HasPassword = hasPassword
		return u
	}
	ldap := makeUser(ldapID, "ldapuser", "user")
	ldap.AuthMethod = "ldap"
	disabled := local(disabledID, "gone", "user", true)
	at := time.Now()
	disabled.DisabledAt = &at
	return []adminusers.UserListRow{
		local(userID, "alice", "user", true),
		local(adminID, "root2", "admin", true),
		ldap,
		local(newID, "fresh", "user", false),
		disabled,
		local(superID, "boss", "superadmin", true),
	}
}

type accountEnv struct {
	store *mockStore
	bl    *mockBlacklistStore
	h     *adminusers.Handler
}

func newAccountEnv(cfg fakeConfig) *accountEnv {
	store := &mockStore{users: accountUsers()}
	bl := newMockBlacklistStore()
	h := adminusers.NewHandler(store, auth.NewBlacklist(bl, false), &mockCascadeDeleter{})
	h.SetConfigReader(cfg)
	return &accountEnv{store: store, bl: bl, h: h}
}

// revoked reports whether id's sessions were cut off.
func (e *accountEnv) revoked(id string) bool {
	for k := range e.bl.store {
		if strings.HasSuffix(k, id) {
			return true
		}
	}
	return false
}

func do(h http.HandlerFunc, method, path, id, callerID, callerRole, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if id != "" {
		req.SetPathValue("id", id)
	}
	req = injectUser(req, callerID, callerRole)
	rr := httptest.NewRecorder()
	h(rr, req)
	return rr
}

func errorCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	return body.Code
}

// Oracle: the issue's rules — admins create users and api-users, a
// superadmin admins too, nobody a superadmin; a created account has no
// password and one setup link whose hash (not the token) is stored.
func TestCreateUser(t *testing.T) {
	cases := []struct {
		name       string
		callerRole string
		cfg        fakeConfig
		env        string
		taken      bool
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "admin creates user", callerRole: auth.RoleAdmin, body: `{"username":"tester","role":"user","firstName":" Test ","email":"t@x.de"}`, wantStatus: 201},
		{name: "admin creates api-user", callerRole: auth.RoleAdmin, body: `{"username":"svc.bot","role":"api-user"}`, wantStatus: 201},
		{name: "admin may not create admin", callerRole: auth.RoleAdmin, body: `{"username":"admin2","role":"admin"}`, wantStatus: 403},
		{name: "unknown role", callerRole: auth.RoleSuperAdmin, body: `{"username":"x-user","role":"owner"}`, wantStatus: 400},
		{name: "seed name reserved", callerRole: auth.RoleSuperAdmin, body: `{"username":"Admin","role":"user"}`, wantStatus: 409, wantCode: "username_reserved"},
		{name: "superadmin creates admin", callerRole: auth.RoleSuperAdmin, body: `{"username":"admin2","role":"admin"}`, wantStatus: 201},
		{name: "nobody creates superadmin", callerRole: auth.RoleSuperAdmin, body: `{"username":"boss2","role":"superadmin"}`, wantStatus: 403},
		{name: "username too short", callerRole: auth.RoleAdmin, body: `{"username":"ab","role":"user"}`, wantStatus: 400, wantCode: "username_invalid"},
		{name: "username with space", callerRole: auth.RoleAdmin, body: `{"username":"a b c","role":"user"}`, wantStatus: 400, wantCode: "username_invalid"},
		{name: "username 51 chars", callerRole: auth.RoleAdmin, body: `{"username":"` + strings.Repeat("a", 51) + `","role":"user"}`, wantStatus: 400, wantCode: "username_invalid"},
		{name: "email without at", callerRole: auth.RoleAdmin, body: `{"username":"tester","role":"user","email":"nope"}`, wantStatus: 400},
		{name: "taken", callerRole: auth.RoleAdmin, taken: true, body: `{"username":"Alice","role":"user"}`, wantStatus: 409, wantCode: "username_taken"},
		{name: "local login off", callerRole: auth.RoleSuperAdmin, cfg: fakeConfig{localauth.EnabledKey: "false"}, body: `{"username":"tester","role":"user"}`, wantStatus: 409, wantCode: "local_auth_disabled"},
		{name: "env override off", callerRole: auth.RoleSuperAdmin, env: "true", body: `{"username":"tester","role":"user"}`, wantStatus: 409, wantCode: "local_auth_disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISABLE_LOCAL_AUTH", tc.env)
			e := newAccountEnv(tc.cfg)
			e.store.usernameTaken = tc.taken
			rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerSuperID, tc.callerRole, tc.body)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.wantStatus, rr.Body)
			}
			if code := errorCode(t, rr); code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
			if tc.wantStatus != http.StatusCreated {
				if e.store.created != nil {
					t.Error("a refused create reached the store")
				}
				return
			}
			var resp struct {
				User         adminusers.UserListRow `json:"user"`
				PasswordLink struct {
					Token     string    `json:"token"`
					Purpose   string    `json:"purpose"`
					ExpiresAt time.Time `json:"expiresAt"`
				} `json:"passwordLink"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.PasswordLink.Token == "" || resp.PasswordLink.Purpose != localauth.PurposeSetup {
				t.Fatalf("link = %+v, want a setup token", resp.PasswordLink)
			}
			stored := e.store.links[0]
			if stored.TokenHash != localauth.HashToken(resp.PasswordLink.Token) || stored.TokenHash == resp.PasswordLink.Token {
				t.Error("store must get the token's hash, never the token")
			}
			if d := time.Until(stored.ExpiresAt); d < localauth.TokenTTL-time.Minute || d > localauth.TokenTTL {
				t.Errorf("expires in %v, want about %v", d, localauth.TokenTTL)
			}
		})
	}
	t.Run("names are trimmed, empty ones dropped", func(t *testing.T) {
		e := newAccountEnv(nil)
		rr := do(e.h.CreateUser, http.MethodPost, "/api/admin/users", "", callerAdminID, auth.RoleAdmin,
			`{"username":" tester ","role":"user","firstName":" Test ","lastName":"  "}`)
		if rr.Code != http.StatusCreated {
			t.Fatalf("status = %d: %s", rr.Code, rr.Body)
		}
		c := e.store.created
		if c.Username != "tester" || c.FirstName == nil || *c.FirstName != "Test" || c.LastName != nil {
			t.Errorf("created = %+v", c)
		}
	})
}

// Oracle: a link is setup for an account without password, reset otherwise;
// the superadmin line applies; only an enabled local account gets one; with
// local login off only a superadmin account does.
func TestIssuePasswordLink(t *testing.T) {
	cases := []struct {
		name        string
		callerRole  string
		target      string
		cfg         fakeConfig
		wantStatus  int
		wantCode    string
		wantPurpose string
	}{
		{name: "reset for user with password", callerRole: auth.RoleAdmin, target: userID, wantStatus: 201, wantPurpose: "reset"},
		{name: "setup for new user", callerRole: auth.RoleAdmin, target: newID, wantStatus: 201, wantPurpose: "setup"},
		{name: "admin on admin refused", callerRole: auth.RoleAdmin, target: adminID, wantStatus: 403},
		{name: "admin on superadmin refused", callerRole: auth.RoleAdmin, target: superID, wantStatus: 403},
		{name: "superadmin on admin", callerRole: auth.RoleSuperAdmin, target: adminID, wantStatus: 201, wantPurpose: "reset"},
		{name: "ldap account", callerRole: auth.RoleSuperAdmin, target: ldapID, wantStatus: 409, wantCode: "not_local_account"},
		{name: "disabled account", callerRole: auth.RoleAdmin, target: disabledID, wantStatus: 409, wantCode: "account_disabled"},
		{name: "missing", callerRole: auth.RoleAdmin, target: missingID, wantStatus: 404},
		{name: "not a uuid", callerRole: auth.RoleAdmin, target: "user-1", wantStatus: 400},
		{name: "local off: user", callerRole: auth.RoleSuperAdmin, target: userID, cfg: fakeConfig{localauth.EnabledKey: "false"}, wantStatus: 409, wantCode: "local_auth_disabled"},
		{name: "local off: superadmin keeps break-glass", callerRole: auth.RoleSuperAdmin, target: superID, cfg: fakeConfig{localauth.EnabledKey: "false"}, wantStatus: 201, wantPurpose: "reset"},
		{name: "own account refused", callerRole: auth.RoleSuperAdmin, target: callerSuperID, wantStatus: 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAccountEnv(tc.cfg)
			rr := do(e.h.IssuePasswordLink, http.MethodPost, "/x", tc.target, callerSuperID, tc.callerRole, "")
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.wantStatus, rr.Body)
			}
			if code := errorCode(t, rr); code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
			if tc.wantStatus != http.StatusCreated {
				if len(e.store.links) != 0 {
					t.Error("a refused link was stored")
				}
				return
			}
			var resp struct {
				Token   string `json:"token"`
				Purpose string `json:"purpose"`
			}
			_ = json.Unmarshal(rr.Body.Bytes(), &resp)
			if resp.Purpose != tc.wantPurpose || e.store.links[0].Purpose != tc.wantPurpose {
				t.Errorf("purpose = %q / stored %q, want %q", resp.Purpose, e.store.links[0].Purpose, tc.wantPurpose)
			}
			if e.store.links[0].TokenHash != localauth.HashToken(resp.Token) {
				t.Error("stored hash does not match the handed-out token")
			}
			if e.revoked(tc.target) {
				t.Error("issuing a link must not log the account out; using it does")
			}
		})
	}
}

// Oracle: names and username of local accounts only, superadmin line; a new
// username ends the sessions (tokens carry it), a name change does not.
func TestUpdateUser(t *testing.T) {
	cases := []struct {
		name        string
		callerRole  string
		target      string
		body        string
		taken       bool
		wantStatus  int
		wantCode    string
		wantRevoked bool
	}{
		{name: "rename user", callerRole: auth.RoleAdmin, target: userID, body: `{"username":"alice2"}`, wantStatus: 200, wantRevoked: true},
		{name: "same username keeps sessions", callerRole: auth.RoleAdmin, target: userID, body: `{"username":"alice"}`, wantStatus: 200},
		{name: "names only keep sessions", callerRole: auth.RoleAdmin, target: userID, body: `{"firstName":"A","email":""}`, wantStatus: 200},
		{name: "admin renames admin refused", callerRole: auth.RoleAdmin, target: adminID, body: `{"username":"x-admin"}`, wantStatus: 403},
		{name: "superadmin renames admin", callerRole: auth.RoleSuperAdmin, target: adminID, body: `{"username":"x-admin"}`, wantStatus: 200, wantRevoked: true},
		{name: "ldap refused", callerRole: auth.RoleSuperAdmin, target: ldapID, body: `{"username":"other"}`, wantStatus: 409, wantCode: "not_local_account"},
		{name: "taken", callerRole: auth.RoleAdmin, target: userID, body: `{"username":"bob"}`, taken: true, wantStatus: 409, wantCode: "username_taken"},
		{name: "bad username", callerRole: auth.RoleAdmin, target: userID, body: `{"username":"a"}`, wantStatus: 400, wantCode: "username_invalid"},
		{name: "seed name reserved", callerRole: auth.RoleSuperAdmin, target: userID, body: `{"username":"ilias-lfassistant"}`, wantStatus: 409, wantCode: "username_reserved"},
		{name: "empty body", callerRole: auth.RoleAdmin, target: userID, body: `{}`, wantStatus: 400},
		{name: "missing", callerRole: auth.RoleAdmin, target: missingID, body: `{"firstName":"A"}`, wantStatus: 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAccountEnv(nil)
			e.store.usernameTaken = tc.taken
			rr := do(e.h.UpdateUser, http.MethodPatch, "/x", tc.target, callerSuperID, tc.callerRole, tc.body)
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.wantStatus, rr.Body)
			}
			if code := errorCode(t, rr); code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
			if got := e.revoked(tc.target); got != tc.wantRevoked {
				t.Errorf("revoked = %v, want %v", got, tc.wantRevoked)
			}
		})
	}
}

// Oracle: a seed name is refused only as a new name; a system account's
// own name sent back with an e-mail edit passes and ends no session.
func TestUpdateUser_UnchangedSeedName(t *testing.T) {
	const seedID = "bbbbbbbb-0000-0000-0000-000000000007"
	e := newAccountEnv(nil)
	seed := makeUser(seedID, "admin", "superadmin")
	seed.AuthMethod = "local"
	e.store.users = append(e.store.users, seed)
	rr := do(e.h.UpdateUser, http.MethodPatch, "/x", seedID, callerSuperID, auth.RoleSuperAdmin,
		`{"username":"admin","email":"ops@example.com"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body)
	}
	if e.revoked(seedID) {
		t.Error("an unchanged name revoked the sessions")
	}
}

// Oracle: disable ends sessions at once and works for any auth method;
// nobody disables themselves; the superadmin line applies; enable revokes
// nothing.
func TestSetDisabled(t *testing.T) {
	cases := []struct {
		name        string
		disable     bool
		callerRole  string
		callerID    string
		target      string
		wantStatus  int
		wantRevoked bool
	}{
		{name: "admin disables user", disable: true, callerRole: auth.RoleAdmin, target: userID, wantStatus: 200, wantRevoked: true},
		{name: "ldap account can be disabled", disable: true, callerRole: auth.RoleAdmin, target: ldapID, wantStatus: 200, wantRevoked: true},
		{name: "admin disables admin refused", disable: true, callerRole: auth.RoleAdmin, target: adminID, wantStatus: 403},
		{name: "superadmin disables admin", disable: true, callerRole: auth.RoleSuperAdmin, target: adminID, wantStatus: 200, wantRevoked: true},
		{name: "self refused", disable: true, callerRole: auth.RoleSuperAdmin, callerID: superID, target: superID, wantStatus: 403},
		{name: "enable", disable: false, callerRole: auth.RoleAdmin, target: disabledID, wantStatus: 200},
		{name: "admin enables admin refused", disable: false, callerRole: auth.RoleAdmin, target: adminID, wantStatus: 403},
		{name: "missing", disable: true, callerRole: auth.RoleAdmin, target: missingID, wantStatus: 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newAccountEnv(nil)
			h := e.h.EnableUser
			if tc.disable {
				h = e.h.DisableUser
			}
			caller := tc.callerID
			if caller == "" {
				caller = callerSuperID
			}
			rr := do(h, http.MethodPost, "/x", tc.target, caller, tc.callerRole, "")
			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.wantStatus, rr.Body)
			}
			if got := e.revoked(tc.target); got != tc.wantRevoked {
				t.Errorf("revoked = %v, want %v", got, tc.wantRevoked)
			}
			if tc.wantStatus == http.StatusOK {
				var u adminusers.UserListRow
				_ = json.Unmarshal(rr.Body.Bytes(), &u)
				if (u.DisabledAt != nil) != tc.disable {
					t.Errorf("disabledAt = %v, want set=%v", u.DisabledAt, tc.disable)
				}
			}
		})
	}
}

// Oracle: the session generation the store raises in the change's own
// transaction ends the sessions (pinned by TestSessionVersion_PG); the Redis
// cutoff after the commit is only the fast path. So a failed cutoff no
// longer blocks a disable or rename: both commit and answer 200.
func TestRevokeFailure_StillCommitted(t *testing.T) {
	store := &mockStore{users: accountUsers()}
	h := adminusers.NewHandler(store, auth.NewBlacklist(&failingBlacklistStore{*newMockBlacklistStore()}, false), &mockCascadeDeleter{})

	rr := do(h.DisableUser, http.MethodPost, "/x", userID, callerSuperID, auth.RoleSuperAdmin, "")
	if rr.Code != http.StatusOK || len(store.disabledCalls) != 1 {
		t.Errorf("disable: status %d, commits %d; want 200 and one", rr.Code, len(store.disabledCalls))
	}
	rr = do(h.UpdateUser, http.MethodPatch, "/x", userID, callerSuperID, auth.RoleSuperAdmin, `{"username":"alice2"}`)
	if rr.Code != http.StatusOK || len(store.updates) != 1 {
		t.Errorf("rename: status %d, commits %d; want 200 and one", rr.Code, len(store.updates))
	}
}

// Oracle: the role change runs on the locked row with the canonical id —
// an uppercase spelling of the UUID still revokes the stored account's
// sessions (Redis keys are case-sensitive) and cannot pass the self check.
func TestRoleAndDelete_CanonicalID(t *testing.T) {
	e := newAccountEnv(nil)
	upper := strings.ToUpper(userID)
	rr := do(e.h.UpdateUserRole, http.MethodPatch, "/x", upper, callerSuperID, auth.RoleSuperAdmin, `{"role":"api-user"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("role: %d %s", rr.Code, rr.Body)
	}
	if e.store.lastUpdateID != userID || !e.revoked(userID) {
		t.Errorf("updated %q, revoked %v; want the canonical id and its sessions", e.store.lastUpdateID, e.revoked(userID))
	}

	rr = do(e.h.DeleteUser, http.MethodDelete, "/x", strings.ToUpper(callerSuperID), callerSuperID, auth.RoleSuperAdmin, "")
	if rr.Code != http.StatusForbidden {
		t.Errorf("self delete with uppercase id: %d, want 403", rr.Code)
	}

	// An admin's role change on an admin is refused on the locked row.
	rr = do(e.h.UpdateUserRole, http.MethodPatch, "/x", adminID, callerAdminID, auth.RoleAdmin, `{"role":"user"}`)
	if rr.Code != http.StatusForbidden {
		t.Errorf("admin demotes admin: %d, want 403", rr.Code)
	}
}
