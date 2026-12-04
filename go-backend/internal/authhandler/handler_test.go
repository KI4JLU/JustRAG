package authhandler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/users"
)

// ---------------------------------------------------------------------------
// Mock store
// ---------------------------------------------------------------------------

var (
	_ authhandler.Store   = (*mockStore)(nil)
	_ auth.BlacklistStore = (*mockBlacklistStore)(nil)
)

type mockStore struct {
	user      *users.UserRow
	providers []adminproviders.AuthProviderRow
	// getByIDErr fails GetUserByID.
	getByIDErr error

	// Records ApplyPendingInvites calls so tests can assert promotion fired.
	appliedInviteUserID   string
	appliedInviteUsername string
	applyInvitesErr       error
}

func (m *mockStore) ApplyPendingInvites(_ context.Context, userID, username string) error {
	m.appliedInviteUserID = userID
	m.appliedInviteUsername = username
	return m.applyInvitesErr
}

func (m *mockStore) SyncProfile(_ context.Context, _ string, _ authhandler.ProviderProfile) (*users.UserRow, error) {
	return nil, nil
}

func (m *mockStore) GetUserByID(_ context.Context, id string) (*users.UserRow, error) {
	if m.getByIDErr != nil {
		return nil, m.getByIDErr
	}
	if m.user != nil && m.user.ID == id {
		return m.user, nil
	}
	return nil, nil
}

func (m *mockStore) GetUserByUsername(_ context.Context, _ string) (*users.UserRow, error) {
	return m.user, nil
}

func (m *mockStore) GetUsersByUsername(_ context.Context, username string) ([]*users.UserRow, error) {
	if m.user != nil && strings.EqualFold(m.user.Username, username) {
		return []*users.UserRow{m.user}, nil
	}
	return nil, nil
}

func (m *mockStore) GetUserByExternalID(_ context.Context, externalID string) (*users.UserRow, error) {
	if m.user != nil && m.user.ExternalID != nil && *m.user.ExternalID == externalID {
		return m.user, nil
	}
	return nil, nil
}

func (m *mockStore) BindLDAPIdentity(_ context.Context, userID, ldapID string) (*users.UserRow, error) {
	if m.user != nil && m.user.ID == userID && m.user.ExternalID == nil {
		m.user.ExternalID = &ldapID
		return m.user, nil
	}
	return nil, nil
}

func (m *mockStore) GetUsersByUsernames(ctx context.Context, names []string) ([]*users.UserRow, error) {
	for _, n := range names {
		if rows, _ := m.GetUsersByUsername(ctx, n); len(rows) > 0 {
			return rows, nil
		}
	}
	return nil, nil
}

func (m *mockStore) CreateLDAPUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error) {
	return m.CreateUser(ctx, data)
}

func (m *mockStore) CreateUser(_ context.Context, data users.UserCreate) (*users.UserRow, error) {
	return &users.UserRow{
		ID:       "new-user-id",
		Username: data.Username,
		Role:     data.Role,
	}, nil
}

func (m *mockStore) GetActiveAuthProviders(_ context.Context) ([]adminproviders.AuthProviderRow, error) {
	return m.providers, nil
}

// ---------------------------------------------------------------------------
// Mock blacklist store
// ---------------------------------------------------------------------------

type mockBlacklistStore struct {
	data map[string]string
}

func newMockBlacklistStore() *mockBlacklistStore {
	return &mockBlacklistStore{data: map[string]string{}}
}

func (m *mockBlacklistStore) Get(_ context.Context, key string) (string, error) {
	v, ok := m.data[key]
	if !ok {
		return "", auth.ErrKeyNotFound
	}
	return v, nil
}

func (m *mockBlacklistStore) Set(_ context.Context, key string, value any, _ time.Duration) error {
	m.data[key] = value.(string)
	return nil
}

func (m *mockBlacklistStore) Exists(_ context.Context, keys ...string) (int64, error) {
	var count int64
	for _, k := range keys {
		if _, ok := m.data[k]; ok {
			count++
		}
	}
	return count, nil
}

func (m *mockBlacklistStore) Pipeline(_ context.Context, _ func(pipe auth.PipelineExecer) error) error {
	return fmt.Errorf("pipeline not supported in mock")
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const testSecret = "test-secret-key"

func newHandler(store authhandler.Store) *authhandler.Handler {
	bl := auth.NewBlacklist(newMockBlacklistStore(), false)
	return authhandler.NewHandler(store, testSecret, bl)
}

func makeRequest(method, path, body string, authToken string) *http.Request {
	bodyReader := bytes.NewReader([]byte(body))
	req := httptest.NewRequest(method, path, bodyReader)
	req.Header.Set("Content-Type", "application/json")
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	return req
}

func parseToken(t *testing.T, tokenStr string) jwt.MapClaims {
	t.Helper()
	tok, err := jwt.Parse(tokenStr, func(token *jwt.Token) (any, error) {
		return []byte(testSecret), nil
	})
	if err != nil {
		t.Fatalf("failed to parse token: %v", err)
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("claims are not MapClaims")
	}
	return claims
}

// signTestToken creates a valid JWT signed with testSecret for use in logout/refresh tests.
func signTestToken(id, username, role, jti string) string {
	now := time.Now()
	exp := now.Add(24 * time.Hour)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id":       id,
		"username": username,
		"role":     role,
		"jti":      jti,
		"iat":      now.Unix(),
		"exp":      exp.Unix(),
	})
	signed, _ := tok.SignedString([]byte(testSecret))
	return signed
}

// signTestTokenWith signs claims as given.
func signTestTokenWith(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// signGenToken signs a token for alice under session generation sv.
func signGenToken(t *testing.T, id, jti string, sv int64) string {
	t.Helper()
	now := time.Now()
	return signTestTokenWith(t, jwt.MapClaims{
		"id": id, "username": "alice", "role": "user", "jti": jti,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), auth.ClaimSessionVersion: sv,
	})
}

// withUserContext injects auth.Claims into the request context (simulates auth middleware).
func withUserContext(r *http.Request, claims *auth.Claims) *http.Request {
	ctx := auth.WithUser(r.Context(), claims)
	return r.WithContext(ctx)
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

// 1. Login with valid local credentials → 200 + JWT + user object.
func TestLogin_ValidCredentials(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "user-123",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"correct-password"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Token string `json:"token"`
		User  struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Token == "" {
		t.Fatal("expected non-empty token")
	}
	if resp.User.ID != "user-123" {
		t.Errorf("expected user ID user-123, got %q", resp.User.ID)
	}
	if resp.User.Username != "alice" {
		t.Errorf("expected username alice, got %q", resp.User.Username)
	}

	// Verify the JWT is parseable with the test secret.
	claims := parseToken(t, resp.Token)
	if claims["username"] != "alice" {
		t.Errorf("JWT username mismatch: %v", claims["username"])
	}
	if claims["jti"] == "" {
		t.Error("JWT missing jti")
	}
}

// 2. Login missing username → 400.
func TestLogin_MissingUsername(t *testing.T) {
	h := newHandler(&mockStore{})

	body := `{"password":"somepass"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

// 3. Login wrong password → 401.
func TestLogin_WrongPassword(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "user-123",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
		providers: []adminproviders.AuthProviderRow{}, // no LDAP providers
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"wrong-password"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if !strings.Contains(resp["error"], "Invalid username or password") {
		t.Errorf("unexpected error message: %q", resp["error"])
	}
}

// 4. Logout → 200 + message.
func TestLogout(t *testing.T) {
	h := newHandler(&mockStore{})

	tokenStr := signTestToken("user-123", "alice", "user", "some-jti")
	req := makeRequest(http.MethodPost, "/api/auth/logout", "", tokenStr)
	// Simulate auth middleware having already run by injecting context.
	req = withUserContext(req, &auth.Claims{
		ID: "user-123", Username: "alice", Role: "user", JTI: "some-jti",
	})

	rr := httptest.NewRecorder()
	h.Logout(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp map[string]string
	json.NewDecoder(rr.Body).Decode(&resp)
	if resp["message"] != "Logged out" {
		t.Errorf("unexpected message: %q", resp["message"])
	}
}

// 5. Local auth disabled + superadmin → breakglass login succeeds.
func TestLogin_LocalDisabled_SuperadminBreakglass(t *testing.T) {
	t.Setenv("DISABLE_LOCAL_AUTH", "true")
	hash, _ := bcrypt.GenerateFromPassword([]byte("admin-pass"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "su-1",
			Username:     "root",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "superadmin",
		},
		providers: []adminproviders.AuthProviderRow{},
	}
	h := newHandler(store)

	body := `{"username":"root","password":"admin-pass"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 (breakglass), got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Token == "" {
		t.Error("expected non-empty token in breakglass response")
	}
}

// 6. Local auth disabled + regular user → rejected with 401.
func TestLogin_LocalDisabled_RegularUserRejected(t *testing.T) {
	t.Setenv("DISABLE_LOCAL_AUTH", "true")
	hash, _ := bcrypt.GenerateFromPassword([]byte("user-pass"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "u-1",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
		providers: []adminproviders.AuthProviderRow{},
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"user-pass"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 (regular local user blocked), got %d: %s", rr.Code, rr.Body.String())
	}
}

// 7. Refresh → 200 + new token with different jti, under the same session
// generation.
func TestRefresh(t *testing.T) {
	h := newHandler(&mockStore{user: &users.UserRow{ID: "user-123", Username: "alice", Role: "user", SessionVersion: 3}})

	originalJTI := "original-jti"
	tokenStr := signGenToken(t, "user-123", originalJTI, 3)
	req := makeRequest(http.MethodPost, "/api/auth/refresh", "", tokenStr)
	req = withUserContext(req, &auth.Claims{
		ID: "user-123", Username: "alice", Role: "user", JTI: originalJTI,
		SessionVersion: 3, HasSessionVersion: true,
	})

	rr := httptest.NewRecorder()
	h.Refresh(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Token string `json:"token"`
		User  struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Token == "" {
		t.Fatal("expected non-empty token")
	}

	newClaims := parseToken(t, resp.Token)
	newJTI, _ := newClaims["jti"].(string)
	if newJTI == "" {
		t.Error("new token missing jti")
	}
	if newJTI == originalJTI {
		t.Error("refresh should produce a new jti, got the same one")
	}
	if newClaims["username"] != "alice" {
		t.Errorf("expected username alice in refreshed token, got %v", newClaims["username"])
	}
	if sv, _ := newClaims[auth.ClaimSessionVersion].(float64); sv != 3 {
		t.Errorf("refreshed token sv = %v, want 3", newClaims[auth.ClaimSessionVersion])
	}
}

// TestRefresh_RefusesOtherGeneration: a refresh re-checks the row. Oracle:
// the session generation is the authority — a token whose generation is not
// the row's current one (a revocation since, possibly unseen by a cached
// middleware read), or that carries none (issued before generations), gets
// no new token.
func TestRefresh_RefusesOtherGeneration(t *testing.T) {
	cases := []struct {
		name   string
		rowGen int64
		claims auth.Claims
	}{
		{"older generation", 3, auth.Claims{ID: "user-123", Username: "alice", Role: "user", JTI: "j", SessionVersion: 2, HasSessionVersion: true}},
		// Generation 0 is what a token without one counts as in the
		// middleware; refresh still refuses it.
		{"no generation, row at 0", 0, auth.Claims{ID: "user-123", Username: "alice", Role: "user", JTI: "j"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHandler(&mockStore{user: &users.UserRow{ID: "user-123", Username: "alice", Role: "user", SessionVersion: tc.rowGen}})
			req := withUserContext(makeRequest(http.MethodPost, "/api/auth/refresh", "", "x"), &tc.claims)
			rr := httptest.NewRecorder()
			h.Refresh(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401: %s", rr.Code, rr.Body)
			}
		})
	}
}

// fixedVersions is a SessionVersionStore that always answers gen.
type fixedVersions int64

func (f fixedVersions) SessionVersion(context.Context, string) (int64, bool, error) {
	return int64(f), true, nil
}

// TestRefresh_LookupFailure_503: the middleware admitted the token on a warm
// generation cache, then refresh's row read fails. Oracle: the middleware's
// answer for an unknown generation — 503 with the same body, never a new
// token and never 401 (the session is not known to be over).
func TestRefresh_LookupFailure_503(t *testing.T) {
	bl := auth.NewBlacklist(newMockBlacklistStore(), false)
	versions := auth.NewSessionVersions(fixedVersions(3))
	bl.SetSessionVersions(versions)
	if _, _, err := versions.Current(context.Background(), "user-123", 0); err != nil {
		t.Fatal(err)
	}
	store := &mockStore{user: &users.UserRow{ID: "user-123", Username: "alice", Role: "user", SessionVersion: 3}, getByIDErr: errors.New("db down")}
	h := authhandler.NewHandler(store, testSecret, bl)
	mw := auth.NewMiddleware(testSecret, bl)

	tok := signTestTokenWith(t, jwt.MapClaims{
		"id": "user-123", "username": "alice", "role": "user", "jti": "j-503",
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), auth.ClaimSessionVersion: 3,
	})
	rr := httptest.NewRecorder()
	mw.Authenticate(http.HandlerFunc(h.Refresh)).ServeHTTP(rr, makeRequest(http.MethodPost, "/api/auth/refresh", "", tok))

	want := httptest.NewRecorder()
	auth.WriteSessionUnavailable(context.Background(), want)
	if rr.Code != http.StatusServiceUnavailable || rr.Body.String() != want.Body.String() {
		t.Fatalf("got %d %q, want 503 %q", rr.Code, rr.Body, want.Body)
	}
}

// TestLogin_TokenCarriesGeneration: the login token carries the generation of
// the row it authenticated against. Oracle: users.session_version as the
// store returned it.
func TestLogin_TokenCarriesGeneration(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("user-pass"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(&mockStore{user: &users.UserRow{
		ID: "user-123", Username: "alice", Role: "user", AuthMethod: users.AuthMethodLocal,
		PasswordHash: string(hash), SessionVersion: 5,
	}})
	rr := httptest.NewRecorder()
	h.Login(rr, makeRequest(http.MethodPost, "/api/auth/login", `{"username":"alice","password":"user-pass"}`, ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body)
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if sv, _ := parseToken(t, resp.Token)[auth.ClaimSessionVersion].(float64); sv != 5 {
		t.Errorf("sv = %v, want 5", sv)
	}
}

// Invitations parked for a username wait for that directory user (LDAP or
// OIDC); a local login of the same name must not claim them.
func TestLogin_LocalDoesNotApplyPendingInvites(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "user-123",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"correct-password"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.appliedInviteUserID != "" {
		t.Errorf("local login applied pending invites for %q", store.appliedInviteUserID)
	}
}

// Wrong password must not trigger invite promotion. respondWithToken only
// runs after successful authentication; a failed login is not "success" and
// must leave any pending invites untouched.
func TestLogin_WrongPassword_DoesNotApplyPendingInvites(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "user-123",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
		providers: []adminproviders.AuthProviderRow{}, // no LDAP providers
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"wrong-password"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rr.Code, rr.Body.String())
	}
	if store.appliedInviteUsername != "" {
		t.Errorf("expected ApplyPendingInvites NOT to fire on failed login, got username %q", store.appliedInviteUsername)
	}
	if store.appliedInviteUserID != "" {
		t.Errorf("expected ApplyPendingInvites NOT to fire on failed login, got user id %q", store.appliedInviteUserID)
	}
}

// Invite promotion is best-effort: a failure must not block the login.
func TestLogin_PendingInviteFailureDoesNotBlockLogin(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)

	store := &mockStore{
		user: &users.UserRow{
			ID:           "user-123",
			Username:     "alice",
			PasswordHash: string(hash),
			AuthMethod:   users.AuthMethodLocal,
			Role:         "user",
		},
		applyInvitesErr: fmt.Errorf("database unavailable"),
	}
	h := newHandler(store)

	body := `{"username":"alice","password":"correct-password"}`
	req := makeRequest(http.MethodPost, "/api/auth/login", body, "")
	rr := httptest.NewRecorder()
	h.Login(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 despite invite failure, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Token == "" {
		t.Fatal("expected a token despite invite failure")
	}
}

// TestLogin_ExternalAccountWithHash_Refused: an LDAP or OIDC account that
// carries a valid bcrypt hash (the profile route once let admins set one)
// does not log in with it locally. Oracle: only auth_method local takes the
// local password path.
func TestLogin_ExternalAccountWithHash_Refused(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("planted-password"), bcrypt.MinCost)
	for _, method := range []string{"ldap", "oidc"} {
		t.Run(method, func(t *testing.T) {
			store := &mockStore{user: &users.UserRow{
				ID: "user-ext", Username: "alice", PasswordHash: string(hash),
				AuthMethod: method, Role: "user",
			}}
			h := newHandler(store)
			req := makeRequest(http.MethodPost, "/api/auth/login", `{"username":"alice","password":"planted-password"}`, "")
			rr := httptest.NewRecorder()
			h.Login(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d: %s", rr.Code, rr.Body.String())
			}
		})
	}
}

// Oracle: localauth.IsSystemAccount — the login answer flags a local seed
// account and leaves the flag out for every other account.
func TestLogin_SystemAccountFlag(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)
	for _, tc := range []struct {
		username string
		want     bool
	}{{"admin", true}, {"alice", false}} {
		store := &mockStore{user: &users.UserRow{
			ID: "user-1", Username: tc.username, PasswordHash: string(hash),
			AuthMethod: users.AuthMethodLocal, Role: "superadmin",
		}}
		rr := httptest.NewRecorder()
		newHandler(store).Login(rr, makeRequest(http.MethodPost, "/api/auth/login",
			`{"username":"`+tc.username+`","password":"correct-password"}`, ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: login = %d: %s", tc.username, rr.Code, rr.Body)
		}
		if got := strings.Contains(rr.Body.String(), `"systemAccount":true`); got != tc.want {
			t.Errorf("%s: systemAccount in %s = %v, want %v", tc.username, rr.Body, got, tc.want)
		}
	}
}

// Refresh refuses a disabled or deleted account even when its token is still
// valid: the Redis invalidation marker may be gone, the row is the authority.
func TestRefresh_RefusesDisabledOrMissingUser(t *testing.T) {
	disabledAt := time.Now()
	cases := map[string]*mockStore{
		"disabled": {user: &users.UserRow{ID: "user-123", Username: "alice", Role: "user", DisabledAt: &disabledAt, SessionVersion: 2}},
		"deleted":  {},
	}
	for name, store := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHandler(store)
			// The token's generation matches the row: only the disabled or
			// missing account refuses it.
			tokenStr := signGenToken(t, "user-123", "jti-1", 2)
			req := makeRequest(http.MethodPost, "/api/auth/refresh", "", tokenStr)
			req = withUserContext(req, &auth.Claims{ID: "user-123", Username: "alice", Role: "user", JTI: "jti-1",
				SessionVersion: 2, HasSessionVersion: true})
			rr := httptest.NewRecorder()
			h.Refresh(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d: %s", rr.Code, rr.Body.String())
			}
		})
	}
}
