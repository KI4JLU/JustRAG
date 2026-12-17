package kbaccess_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
)

var _ kbaccess.KBStore = (*mockStore)(nil)

const (
	kbID   = "kb-1"
	userID = "user-1"
)

// mockStore implements KBStore for tests. It hands back a single fixed KB and
// a single fixed kb_members role regardless of the ids passed in — enough for
// the resolution-ladder matrix below, where each row builds its own store.
type mockStore struct {
	kb   *kbaccess.KnowledgeBase
	role string
	// selfJoined: the role row is a self-join (kb_members.joined_public).
	selfJoined bool
}

func (m *mockStore) GetKBByID(context.Context, string) (*kbaccess.KnowledgeBase, error) {
	return m.kb, nil
}

func (m *mockStore) GetKBRole(context.Context, string, string) (string, error) {
	return m.role, nil
}

func (m *mockStore) IsSelfJoined(context.Context, string, string) (bool, error) {
	return m.selfJoined && m.role != "", nil
}

// claimsCtx injects auth.Claims into a context via auth.WithUser.
func claimsCtx(parent context.Context, c auth.Claims) context.Context {
	return auth.WithUser(parent, &c)
}

// okHandler is a trivial handler that writes 200.
var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
})

// ---------- TestEffectiveRole: the resolution-ladder matrix ----------

// TestEffectiveRole deckt das Kreuzprodukt der fuenf Aufloesungsregeln ab.
// Diese Tabelle ist die Sicherheitsgrenze des Features — jede neue Regel
// braucht hier Zeilen.
func TestEffectiveRole(t *testing.T) {
	tests := []struct {
		name        string
		sysRole     string // auth-Rolle des Requests
		memberRole  string // Zeile in kb_members, "" = keine
		isGlobal    bool
		isPublished bool
		shared      bool // KnowledgeBase.Shared (kbaccess.SharedSQL)
		required    string
		wantStatus  int
		wantRole    string
	}{
		{"superadmin_on_foreign_private", "superadmin", "", false, false, false, "owner", 200, "owner"},
		{"owner_row", "user", "owner", false, false, false, "owner", 200, "owner"},
		{"admin_row_denied_owner_gate", "user", "admin", false, false, false, "owner", 403, ""},
		{"admin_row_passes_admin_gate", "user", "admin", false, false, false, "admin", 200, "admin"},
		{"edit_row_denied_admin_gate", "user", "edit", false, false, false, "admin", 403, ""},
		{"edit_row_passes_edit_gate", "user", "edit", false, false, false, "edit", 200, "edit"},
		{"view_row_denied_edit_gate", "user", "view", false, false, false, "edit", 403, ""},
		{"stranger_private", "user", "", false, false, false, "view", 403, ""},
		{"sysadmin_on_public", "admin", "", true, true, false, "admin", 200, "admin"},
		{"sysadmin_on_unpublished_public", "admin", "", true, false, false, "admin", 200, "admin"},
		{"user_on_published_public", "user", "", true, true, false, "view", 200, "view"},
		{"user_on_published_public_denied_edit", "user", "", true, true, false, "edit", 403, ""},
		{"user_on_unpublished_public", "user", "", true, false, false, "view", 403, ""},
		{"member_row_beats_public_implicit", "user", "edit", true, true, false, "edit", 200, "edit"},
		{"apiuser_on_published_public", "api-user", "", true, true, false, "view", 200, "view"},
		// A shared private KB: a system admin reaches it as admin, as on a
		// public KB; nobody else gains anything from the sharing.
		{"sysadmin_on_shared_passes_admin_gate", "admin", "", false, false, true, "admin", 200, "admin"},
		{"sysadmin_on_shared_denied_owner_gate", "admin", "", false, false, true, "owner", 403, ""},
		{"sysadmin_view_row_on_shared_not_demoted", "admin", "view", false, false, true, "admin", 200, "admin"},
		{"sysadmin_owner_row_on_shared", "admin", "owner", false, false, true, "owner", 200, "owner"},
		{"sysadmin_on_unshared_private", "admin", "", false, false, false, "view", 403, ""},
		{"user_on_shared_without_row", "user", "", false, false, true, "view", 403, ""},
		{"apiuser_on_shared_without_row", "api-user", "", false, false, true, "view", 403, ""},
		{"superadmin_on_shared", "superadmin", "", false, false, true, "owner", 200, "owner"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &mockStore{
				kb: &kbaccess.KnowledgeBase{
					ID: kbID, IsGlobal: tt.isGlobal, IsPublished: tt.isPublished, Shared: tt.shared,
				},
				role: tt.memberRole,
			}
			mw := kbaccess.NewMiddleware(store)

			var gotRole string
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				gotRole = kbaccess.AccessFromContext(r.Context()).Role
			})

			req := httptest.NewRequest(http.MethodGet, "/api/kb/"+kbID, nil)
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: tt.sysRole}))

			rr := httptest.NewRecorder()
			mw.RequireKBRole(tt.required)(next).ServeHTTP(rr, req)

			if rr.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, tt.wantStatus, rr.Body)
			}
			if gotRole != tt.wantRole {
				t.Errorf("effective role = %q, want %q", gotRole, tt.wantRole)
			}
		})
	}
}

// ---------- RequireKBRole: auth / not-found edge cases not covered by the matrix ----------

func TestRequireKBRole_NoAuth401(t *testing.T) {
	store := &mockStore{kb: &kbaccess.KnowledgeBase{ID: kbID}, role: ""}
	mw := kbaccess.NewMiddleware(store)
	handler := mw.RequireKBRole(kbaccess.RoleView)(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID, nil)
	req.SetPathValue("id", kbID)
	// No claims in context — simulates missing/invalid auth.

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rec.Code)
	}
}

func TestRequireKBRole_KBNotFound404(t *testing.T) {
	store := &mockStore{kb: nil, role: ""}
	mw := kbaccess.NewMiddleware(store)
	handler := mw.RequireKBRole(kbaccess.RoleView)(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/nonexistent", nil)
	req.SetPathValue("id", "nonexistent")
	req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: "user"}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// RequireOperableKB: a system admin on a global or shared KB, whatever their
// KB role (none here), or on their own; somebody else's private KB nobody
// shares stays closed, superadmin included; nobody else passes; a missing KB
// is a 404.
func TestRequireOperableKB(t *testing.T) {
	var got *kbaccess.KBAccessResult
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = kbaccess.AccessFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	cases := []struct {
		name    string
		kb      *kbaccess.KnowledgeBase
		sysRole string
		kbRole  string
		want    int
	}{
		{"admin+global", &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true}, auth.RoleAdmin, "", http.StatusOK},
		{"admin+shared", &kbaccess.KnowledgeBase{ID: kbID, Shared: true}, auth.RoleAdmin, "", http.StatusOK},
		{"superadmin+shared", &kbaccess.KnowledgeBase{ID: kbID, Shared: true}, auth.RoleSuperAdmin, "", http.StatusOK},
		{"admin+own-unshared", &kbaccess.KnowledgeBase{ID: kbID}, auth.RoleAdmin, kbaccess.RoleOwner, http.StatusOK},
		{"superadmin+own-unshared", &kbaccess.KnowledgeBase{ID: kbID}, auth.RoleSuperAdmin, kbaccess.RoleOwner, http.StatusOK},
		{"admin+unshared", &kbaccess.KnowledgeBase{ID: kbID}, auth.RoleAdmin, "", http.StatusForbidden},
		{"superadmin+unshared", &kbaccess.KnowledgeBase{ID: kbID}, auth.RoleSuperAdmin, "", http.StatusForbidden},
		{"api-user+shared", &kbaccess.KnowledgeBase{ID: kbID, Shared: true}, auth.RoleAPIUser, "", http.StatusForbidden},
		{"api-user+own-unshared", &kbaccess.KnowledgeBase{ID: kbID}, auth.RoleAPIUser, kbaccess.RoleOwner, http.StatusForbidden},
		{"user+global", &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true}, auth.RoleUser, "", http.StatusForbidden},
		{"admin+missing", nil, auth.RoleAdmin, "", http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got = nil
			req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID, nil)
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: c.sysRole}))
			rec := httptest.NewRecorder()
			kbaccess.NewMiddleware(&mockStore{kb: c.kb, role: c.kbRole}).RequireOperableKB()(next).ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("code %d, want %d", rec.Code, c.want)
			}
			if c.want == http.StatusOK && (got == nil || got.KB.ID != kbID) {
				t.Fatalf("access not stored: %+v", got)
			}
		})
	}
}

// ---------- RequireAnalyticsAccess tests ----------

func TestRequireAnalyticsAccess_NonGlobalKB403(t *testing.T) {
	store := &mockStore{kb: &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: false}, role: ""}
	mw := kbaccess.NewMiddleware(store)
	handler := mw.RequireAnalyticsAccess(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID+"/analytics", nil)
	req.SetPathValue("id", kbID)
	req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: "admin-1", Role: "admin"}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for non-global KB analytics, got %d", rec.Code)
	}
}

func TestRequireAnalyticsAccess_GlobalKBAdminGets200(t *testing.T) {
	store := &mockStore{kb: &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true}, role: ""}
	mw := kbaccess.NewMiddleware(store)

	var captured *kbaccess.KBAccessResult
	capHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = kbaccess.AccessFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	handler := mw.RequireAnalyticsAccess(capHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID+"/analytics", nil)
	req.SetPathValue("id", kbID)
	req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: "admin-1", Role: "admin"}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 for admin accessing global KB analytics, got %d", rec.Code)
	}
	if captured == nil {
		t.Fatal("expected KBAccessResult in context")
	}
	if captured.Role != kbaccess.RoleAdmin {
		t.Errorf("expected Role = %q, got %q", kbaccess.RoleAdmin, captured.Role)
	}
}

func TestRequireAnalyticsAccess_GlobalKBRegularUser403(t *testing.T) {
	store := &mockStore{kb: &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true}, role: ""}
	mw := kbaccess.NewMiddleware(store)
	handler := mw.RequireAnalyticsAccess(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID+"/analytics", nil)
	req.SetPathValue("id", kbID)
	req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: "user"}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for regular user accessing analytics, got %d", rec.Code)
	}
}

func TestRequireAnalyticsAccess_NoAuth401(t *testing.T) {
	store := &mockStore{kb: &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true}, role: ""}
	mw := kbaccess.NewMiddleware(store)
	handler := mw.RequireAnalyticsAccess(okHandler)

	req := httptest.NewRequest(http.MethodGet, "/kb/"+kbID+"/analytics", nil)
	req.SetPathValue("id", kbID)
	// No claims.

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for missing auth, got %d", rec.Code)
	}
}

// ---------- AccessFromContext test ----------

func TestAccessFromContext_NilWhenMissing(t *testing.T) {
	ctx := context.Background()
	result := kbaccess.AccessFromContext(ctx)
	if result != nil {
		t.Error("expected nil when no access result in context")
	}
}

// TestRequireKBUseNeedsMembership: using a published public KB takes a
// membership (Atlas#145), whatever the system role. Oracle: RequireKBUse's
// doc — the implicit public view and a system admin's rung read (and the
// rung manages: RequireKBRole(admin)) but do not use; members use, a
// self-joined system admin too; a refusal carries JoinRequiredCode. Read and
// manage routes stay open without a membership.
func TestRequireKBUseNeedsMembership(t *testing.T) {
	cases := []struct {
		name     string
		sysRole  string
		member   string
		gate     string
		want     int
		wantCode bool
	}{
		{"non-member user may not use", auth.RoleUser, "", "use", http.StatusForbidden, true},
		{"non-member user may read", auth.RoleUser, "", "view", http.StatusOK, false},
		{"view member uses", auth.RoleUser, kbaccess.RoleView, "use", http.StatusOK, false},
		{"non-member system admin may not use", auth.RoleAdmin, "", "use", http.StatusForbidden, true},
		{"non-member superadmin may not use", auth.RoleSuperAdmin, "", "use", http.StatusForbidden, true},
		{"non-member system admin manages", auth.RoleAdmin, "", "admin", http.StatusOK, false},
		{"joined system admin uses", auth.RoleAdmin, kbaccess.RoleView, "use", http.StatusOK, false},
		{"joined system admin still manages", auth.RoleAdmin, kbaccess.RoleView, "admin", http.StatusOK, false},
		{"joined superadmin uses", auth.RoleSuperAdmin, kbaccess.RoleView, "use", http.StatusOK, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := kbaccess.NewMiddleware(&mockStore{
				kb:   &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true, IsPublished: true},
				role: c.member,
			})
			h := mw.RequireKBRole(kbaccess.RoleView)(okHandler)
			switch c.gate {
			case "use":
				h = mw.RequireKBUse()(okHandler)
			case "admin":
				h = mw.RequireKBRole(kbaccess.RoleAdmin)(okHandler)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/kb/"+kbID+"/chat", nil)
			if c.gate == "view" {
				req.Method = http.MethodGet
			}
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: c.sysRole}))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != c.want {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, c.want, rr.Body)
			}
			if got := strings.Contains(rr.Body.String(), kbaccess.JoinRequiredCode); got != c.wantCode {
				t.Errorf("body %s: join code present = %v, want %v", rr.Body, got, c.wantCode)
			}
		})
	}
}

// TestRequireKBUseStagedSelfJoin: while a public KB is staged, a self-joined
// reader keeps reading it but may not use it. Oracle: kbaccess.StagedReadOnly's
// doc — only a self-joined view row on a staged public KB is refused, with
// NotPublishedReadOnlyCode; explicit viewers, higher roles, system admins
// and a published KB are not.
func TestRequireKBUseStagedSelfJoin(t *testing.T) {
	cases := []struct {
		name       string
		sysRole    string
		member     string
		selfJoined bool
		published  bool
		gate       string
		want       int
		wantCode   bool
	}{
		{"self-joined reader may not use", auth.RoleUser, kbaccess.RoleView, true, false, "use", http.StatusForbidden, true},
		{"self-joined reader still reads", auth.RoleUser, kbaccess.RoleView, true, false, "view", http.StatusOK, false},
		{"explicit viewer uses", auth.RoleUser, kbaccess.RoleView, false, false, "use", http.StatusOK, false},
		{"KB admin uses", auth.RoleUser, kbaccess.RoleAdmin, false, false, "use", http.StatusOK, false},
		{"system admin uses", auth.RoleAdmin, "", false, false, "use", http.StatusOK, false},
		{"self-joined reader promoted to system admin uses", auth.RoleAdmin, kbaccess.RoleView, true, false, "use", http.StatusOK, false},
		{"self-joined reader promoted to superadmin uses", auth.RoleSuperAdmin, kbaccess.RoleView, true, false, "use", http.StatusOK, false},
		{"self-joined reader of a published KB uses", auth.RoleUser, kbaccess.RoleView, true, true, "use", http.StatusOK, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := kbaccess.NewMiddleware(&mockStore{
				kb:         &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true, IsPublished: c.published},
				role:       c.member,
				selfJoined: c.selfJoined,
			})
			h := mw.RequireKBRole(kbaccess.RoleView)(okHandler)
			method := http.MethodGet
			if c.gate == "use" {
				h, method = mw.RequireKBUse()(okHandler), http.MethodPost
			}
			req := httptest.NewRequest(method, "/api/kb/"+kbID+"/chat", nil)
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: c.sysRole}))
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != c.want {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, c.want, rr.Body)
			}
			if got := strings.Contains(rr.Body.String(), kbaccess.NotPublishedReadOnlyCode); got != c.wantCode {
				t.Errorf("body %s: read-only code present = %v, want %v", rr.Body, got, c.wantCode)
			}
		})
	}
}

// TestMayUseAgreesWithRequireKBUse: MayUse is the use gate for a KB a
// request did not name (the chat router's pick). Oracle: RequireKBUse
// itself — over every system role, member role, self-join, visibility and
// publication, MayUse is true exactly when the gate serves the request.
func TestMayUseAgreesWithRequireKBUse(t *testing.T) {
	for _, sysRole := range []string{auth.RoleUser, auth.RoleAdmin, auth.RoleSuperAdmin} {
		for _, member := range []string{"", kbaccess.RoleView, kbaccess.RoleEdit, kbaccess.RoleAdmin, kbaccess.RoleOwner} {
			for _, selfJoined := range []bool{false, true} {
				for _, global := range []bool{false, true} {
					for _, published := range []bool{false, true} {
						store := &mockStore{
							kb:         &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: global, IsPublished: published},
							role:       member,
							selfJoined: selfJoined,
						}
						req := httptest.NewRequest(http.MethodPost, "/api/kb/"+kbID+"/chat", nil)
						req.SetPathValue("id", kbID)
						req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: sysRole}))
						rr := httptest.NewRecorder()
						kbaccess.NewMiddleware(store).RequireKBUse()(okHandler).ServeHTTP(rr, req)
						got, err := kbaccess.MayUse(context.Background(), store, store.kb, sysRole, member, userID)
						if err != nil {
							t.Fatal(err)
						}
						if want := rr.Code == http.StatusOK; got != want {
							t.Errorf("sys %s member %q selfJoined %v global %v published %v: MayUse = %v, gate status %d",
								sysRole, member, selfJoined, global, published, got, rr.Code)
						}
					}
				}
			}
		}
	}
}

// TestRequireKBAgentUse: the agent surfaces (/api/v1 chat and research, MCP)
// need no membership of a published public KB, but refuse a self-joined
// reader of a staged one. Oracle: RequireKBAgentUse's doc — RequireKBRole
// (view) plus StagedReadOnly's refusal with NotPublishedReadOnlyCode, never
// JoinRequiredCode.
func TestRequireKBAgentUse(t *testing.T) {
	cases := []struct {
		name       string
		sysRole    string
		member     string
		selfJoined bool
		global     bool
		published  bool
		want       int
		wantCode   string
	}{
		{"public view without a row", auth.RoleUser, "", false, true, true, http.StatusOK, ""},
		{"system admin without a row", auth.RoleAdmin, "", false, true, true, http.StatusOK, ""},
		{"self-joined reader of a published KB", auth.RoleUser, kbaccess.RoleView, true, true, true, http.StatusOK, ""},
		{"self-joined reader of a staged KB", auth.RoleUser, kbaccess.RoleView, true, true, false, http.StatusForbidden, kbaccess.NotPublishedReadOnlyCode},
		{"explicit viewer of a staged KB", auth.RoleUser, kbaccess.RoleView, false, true, false, http.StatusOK, ""},
		{"stranger on a staged KB", auth.RoleUser, "", false, true, false, http.StatusForbidden, ""},
		{"stranger on a private KB", auth.RoleUser, "", false, false, true, http.StatusForbidden, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := kbaccess.NewMiddleware(&mockStore{
				kb:         &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: c.global, IsPublished: c.published},
				role:       c.member,
				selfJoined: c.selfJoined,
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/kb/"+kbID+"/chat", nil)
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: c.sysRole}))
			rr := httptest.NewRecorder()
			mw.RequireKBAgentUse()(okHandler).ServeHTTP(rr, req)
			if rr.Code != c.want {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, c.want, rr.Body)
			}
			if strings.Contains(rr.Body.String(), kbaccess.JoinRequiredCode) {
				t.Errorf("body %s carries the join code", rr.Body)
			}
			if c.wantCode != "" && !strings.Contains(rr.Body.String(), c.wantCode) {
				t.Errorf("body %s: want code %s", rr.Body, c.wantCode)
			}
		})
	}
}

// TestRequireKBUsePreviewNeedsJoin: previewing a role is no membership.
// Oracle: RequireKBUse's doc — a system admin or superadmin who reaches a
// published public KB through their rung gets JoinRequiredCode in a preview
// as without one; a KB admin (a row) previews as before.
func TestRequireKBUsePreviewNeedsJoin(t *testing.T) {
	cases := []struct {
		name     string
		sysRole  string
		member   string
		want     int
		wantCode bool
	}{
		{"system admin without a row", auth.RoleAdmin, "", http.StatusForbidden, true},
		{"superadmin without a row", auth.RoleSuperAdmin, "", http.StatusForbidden, true},
		{"KB admin", auth.RoleUser, kbaccess.RoleAdmin, http.StatusOK, false},
		{"system admin with a view row", auth.RoleAdmin, kbaccess.RoleView, http.StatusOK, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mw := kbaccess.NewMiddleware(&mockStore{
				kb:   &kbaccess.KnowledgeBase{ID: kbID, IsGlobal: true, IsPublished: true},
				role: c.member,
			})
			req := httptest.NewRequest(http.MethodPost, "/api/kb/"+kbID+"/chat", nil)
			req.Header.Set(kbaccess.PreviewRoleHeader, kbaccess.RoleView)
			req.SetPathValue("id", kbID)
			req = req.WithContext(claimsCtx(req.Context(), auth.Claims{ID: userID, Role: c.sysRole}))
			rr := httptest.NewRecorder()
			mw.RequireKBUse()(okHandler).ServeHTTP(rr, req)
			if rr.Code != c.want {
				t.Fatalf("status = %d, want %d (body %s)", rr.Code, c.want, rr.Body)
			}
			if got := strings.Contains(rr.Body.String(), kbaccess.JoinRequiredCode); got != c.wantCode {
				t.Errorf("body %s: join code present = %v, want %v", rr.Body, got, c.wantCode)
			}
		})
	}
}
