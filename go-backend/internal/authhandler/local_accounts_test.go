package authhandler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/users"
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

var localOff = fakeConfig{localauth.EnabledKey: "false"}

// countingRecorder counts failed-login records.
type countingRecorder struct{ n int }

func (c *countingRecorder) RecordFailure(*http.Request) { c.n++ }

func localUser(role string, password string, disabled bool) *users.UserRow {
	hash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	u := &users.UserRow{
		ID: "u-1", Username: "alice", PasswordHash: string(hash),
		AuthMethod: users.AuthMethodLocal, Role: role,
	}
	if disabled {
		at := time.Now()
		u.DisabledAt = &at
	}
	return u
}

func login(h *authhandler.Handler, password string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.Login(rr, makeRequest(http.MethodPost, "/api/auth/login",
		`{"username":"alice","password":"`+password+`"}`, ""))
	return rr
}

// Oracle: the issue — with local login switched off in the admin setting,
// only superadmins log in locally; unset or "true" keeps it on.
func TestLogin_AdminSwitch(t *testing.T) {
	cases := []struct {
		name string
		cfg  fakeConfig
		role string
		want int
	}{
		{"unset, user", fakeConfig{}, auth.RoleUser, http.StatusOK},
		{"true, user", fakeConfig{localauth.EnabledKey: "true"}, auth.RoleUser, http.StatusOK},
		{"false, user refused", localOff, auth.RoleUser, http.StatusUnauthorized},
		{"false, admin refused", localOff, auth.RoleAdmin, http.StatusUnauthorized},
		{"false, superadmin break-glass", localOff, auth.RoleSuperAdmin, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISABLE_LOCAL_AUTH", "")
			h := newHandler(&mockStore{user: localUser(tc.role, "pass-word", false)})
			h.SetConfigReader(tc.cfg)
			if rr := login(h, "pass-word"); rr.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.want, rr.Body)
			}
		})
	}
}

// Oracle: a disabled account does not log in; only the right password
// learns why, a wrong one gets the usual 401.
func TestLogin_DisabledAccount(t *testing.T) {
	rec := &countingRecorder{}
	h := newHandler(&mockStore{user: localUser(auth.RoleSuperAdmin, "pass-word", true)})
	h.SetFailureRecorders(rec)

	rr := login(h, "pass-word")
	if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), `"account_disabled"`) {
		t.Fatalf("right password: %d %s, want 403 account_disabled", rr.Code, rr.Body)
	}
	rr = login(h, "wrong-pass")
	if rr.Code != http.StatusUnauthorized || strings.Contains(rr.Body.String(), "disabled") {
		t.Fatalf("wrong password: %d %s, want a plain 401", rr.Code, rr.Body)
	}
	if rec.n != 1 {
		t.Errorf("failures recorded = %d, want 1 (the wrong password only)", rec.n)
	}
}

// Oracle: the login page shows the form when the switch is on; the admin
// panel learns that the env var holds it off.
func TestListPublicProviders_AdminSwitch(t *testing.T) {
	cases := []struct {
		name                 string
		env                  string
		cfg                  fakeConfig
		wantEnabled, wantEnv bool
	}{
		{"default", "", fakeConfig{}, true, false},
		{"setting off", "", localOff, false, false},
		{"env off wins over setting on", "true", fakeConfig{localauth.EnabledKey: "true"}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISABLE_LOCAL_AUTH", tc.env)
			h := newHandler(&mockStore{})
			h.SetConfigReader(tc.cfg)
			rr := httptest.NewRecorder()
			h.ListPublicProviders(rr, httptest.NewRequest(http.MethodGet, "/api/auth/providers", nil))
			var resp struct {
				LocalAuthEnabled     bool `json:"localAuthEnabled"`
				LocalAuthEnvOverride bool `json:"localAuthEnvOverride"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.LocalAuthEnabled != tc.wantEnabled || resp.LocalAuthEnvOverride != tc.wantEnv {
				t.Errorf("got %+v, want enabled=%v envOverride=%v", resp, tc.wantEnabled, tc.wantEnv)
			}
		})
	}
}

type failingConfig struct{}

func (failingConfig) GetSiteConfigValue(context.Context, string) (*string, error) {
	return nil, errors.New("db down")
}

// Oracle: an unreadable switch hides the local form but still answers 200
// with the provider list, so the SSO buttons stay on the login page.
func TestListPublicProviders_SwitchReadFails(t *testing.T) {
	t.Setenv("DISABLE_LOCAL_AUTH", "")
	h := newHandler(&mockStore{})
	h.SetConfigReader(failingConfig{})
	rr := httptest.NewRecorder()
	h.ListPublicProviders(rr, httptest.NewRequest(http.MethodGet, "/api/auth/providers", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		LocalAuthEnabled bool `json:"localAuthEnabled"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.LocalAuthEnabled {
		t.Error("localAuthEnabled = true on a failed read, want false (fail closed)")
	}
}

// ---------------------------------------------------------------------------
// Password setup links
// ---------------------------------------------------------------------------

const setupToken = "the-secret-token"

// setupStore is mockStore plus the password-setup side. tok is what the
// lookup sees; locked (when set) is what the transaction sees under lock.
type setupStore struct {
	mockStore
	tok, locked *authhandler.PasswordToken
	setHash     string
	setCalls    int
}

var _ authhandler.PasswordSetupStore = (*setupStore)(nil)

func (s *setupStore) GetPasswordToken(_ context.Context, hash string) (*authhandler.PasswordToken, error) {
	if hash != localauth.HashToken(setupToken) {
		return nil, nil
	}
	return s.tok, nil
}

func (s *setupStore) SetPasswordByToken(_ context.Context, hash, passwordHash string,
	check func(*authhandler.PasswordToken) error,
) error {
	s.setCalls++
	t := s.tok
	if s.locked != nil {
		t = s.locked
	}
	if hash != localauth.HashToken(setupToken) {
		t = nil
	}
	if err := check(t); err != nil {
		return err
	}
	s.setHash = passwordHash
	return nil
}

func validToken(role string) *authhandler.PasswordToken {
	return &authhandler.PasswordToken{
		UserID: "u-9", Username: "tester", FirstName: "Tess", LastName: "Ter", Email: "tess@example.org", Role: role, AuthMethod: users.AuthMethodLocal,
		Purpose: localauth.PurposeSetup, ExpiresAt: time.Now().Add(time.Hour),
	}
}

func setupHandler(store *setupStore, cfg fakeConfig, bl auth.BlacklistStore) (*authhandler.Handler, *countingRecorder) {
	if bl == nil {
		bl = newMockBlacklistStore()
	}
	h := authhandler.NewHandler(store, testSecret, auth.NewBlacklist(bl, false))
	h.SetConfigReader(cfg)
	rec := &countingRecorder{}
	h.SetFailureRecorders(rec)
	return h, rec
}

func codeOf(rr *httptest.ResponseRecorder) string {
	var b struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &b)
	return b.Code
}

// Oracle: the issue — a link works once, for 72 h, for an enabled local
// account; an expired or used link says so; with local login off only a
// superadmin's link works. Unknown links count as failed logins.
func TestPasswordSetupLinkStates(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	mod := func(f func(*authhandler.PasswordToken)) *authhandler.PasswordToken {
		t := validToken(auth.RoleUser)
		f(t)
		return t
	}
	cases := []struct {
		name         string
		token        string
		tok          *authhandler.PasswordToken
		cfg          fakeConfig
		wantStatus   int
		wantCode     string
		wantFailures int
	}{
		{name: "valid", token: setupToken, tok: validToken(auth.RoleUser), wantStatus: 200},
		{name: "unknown", token: "guess", tok: validToken(auth.RoleUser), wantStatus: 404, wantCode: "setup_link_invalid", wantFailures: 1},
		{name: "used", token: setupToken, tok: mod(func(t *authhandler.PasswordToken) { t.UsedAt = &past }), wantStatus: 410, wantCode: "setup_link_used"},
		{name: "expired", token: setupToken, tok: mod(func(t *authhandler.PasswordToken) { t.ExpiresAt = past }), wantStatus: 410, wantCode: "setup_link_expired"},
		{name: "disabled account reads as unknown", token: setupToken, tok: mod(func(t *authhandler.PasswordToken) { t.DisabledAt = &past }), wantStatus: 404, wantCode: "setup_link_invalid", wantFailures: 1},
		{name: "no longer local", token: setupToken, tok: mod(func(t *authhandler.PasswordToken) { t.AuthMethod = "oidc" }), wantStatus: 404, wantCode: "setup_link_invalid", wantFailures: 1},
		{name: "system account's old link reads as unknown", token: setupToken, tok: mod(func(t *authhandler.PasswordToken) { t.Username = "ilias-lfassistant" }), wantStatus: 404, wantCode: "setup_link_invalid", wantFailures: 1},
		{name: "local off", token: setupToken, tok: validToken(auth.RoleAdmin), cfg: localOff, wantStatus: 409, wantCode: "local_auth_disabled"},
		{name: "local off, superadmin", token: setupToken, tok: validToken(auth.RoleSuperAdmin), cfg: localOff, wantStatus: 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISABLE_LOCAL_AUTH", "")
			store := &setupStore{tok: tc.tok}
			h, rec := setupHandler(store, tc.cfg, nil)
			rr := httptest.NewRecorder()
			h.CheckPasswordSetup(rr, makeRequest(http.MethodPost, "/x", `{"token":"`+tc.token+`"}`, ""))
			if rr.Code != tc.wantStatus || codeOf(rr) != tc.wantCode {
				t.Fatalf("check: %d %s, want %d %q", rr.Code, rr.Body, tc.wantStatus, tc.wantCode)
			}
			if rec.n != tc.wantFailures {
				t.Errorf("failures = %d, want %d", rec.n, tc.wantFailures)
			}
			if tc.wantStatus == http.StatusOK {
				for _, want := range []string{`"username":"tester"`, `"firstName":"Tess"`, `"lastName":"Ter"`, `"email":"tess@example.org"`} {
					if !strings.Contains(rr.Body.String(), want) {
						t.Errorf("check body = %s, want %s", rr.Body, want)
					}
				}
			}

			// Completing behaves the same; only a valid link sets a password.
			rr = httptest.NewRecorder()
			h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x",
				`{"token":"`+tc.token+`","password":"new-password"}`, ""))
			want := tc.wantStatus
			if want == http.StatusOK {
				want = http.StatusNoContent
			}
			if rr.Code != want || codeOf(rr) != tc.wantCode {
				t.Fatalf("complete: %d %s, want %d %q", rr.Code, rr.Body, want, tc.wantCode)
			}
			if (store.setHash != "") != (want == http.StatusNoContent) {
				t.Errorf("password set = %v, want %v", store.setHash != "", want == http.StatusNoContent)
			}
		})
	}
}

// Oracle: the password is stored as bcrypt of the submitted value, and the
// account's sessions end.
func TestCompletePasswordSetup_SetsHashAndRevokes(t *testing.T) {
	store := &setupStore{tok: validToken(auth.RoleUser)}
	bl := newMockBlacklistStore()
	h, _ := setupHandler(store, nil, bl)
	rr := httptest.NewRecorder()
	h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x",
		`{"token":"`+setupToken+`","password":"new-password"}`, ""))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body)
	}
	if bcrypt.CompareHashAndPassword([]byte(store.setHash), []byte("new-password")) != nil {
		t.Error("stored hash does not match the new password")
	}
	if _, err := bl.Get(context.Background(), "user:tokens:invalidated:u-9"); err != nil {
		t.Errorf("sessions not revoked: %v (keys %v)", err, bl.data)
	}
}

// Oracle: the password rule (8 runes to 72 bytes) is checked before any
// write.
func TestCompletePasswordSetup_PasswordRule(t *testing.T) {
	for _, pw := range []string{"short", strings.Repeat("ü", 37)} {
		store := &setupStore{tok: validToken(auth.RoleUser)}
		h, _ := setupHandler(store, nil, nil)
		rr := httptest.NewRecorder()
		h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x",
			`{"token":"`+setupToken+`","password":"`+pw+`"}`, ""))
		if rr.Code != http.StatusBadRequest || codeOf(rr) != "password_invalid" || store.setCalls != 0 {
			t.Errorf("%q: %d %s, store calls %d; want 400 password_invalid, none", pw, rr.Code, rr.Body, store.setCalls)
		}
	}
}

// Oracle: of two submissions of one link only the first wins — the locked
// re-check sees the link spent.
func TestCompletePasswordSetup_SpentUnderLock(t *testing.T) {
	used := validToken(auth.RoleUser)
	now := time.Now()
	used.UsedAt = &now
	store := &setupStore{tok: validToken(auth.RoleUser), locked: used}
	h, _ := setupHandler(store, nil, nil)
	rr := httptest.NewRecorder()
	h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x",
		`{"token":"`+setupToken+`","password":"new-password"}`, ""))
	if rr.Code != http.StatusGone || codeOf(rr) != "setup_link_used" || store.setHash != "" {
		t.Fatalf("got %d %s (set %v), want 410 setup_link_used, nothing set", rr.Code, rr.Body, store.setHash != "")
	}
}

// failingBlacklist refuses every write.
type failingBlacklist struct{ mockBlacklistStore }

func (failingBlacklist) Set(context.Context, string, any, time.Duration) error {
	return errors.New("redis down")
}

// Oracle: the store raises the session generation with the password
// (TestSetPasswordByToken_PG), which ends the old sessions; the Redis cutoff
// is only the fast path, so its failure no longer blocks the password.
func TestCompletePasswordSetup_RevokeFails(t *testing.T) {
	store := &setupStore{tok: validToken(auth.RoleUser)}
	h, _ := setupHandler(store, nil, &failingBlacklist{*newMockBlacklistStore()})
	rr := httptest.NewRecorder()
	h.CompletePasswordSetup(rr, makeRequest(http.MethodPost, "/x",
		`{"token":"`+setupToken+`","password":"new-password"}`, ""))
	if rr.Code != http.StatusNoContent || store.setHash == "" {
		t.Fatalf("got %d (set %v), want 204 and the password set", rr.Code, store.setHash != "")
	}
}
