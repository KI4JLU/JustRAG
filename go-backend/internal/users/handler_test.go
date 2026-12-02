package users_test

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

	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/users"
)

// ---------------------------------------------------------------------------
// Mock store
// ---------------------------------------------------------------------------

var _ users.Store = (*mockStore)(nil)

type mockStore struct {
	byID       *users.UserRow
	byUsername *users.UserRow
	byTerm     *users.UserRow
	updated    *users.UserRow
	err        error
	// lastUpdate is what UpdateUser was last called with; nil when it wasn't.
	lastUpdate *users.UserUpdate
	// rowNow is the row as a concurrent change left it by the time the
	// guarded write runs; nil means unchanged since the read (byID).
	rowNow *users.UserRow
}

func (m *mockStore) GetUserByID(_ context.Context, _ string) (*users.UserRow, error) {
	return m.byID, m.err
}

func (m *mockStore) GetUserByUsername(_ context.Context, _ string) (*users.UserRow, error) {
	return m.byUsername, m.err
}

func (m *mockStore) SearchUserByTerm(_ context.Context, _ string) (*users.UserRow, error) {
	return m.byTerm, m.err
}

func (m *mockStore) UpdateUser(_ context.Context, _ string, data users.UserUpdate) (*users.UserRow, error) {
	m.lastUpdate = &data
	return m.updated, m.err
}

// UpdateUserGuarded mirrors the PG store's contract: the guard is matched
// against the row as it is at write time (rowNow, or byID when unset), no
// match → nil; the hook runs before the "commit", and an error from it leaves
// nothing written (lastUpdate stays nil).
func (m *mockStore) UpdateUserGuarded(ctx context.Context, _ string, data users.UserUpdate, guard users.UserGuard, beforeCommit func(context.Context) error) (*users.UserRow, error) {
	if m.err != nil {
		return nil, m.err
	}
	now := m.rowNow
	if now == nil {
		now = m.byID
	}
	if now == nil || now.PasswordHash != guard.PasswordHash || now.Role != guard.Role || now.AuthMethod != guard.AuthMethod {
		return nil, nil
	}
	if err := beforeCommit(ctx); err != nil {
		return nil, err
	}
	m.lastUpdate = &data
	return m.updated, nil
}

// fakeTokens records whose tokens were revoked; err fails every revocation.
type fakeTokens struct {
	revoked []string
	err     error
}

func (f *fakeTokens) RevokeUserTokens(_ context.Context, userID string) error {
	if f.err != nil {
		return f.err
	}
	f.revoked = append(f.revoked, userID)
	return nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func makeUser(id, username, role string) *users.UserRow {
	email := username + "@example.com"
	first := "First"
	last := "Last"
	return &users.UserRow{
		ID:           id,
		Username:     username,
		PasswordHash: "$2a$10$somehash",
		FirstName:    &first,
		LastName:     &last,
		Email:        &email,
		Role:         role,
		CreatedAt:    time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

// newGetRequest creates a GET request with PathValue set for "id".
func newGetRequest(id string, claims *auth.Claims) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/users/"+id, nil)
	// Inject path value (Go 1.22+ net/http uses r.PathValue)
	req.SetPathValue("id", id)
	if claims != nil {
		ctx := auth.WithUser(req.Context(), claims)
		req = req.WithContext(ctx)
	}
	return req
}

// ---------------------------------------------------------------------------
// Tests: GetUser
// ---------------------------------------------------------------------------

func TestGetUser_OwnProfile_FullResponse(t *testing.T) {
	user := makeUser("11111111-1111-1111-1111-111111111111", "alice", "user")
	store := &mockStore{byID: user}
	h := users.NewHandler(store, &fakeTokens{})

	req := newGetRequest("11111111-1111-1111-1111-111111111111", &auth.Claims{
		ID:   "11111111-1111-1111-1111-111111111111",
		Role: "user",
	})
	rec := httptest.NewRecorder()
	h.GetUser(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// Full response should include email, role, createdAt
	if _, ok := body["email"]; !ok {
		t.Error("expected email in own-profile response")
	}
	if _, ok := body["role"]; !ok {
		t.Error("expected role in own-profile response")
	}
	if _, ok := body["createdAt"]; !ok {
		t.Error("expected createdAt in own-profile response")
	}
	if body["id"] != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("unexpected id: %v", body["id"])
	}
}

func TestGetUser_OtherUser_LimitedResponse(t *testing.T) {
	foundUser := makeUser("22222222-2222-2222-2222-222222222222", "bob", "user")
	store := &mockStore{byID: foundUser}
	h := users.NewHandler(store, &fakeTokens{})

	// viewer is a different user (not admin)
	req := newGetRequest("22222222-2222-2222-2222-222222222222", &auth.Claims{
		ID:   "33333333-3333-3333-3333-333333333333",
		Role: "user",
	})
	rec := httptest.NewRecorder()
	h.GetUser(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	// Limited response: id, username, firstName, lastName only
	if _, ok := body["email"]; ok {
		t.Error("expected email to be absent in limited response")
	}
	if _, ok := body["role"]; ok {
		t.Error("expected role to be absent in limited response")
	}
	if _, ok := body["createdAt"]; ok {
		t.Error("expected createdAt to be absent in limited response")
	}
	if body["username"] != "bob" {
		t.Errorf("expected username bob, got %v", body["username"])
	}
}

func TestGetUser_NotFound_Returns404(t *testing.T) {
	store := &mockStore{byID: nil, byUsername: nil, byTerm: nil}
	h := users.NewHandler(store, &fakeTokens{})

	req := newGetRequest("nobody", nil)
	rec := httptest.NewRecorder()
	h.GetUser(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Tests: UpdateUser
// ---------------------------------------------------------------------------

func TestUpdateUser_OwnProfile_Succeeds(t *testing.T) {
	id := "11111111-1111-1111-1111-111111111111"
	existing := makeUser(id, "alice", "user")
	updated := makeUser(id, "alice", "user")
	newFirst := "Alicia"
	updated.FirstName = &newFirst

	store := &mockStore{byID: existing, updated: updated}
	h := users.NewHandler(store, &fakeTokens{})

	body := map[string]string{"firstName": "Alicia"}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader(bodyBytes))
	req.SetPathValue("id", id)
	ctx := auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: "user"})
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["firstName"] != "Alicia" {
		t.Errorf("expected firstName=Alicia, got %v", resp["firstName"])
	}
	// Password hash must not appear in the response
	if _, ok := resp["passwordHash"]; ok {
		t.Error("passwordHash must not be in the response")
	}
}

func TestUpdateUser_OtherUser_Returns403(t *testing.T) {
	targetID := "22222222-2222-2222-2222-222222222222"
	viewerID := "33333333-3333-3333-3333-333333333333"

	store := &mockStore{}
	h := users.NewHandler(store, &fakeTokens{})

	body := map[string]string{"firstName": "Hacker"}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+targetID, bytes.NewReader(bodyBytes))
	req.SetPathValue("id", targetID)
	ctx := auth.WithUser(req.Context(), &auth.Claims{ID: viewerID, Role: "user"})
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
}

func TestUpdateUser_UserNotFound_Returns404(t *testing.T) {
	id := "44444444-4444-4444-4444-444444444444"

	store := &mockStore{byID: nil} // GetUserByID returns nil
	h := users.NewHandler(store, &fakeTokens{})

	body := map[string]string{"firstName": "Ghost"}
	bodyBytes, _ := json.Marshal(body)

	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader(bodyBytes))
	req.SetPathValue("id", id)
	ctx := auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: "user"})
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Tests: UpdateUser password rules
// ---------------------------------------------------------------------------

// TestUpdateUser_Password pins who may set which password. Oracle: the rules
// in the handler's doc comment — a local target only; self needs the current
// password; only a superadmin sets a superadmin's; a set password revokes the
// target's sessions and nothing is written or revoked when refused.
func TestUpdateUser_Password(t *testing.T) {
	const (
		selfID  = "11111111-1111-1111-1111-111111111111"
		otherID = "22222222-2222-2222-2222-222222222222"
	)
	currentHash, err := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	target := func(id, role, method string) *users.UserRow {
		u := makeUser(id, "target", role)
		u.AuthMethod = method
		u.PasswordHash = string(currentHash)
		if method == "ldap" {
			u.PasswordHash = "$ldap$provisioned"
		}
		return u
	}
	strPtr := func(s string) *string { return &s }

	cases := []struct {
		name     string
		viewer   auth.Claims
		target   *users.UserRow
		password string
		current  *string
		want     int
	}{
		{"self with current password", auth.Claims{ID: selfID, Role: "user"}, target(selfID, "user", "local"), "new-password", strPtr("old-password"), http.StatusOK},
		{"self without current password", auth.Claims{ID: selfID, Role: "user"}, target(selfID, "user", "local"), "new-password", nil, http.StatusBadRequest},
		{"self with wrong current password", auth.Claims{ID: selfID, Role: "user"}, target(selfID, "user", "local"), "new-password", strPtr("guess"), http.StatusForbidden},
		{"superadmin on self still needs current", auth.Claims{ID: selfID, Role: "superadmin"}, target(selfID, "superadmin", "local"), "new-password", nil, http.StatusBadRequest},
		{"admin sets a user's password", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "user", "local"), "new-password", nil, http.StatusOK},
		{"admin sets an api-user's password", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "api-user", "local"), "new-password", nil, http.StatusOK},
		{"admin refused on another admin", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "admin", "local"), "new-password", nil, http.StatusForbidden},
		{"superadmin sets an admin's password", auth.Claims{ID: selfID, Role: "superadmin"}, target(otherID, "admin", "local"), "new-password", nil, http.StatusOK},
		{"admin refused on a superadmin", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "superadmin", "local"), "new-password", nil, http.StatusForbidden},
		{"superadmin sets a superadmin's password", auth.Claims{ID: selfID, Role: "superadmin"}, target(otherID, "superadmin", "local"), "new-password", nil, http.StatusOK},
		{"admin refused on an ldap account", auth.Claims{ID: selfID, Role: "superadmin"}, target(otherID, "user", "ldap"), "new-password", nil, http.StatusBadRequest},
		{"admin refused on an oidc account", auth.Claims{ID: selfID, Role: "superadmin"}, target(otherID, "user", "oidc"), "new-password", nil, http.StatusBadRequest},
		{"oidc user refused on self", auth.Claims{ID: selfID, Role: "user"}, target(selfID, "user", "oidc"), "new-password", strPtr("old-password"), http.StatusBadRequest},
		{"too short", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "user", "local"), "short", nil, http.StatusBadRequest},
		{"eight bytes but two characters", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "user", "local"), "😀😀", nil, http.StatusBadRequest},
		{"longer than bcrypt takes", auth.Claims{ID: selfID, Role: "admin"}, target(otherID, "user", "local"), strings.Repeat("a", 73), nil, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{byID: tc.target, updated: tc.target}
			tokens := &fakeTokens{}
			h := users.NewHandler(store, tokens)

			body := map[string]any{"password": tc.password}
			if tc.current != nil {
				body["currentPassword"] = *tc.current
			}
			bodyBytes, _ := json.Marshal(body)
			req := httptest.NewRequest(http.MethodPatch, "/api/users/"+tc.target.ID, bytes.NewReader(bodyBytes))
			req.SetPathValue("id", tc.target.ID)
			viewer := tc.viewer
			req = req.WithContext(auth.WithUser(req.Context(), &viewer))
			rec := httptest.NewRecorder()
			h.UpdateUser(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want != http.StatusOK {
				if store.lastUpdate != nil {
					t.Error("refused change still reached the store")
				}
				if len(tokens.revoked) != 0 {
					t.Errorf("refused change revoked sessions: %v", tokens.revoked)
				}
				return
			}
			if store.lastUpdate == nil || store.lastUpdate.PasswordHash == nil {
				t.Fatal("password hash not written")
			}
			if bcrypt.CompareHashAndPassword([]byte(*store.lastUpdate.PasswordHash), []byte(tc.password)) != nil {
				t.Error("stored hash does not match the new password")
			}
			// Revoked inside the transaction and once more after the commit.
			if len(tokens.revoked) != 2 || tokens.revoked[0] != tc.target.ID || tokens.revoked[1] != tc.target.ID {
				t.Errorf("revoked = %v, want [%s %s]", tokens.revoked, tc.target.ID, tc.target.ID)
			}
		})
	}
}

// TestUpdateUser_ProfileOnly_KeepsSessions: a change without a password
// writes no hash and revokes nothing.
func TestUpdateUser_ProfileOnly_KeepsSessions(t *testing.T) {
	id := "11111111-1111-1111-1111-111111111111"
	user := makeUser(id, "alice", "user")
	store := &mockStore{byID: user, updated: user}
	tokens := &fakeTokens{}
	h := users.NewHandler(store, tokens)

	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader([]byte(`{"firstName":"Alicia"}`)))
	req.SetPathValue("id", id)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: "user"}))
	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body.String())
	}
	if store.lastUpdate.PasswordHash != nil {
		t.Error("profile change wrote a password hash")
	}
	if len(tokens.revoked) != 0 {
		t.Errorf("profile change revoked sessions: %v", tokens.revoked)
	}
}

// adminReset sends an admin's password reset for target through h, the path
// spelled as given.
func adminReset(h *users.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+path, bytes.NewReader([]byte(`{"password":"new-password"}`)))
	req.SetPathValue("id", path)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "99999999-9999-9999-9999-999999999999", Role: "superadmin"}))
	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)
	return rec
}

func localTarget(id string) *users.UserRow {
	u := makeUser(id, "target", "user")
	u.AuthMethod = users.AuthMethodLocal
	return u
}

// TestUpdateUser_Password_RevokesStoredID: Postgres matches an upper-case
// UUID, Redis keys don't — sessions are revoked under the stored id, the one
// the tokens carry, not the path's spelling.
func TestUpdateUser_Password_RevokesStoredID(t *testing.T) {
	stored := "aaaaaaaa-1111-1111-1111-111111111111"
	target := localTarget(stored)
	store := &mockStore{byID: target, updated: target}
	tokens := &fakeTokens{}
	rec := adminReset(users.NewHandler(store, tokens), strings.ToUpper(stored))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(tokens.revoked) != 2 {
		t.Fatalf("revoked %d times, want 2 (in the transaction and after it)", len(tokens.revoked))
	}
	for _, id := range tokens.revoked {
		if id != stored {
			t.Errorf("revoked under %q, want the stored id %q", id, stored)
		}
	}
}

// TestUpdateUser_Password_RevokeFails_NothingWritten: when the sessions can't
// be revoked the password is not changed either (503, store untouched).
func TestUpdateUser_Password_RevokeFails_NothingWritten(t *testing.T) {
	id := "bbbbbbbb-1111-1111-1111-111111111111"
	target := localTarget(id)
	store := &mockStore{byID: target, updated: target}
	rec := adminReset(users.NewHandler(store, &fakeTokens{err: errors.New("redis down")}), id)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body: %s", rec.Code, rec.Body.String())
	}
	if store.lastUpdate != nil {
		t.Error("password written although the sessions were not revoked")
	}
}

// TestUpdateUser_Password_ConcurrentChange_Conflict: the account changed
// between the check and the write → 409, nothing written, nothing revoked.
// Oracle: the write is guarded on the state the decision was made on.
func TestUpdateUser_Password_ConcurrentChange_Conflict(t *testing.T) {
	oldHash, err := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	const id = "cccccccc-1111-1111-1111-111111111111"
	read := localTarget(id)
	read.PasswordHash = string(oldHash)

	resetMeanwhile := *read
	resetMeanwhile.PasswordHash = "$2a$04$an-admin-reset-landed-first"
	promotedMeanwhile := *read
	promotedMeanwhile.Role = auth.RoleAdmin

	cases := []struct {
		name   string
		viewer auth.Claims
		body   string
		now    *users.UserRow
	}{
		// The user checked the old password, an admin reset landed first.
		{"self-change after an admin reset", auth.Claims{ID: id, Role: "user"}, `{"password":"new-password","currentPassword":"old-password"}`, &resetMeanwhile},
		// An admin may reset a user, but the target was promoted meanwhile.
		{"admin reset after a promotion", auth.Claims{ID: "99999999-9999-9999-9999-999999999999", Role: "admin"}, `{"password":"new-password"}`, &promotedMeanwhile},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{byID: read, updated: read, rowNow: tc.now}
			tokens := &fakeTokens{}
			h := users.NewHandler(store, tokens)
			req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader([]byte(tc.body)))
			req.SetPathValue("id", id)
			viewer := tc.viewer
			req = req.WithContext(auth.WithUser(req.Context(), &viewer))
			rec := httptest.NewRecorder()
			h.UpdateUser(rec, req)

			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body: %s", rec.Code, rec.Body.String())
			}
			if store.lastUpdate != nil || len(tokens.revoked) != 0 {
				t.Errorf("conflict still wrote (%v) or revoked (%v)", store.lastUpdate, tokens.revoked)
			}
		})
	}
}

// fakeFailures counts recorded credential failures.
type fakeFailures struct{ n int }

func (f *fakeFailures) RecordFailure(*http.Request) { f.n++ }

// TestUpdateUser_WrongCurrentPassword_CountsAsFailedLogin: a wrong current
// password counts toward the login failure budget; other refusals don't.
func TestUpdateUser_WrongCurrentPassword_CountsAsFailedLogin(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	const id = "eeeeeeee-1111-1111-1111-111111111111"
	target := localTarget(id)
	target.PasswordHash = string(hash)

	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"password":"new-password","currentPassword":"guess"}`, 1},
		{`{"password":"short","currentPassword":"guess"}`, 0},
		{`{"password":"new-password"}`, 0},
	} {
		failures := &fakeFailures{}
		h := users.NewHandler(&mockStore{byID: target, updated: target}, &fakeTokens{}, failures)
		req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader([]byte(tc.body)))
		req.SetPathValue("id", id)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: "user"}))
		h.UpdateUser(httptest.NewRecorder(), req)
		if failures.n != tc.want {
			t.Errorf("%s: recorded %d failures, want %d", tc.body, failures.n, tc.want)
		}
	}
}

// TestUpdateUser_DeletedMeanwhile_404: the user was read but is gone when the
// profile update runs → 404, no panic.
func TestUpdateUser_DeletedMeanwhile_404(t *testing.T) {
	id := "dddddddd-1111-1111-1111-111111111111"
	store := &mockStore{byID: makeUser(id, "alice", "user"), updated: nil}
	h := users.NewHandler(store, &fakeTokens{})

	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader([]byte(`{"firstName":"Alicia"}`)))
	req.SetPathValue("id", id)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: "user"}))
	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body: %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateUser_ProfileOfPrivilegedAccount: the admin panel's line holds on
// the profile route too — an admin edits a user's names, not a
// superadmin's; a superadmin may. Oracle: auth.CanManageAccount.
func TestUpdateUser_ProfileOfPrivilegedAccount(t *testing.T) {
	const targetID = "33333333-3333-3333-3333-333333333333"
	cases := []struct {
		viewerRole, targetRole string
		want                   int
	}{
		{"admin", "user", http.StatusOK},
		{"admin", "admin", http.StatusForbidden},
		{"admin", "superadmin", http.StatusForbidden},
		{"superadmin", "superadmin", http.StatusOK},
	}
	for _, tc := range cases {
		target := makeUser(targetID, "target", tc.targetRole)
		store := &mockStore{byID: target, updated: target}
		h := users.NewHandler(store, &fakeTokens{})
		req := httptest.NewRequest(http.MethodPatch, "/api/users/"+targetID, bytes.NewReader([]byte(`{"email":"new@x.de"}`)))
		req.SetPathValue("id", targetID)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "99999999-9999-9999-9999-999999999999", Role: tc.viewerRole}))
		rec := httptest.NewRecorder()
		h.UpdateUser(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s edits %s: %d, want %d", tc.viewerRole, tc.targetRole, rec.Code, tc.want)
		}
	}
}

// TestUpdateUser_ProfileOfOther_PromotedMeanwhile: an admin's edit of a user
// who a superadmin promotes between the check and the write matches nothing
// and answers 409. Oracle: the guarded write (role as read).
func TestUpdateUser_ProfileOfOther_PromotedMeanwhile(t *testing.T) {
	const targetID = "44444444-4444-4444-4444-444444444444"
	read := makeUser(targetID, "target", "user")
	promoted := makeUser(targetID, "target", "admin")
	store := &mockStore{byID: read, updated: read, rowNow: promoted}
	h := users.NewHandler(store, &fakeTokens{})
	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+targetID, bytes.NewReader([]byte(`{"email":"new@x.de"}`)))
	req.SetPathValue("id", targetID)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "99999999-9999-9999-9999-999999999999", Role: "admin"}))
	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)
	if rec.Code != http.StatusConflict || store.lastUpdate != nil {
		t.Fatalf("status %d, written %v; want 409 and nothing written", rec.Code, store.lastUpdate != nil)
	}
}

// TestUpdateUser_EmptyPatchOfOther: an empty body changes nothing and answers
// the current profile, as before the guarded write.
func TestUpdateUser_EmptyPatchOfOther(t *testing.T) {
	const targetID = "55555555-5555-5555-5555-555555555555"
	target := makeUser(targetID, "target", "user")
	store := &mockStore{byID: target, updated: target}
	h := users.NewHandler(store, &fakeTokens{})
	req := httptest.NewRequest(http.MethodPatch, "/api/users/"+targetID, bytes.NewReader([]byte(`{}`)))
	req.SetPathValue("id", targetID)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "99999999-9999-9999-9999-999999999999", Role: "admin"}))
	rec := httptest.NewRecorder()
	h.UpdateUser(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s, want 200", rec.Code, rec.Body)
	}
}

// Oracle: cmd/migrate resets a seed account's password (localauth.IsSystemAccount),
// so neither its owner nor an admin sets one here; an LDAP account with a seed
// name is an ordinary one and refused only as non-local.
func TestUpdateUser_Password_SystemAccount(t *testing.T) {
	const (
		selfID  = "11111111-1111-1111-1111-111111111111"
		otherID = "22222222-2222-2222-2222-222222222222"
	)
	hash, err := bcrypt.GenerateFromPassword([]byte("old-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, username, method string
		viewer                 auth.Claims
		want                   int
	}{
		{"own seed admin", "admin", "local", auth.Claims{ID: selfID, Role: "superadmin"}, http.StatusConflict},
		{"a superadmin on the seed service account", "ilias-lfassistant", "local", auth.Claims{ID: otherID, Role: "superadmin"}, http.StatusConflict},
		{"a legacy local Admin is no seed account", "Admin", "local", auth.Claims{ID: selfID, Role: "superadmin"}, http.StatusOK},
		{"ldap account named admin", "admin", "ldap", auth.Claims{ID: selfID, Role: "superadmin"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := makeUser(selfID, tc.username, "superadmin")
			target.AuthMethod = tc.method
			target.PasswordHash = string(hash)
			store := &mockStore{byID: target, updated: target}
			tokens := &fakeTokens{}
			h := users.NewHandler(store, tokens)
			body, _ := json.Marshal(map[string]any{"password": "new-password", "currentPassword": "old-password"})
			req := httptest.NewRequest(http.MethodPatch, "/api/users/"+selfID, bytes.NewReader(body))
			req.SetPathValue("id", selfID)
			viewer := tc.viewer
			req = req.WithContext(auth.WithUser(req.Context(), &viewer))
			rec := httptest.NewRecorder()
			h.UpdateUser(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusOK {
				return
			}
			if tc.want == http.StatusConflict && !strings.Contains(rec.Body.String(), `"code":"system_account"`) {
				t.Errorf("body = %s, want code system_account", rec.Body.String())
			}
			if store.lastUpdate != nil || len(tokens.revoked) != 0 {
				t.Error("refused change reached the store or revoked sessions")
			}
		})
	}
}

// Oracle: the status and what reaches the store. A user may resend their own
// address (any case) but it is never written; an admin's change is.
func TestUpdateUser_OwnEmailChangeNeedsConfirmation(t *testing.T) {
	id := "44444444-4444-4444-4444-444444444444"
	cases := []struct {
		name  string
		role  string
		email string
		want  int
		wrote bool
	}{
		{"user changes own address", "user", "other@example.com", http.StatusForbidden, false},
		{"user sends the same address", "user", "  ALICE@example.com ", http.StatusOK, false},
		{"admin changes own address", "admin", "other@example.com", http.StatusOK, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			existing := makeUser(id, "alice", c.role)
			store := &mockStore{byID: existing, updated: existing}
			h := users.NewHandler(store, &fakeTokens{})
			bodyBytes, _ := json.Marshal(map[string]string{"email": c.email})
			req := httptest.NewRequest(http.MethodPatch, "/api/users/"+id, bytes.NewReader(bodyBytes))
			req.SetPathValue("id", id)
			req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: id, Role: c.role}))
			rec := httptest.NewRecorder()
			h.UpdateUser(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status %d, want %d; body: %s", rec.Code, c.want, rec.Body.String())
			}
			wrote := store.lastUpdate != nil && store.lastUpdate.Email != nil
			if wrote != c.wrote {
				t.Fatalf("email written = %v, want %v", wrote, c.wrote)
			}
		})
	}
}

// TestUpdateUser_SelfPasswordLimit: a self password change passes the login
// limiters' check, decided on the parsed body and the stored row — trailing
// data after the JSON and an upper-case spelling of one's own id included.
// A name edit, or an admin setting someone else's password, does not.
func TestUpdateUser_SelfPasswordLimit(t *testing.T) {
	const self = "ffffffff-1111-1111-1111-111111111111"
	const other = "abababab-1111-1111-1111-111111111111"
	for _, tc := range []struct {
		name, path, body, role string
		target                 string
		want                   bool
	}{
		{"self password change", self, `{"password":"new-password","currentPassword":"guess"}`, "user", self, true},
		{"trailing data after the body", self, `{"password":"new-password","currentPassword":"guess"} x`, "user", self, true},
		{"own id in upper case", strings.ToUpper(self), `{"password":"new-password","currentPassword":"guess"}`, "admin", self, true},
		{"self name edit", self, `{"firstName":"Ann"}`, "user", self, false},
		{"admin sets another's password", other, `{"password":"new-password"}`, "admin", other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := localTarget(tc.target)
			h := users.NewHandler(&mockStore{byID: target, updated: target}, &fakeTokens{})
			limited := false
			h.SetSelfPasswordLimit(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					limited = true
					w.WriteHeader(http.StatusTooManyRequests)
				})
			})
			req := httptest.NewRequest(http.MethodPatch, "/api/users/"+tc.path, bytes.NewReader([]byte(tc.body)))
			req.SetPathValue("id", tc.path)
			req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: self, Role: tc.role}))
			rec := httptest.NewRecorder()
			h.UpdateUser(rec, req)
			if limited != tc.want {
				t.Fatalf("limiter consulted = %v, want %v (status %d)", limited, tc.want, rec.Code)
			}
			if tc.want && rec.Code != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429 from the limiter", rec.Code)
			}
		})
	}
}
