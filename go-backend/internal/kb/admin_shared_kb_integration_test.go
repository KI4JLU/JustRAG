//go:build integration

package kb_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kb"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// Oracle: the ladder documented on kbaccess.EffectiveRole — a system admin
// holds the admin rung on a shared KB (somebody besides the owner is a
// member, kbaccess.SharedSQL) and nothing on somebody else's private KB
// nobody shares — and the rule beside it that the rungs make nobody a
// participant: the caller's own KB lists select by membership. So a system
// admin without a row on a shared KB passes the view and admin route gates
// and reads GET /api/kb/{id} as admin (origin systemAdmin), yet the KB is in
// none of their lists, exactly like a superadmin, who is owner everywhere.
func TestSystemAdminReachesSharedKBWithoutListingIt(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	owner := insertUser(t, pool, "it-adm-shared-owner")
	viewer := insertUser(t, pool, "it-adm-shared-viewer")
	sysAdmin := insertUser(t, pool, "it-adm-shared-admin")
	superAdmin := insertUser(t, pool, "it-adm-shared-super")
	stranger := insertUser(t, pool, "it-adm-shared-user")
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'admin' WHERE id = $1`, sysAdmin); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'superadmin' WHERE id = $1`, superAdmin); err != nil {
		t.Fatal(err)
	}
	shared := insertBehaviorKB(t, pool, nil)
	unshared := insertBehaviorKB(t, pool, nil)
	for _, m := range []struct{ kb, user, role string }{
		{shared, owner, kbaccess.RoleOwner},
		{shared, viewer, kbaccess.RoleView},
		{unshared, owner, kbaccess.RoleOwner},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, $3)`,
			m.kb, m.user, m.role); err != nil {
			t.Fatalf("add %s: %v", m.role, err)
		}
	}

	store := kb.NewStore(pool)
	h := kb.NewHandler(store)
	mw := kbaccess.NewMiddleware(kbaccess.NewStore(pool))
	claims := func(r *http.Request, userID, sysRole string) *http.Request {
		return r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: userID, Role: sysRole}))
	}

	// --- the lists: membership only, for the system admin and the superadmin ---
	for _, c := range []struct{ label, userID, sysRole string }{
		{"system admin", sysAdmin, auth.RoleAdmin},
		{"superadmin", superAdmin, auth.RoleSuperAdmin},
	} {
		lists := map[string]func() ([]kb.KBRow, error){
			"ListKnowledgeBasesWithUserFilters (GET /api/kb)": func() ([]kb.KBRow, error) {
				return store.ListKnowledgeBasesWithUserFilters(ctx, c.userID, 1000, 0)
			},
			"ListKnowledgeBases (models)": func() ([]kb.KBRow, error) {
				return store.ListKnowledgeBases(ctx, c.userID, 1000, 0)
			},
			"ListMemberKnowledgeBases (chat router)": func() ([]kb.KBRow, error) {
				return store.ListMemberKnowledgeBases(ctx, c.userID, 1000, 0)
			},
			"ListDiscoverableKnowledgeBases (/api/v1/kb)": func() ([]kb.KBRow, error) {
				return store.ListDiscoverableKnowledgeBases(ctx, c.userID, 1000, 0)
			},
			"ListGlobalKnowledgeBasesWithUserFilters (GET /api/kb/global)": func() ([]kb.KBRow, error) {
				return store.ListGlobalKnowledgeBasesWithUserFilters(ctx, c.userID, true)
			},
		}
		for name, list := range lists {
			rows, err := list()
			if err != nil {
				t.Fatalf("%s %s: %v", c.label, name, err)
			}
			for _, id := range []string{shared, unshared} {
				if findRow(rows, id) != nil {
					t.Errorf("%s %s lists %s, which they are no member of", c.label, name, id)
				}
			}
		}

		req := claims(httptest.NewRequest(http.MethodGet, "/api/kb?limit=1000", nil), c.userID, c.sysRole)
		rec := httptest.NewRecorder()
		h.ListKnowledgeBases(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET /api/kb: %d %s", c.label, rec.Code, rec.Body)
		}
		var listed []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
			t.Fatalf("%s GET /api/kb: decode: %v (%s)", c.label, err, rec.Body)
		}
		for _, k := range listed {
			if k.ID == shared || k.ID == unshared {
				t.Errorf("%s GET /api/kb lists %s", c.label, k.ID)
			}
		}
	}

	// --- the gates: GET /api/kb/{id} (kbViewChain) and an admin route ---
	serve := func(kbID, userID, sysRole, required string, next http.Handler) *httptest.ResponseRecorder {
		req := claims(httptest.NewRequest(http.MethodGet, "/api/kb/"+kbID, nil), userID, sysRole)
		req.SetPathValue("id", kbID)
		rec := httptest.NewRecorder()
		mw.RequireKBRole(required)(next).ServeHTTP(rec, req)
		return rec
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	rec := serve(shared, sysAdmin, auth.RoleAdmin, kbaccess.RoleView, http.HandlerFunc(h.GetKnowledgeBase))
	if rec.Code != http.StatusOK {
		t.Fatalf("system admin GET /api/kb/{shared}: %d %s", rec.Code, rec.Body)
	}
	var detail struct {
		ID            string                 `json:"id"`
		EffectiveRole string                 `json:"effectiveRole"`
		RoleOrigin    string                 `json:"roleOrigin"`
		Capabilities  *kbaccess.Capabilities `json:"capabilities"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.ID != shared || detail.EffectiveRole != kbaccess.RoleAdmin || detail.RoleOrigin != kbaccess.OriginSystemAdmin ||
		detail.Capabilities == nil || !detail.Capabilities.ManageSources {
		t.Errorf("system admin detail = %+v, want role admin from systemAdmin with every capability", detail)
	}

	for _, c := range []struct {
		label, kbID, userID, sysRole string
		want                         int
	}{
		{"system admin, shared", shared, sysAdmin, auth.RoleAdmin, http.StatusOK},
		{"system admin, unshared", unshared, sysAdmin, auth.RoleAdmin, http.StatusForbidden},
		{"user without a row, shared", shared, stranger, auth.RoleUser, http.StatusForbidden},
		{"viewer, shared", shared, viewer, auth.RoleUser, http.StatusForbidden},
		{"superadmin, unshared", unshared, superAdmin, auth.RoleSuperAdmin, http.StatusOK},
	} {
		if got := serve(c.kbID, c.userID, c.sysRole, kbaccess.RoleAdmin, ok).Code; got != c.want {
			t.Errorf("%s: admin gate %d, want %d", c.label, got, c.want)
		}
	}
	if got := serve(unshared, sysAdmin, auth.RoleAdmin, kbaccess.RoleView, ok).Code; got != http.StatusForbidden {
		t.Errorf("system admin, unshared: view gate %d, want 403", got)
	}

	// Once the viewer leaves, the KB is no longer shared and the rung is gone.
	if _, err := pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1 AND user_id = $2`, shared, viewer); err != nil {
		t.Fatal(err)
	}
	if got := serve(shared, sysAdmin, auth.RoleAdmin, kbaccess.RoleView, ok).Code; got != http.StatusForbidden {
		t.Errorf("system admin, no longer shared: view gate %d, want 403", got)
	}
}
