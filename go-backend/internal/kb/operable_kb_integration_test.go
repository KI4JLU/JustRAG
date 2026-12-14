//go:build integration

package kb_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/adminkboverview"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// Oracle: the definition of „shared" (developer ruling 2026-11-05) — a
// private KB is shared once somebody besides its owner is a member, and a
// system admin may operate its RAG settings only then (or on a global KB, or
// their own).
// Both readers of kbaccess.SharedSQL — the access lookup and the admin KB
// overview, which offers „RAG-Settings" — agree at every step.
func TestSharedKBIsOperable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	kbID := insertBehaviorKB(t, pool, nil)
	owner := insertUser(t, pool, "it-operable-owner")
	member := insertUser(t, pool, "it-operable-member")
	addMember := func(userID, role string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, $3)`, kbID, userID, role); err != nil {
			t.Fatalf("add %s: %v", role, err)
		}
	}
	check := func(step string, want bool) {
		t.Helper()
		kb, err := kbaccess.NewStore(pool).GetKBByID(ctx, kbID)
		if err != nil || kb == nil {
			t.Fatalf("%s: load: %v", step, err)
		}
		if kb.Shared != want || kbaccess.SystemAdminMayOperate(kb, "") != want {
			t.Fatalf("%s: shared %v, operable %v, want %v", step, kb.Shared, kbaccess.SystemAdminMayOperate(kb, ""), want)
		}
		if !kbaccess.SystemAdminMayOperate(kb, kbaccess.RoleOwner) {
			t.Fatalf("%s: not operable by its owner", step)
		}
		rows, err := adminkboverview.NewStore(pool).ListKBs(ctx)
		if err != nil {
			t.Fatalf("%s: overview: %v", step, err)
		}
		for _, r := range rows {
			if r.ID == kbID {
				if r.Shared != want {
					t.Fatalf("%s: overview shared %v, want %v", step, r.Shared, want)
				}
				return
			}
		}
		t.Fatalf("%s: KB missing from the overview", step)
	}

	check("no members", false)
	addMember(owner, kbaccess.RoleOwner)
	check("owner only", false)
	addMember(member, kbaccess.RoleView)
	check("owner and a viewer", true)

	if _, err := pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1 AND role <> 'owner'`, kbID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE knowledge_bases SET visibility = 'public' WHERE id = $1`, kbID); err != nil {
		t.Fatal(err)
	}
	kb, err := kbaccess.NewStore(pool).GetKBByID(ctx, kbID)
	if err != nil || kb.Shared || !kbaccess.SystemAdminMayOperate(kb, "") {
		t.Fatalf("global, owner only: shared %v, operable %v (%v)", kb.Shared, kbaccess.SystemAdminMayOperate(kb, ""), err)
	}
}

// Oracle: kbaccess.ActiveMemberSQL — an expired review grant is no
// membership, even before the sweep deletes its row. A private topic whose
// only other member is an expired reviewer is therefore not shared, and
// RequireOperableKB (kbAdvancedChain: settings, workflows, evals) admits a
// system admin who is not its owner only while the grant is active; the
// owner, a system admin here, passes throughout.
func TestExpiredReviewGrantDoesNotShare(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	kbID := insertBehaviorKB(t, pool, nil)
	owner := insertUser(t, pool, "it-operable-rv-owner")
	reviewer := insertUser(t, pool, "it-operable-rv-reviewer")
	sysAdmin := insertUser(t, pool, "it-operable-rv-admin")
	if _, err := pool.Exec(ctx, `UPDATE users SET role = 'admin' WHERE id = ANY($1::uuid[])`, []string{owner, sysAdmin}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner')`, kbID, owner); err != nil {
		t.Fatal(err)
	}
	var proposalID, reviewID string
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_proposals (kb_id, proposed_by, status)
		VALUES ($1, $2, 'review_requested') RETURNING id::text`, kbID, owner).Scan(&proposalID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
		VALUES ($1, $2, now() + interval '1 day', true) RETURNING id::text`, proposalID, reviewer).Scan(&reviewID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
		VALUES ($1, $2, 'view', $3, now() + interval '1 day')`, kbID, reviewer, reviewID); err != nil {
		t.Fatal(err)
	}

	mw := kbaccess.NewMiddleware(kbaccess.NewStore(pool))
	serve := func(userID string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/kb/"+kbID+"/settings", nil)
		req.SetPathValue("id", kbID)
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: userID, Role: auth.RoleAdmin}))
		rec := httptest.NewRecorder()
		mw.RequireOperableKB()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})).ServeHTTP(rec, req)
		return rec.Code
	}
	check := func(step string, wantShared bool, wantAdmin int) {
		t.Helper()
		kb, err := kbaccess.NewStore(pool).GetKBByID(ctx, kbID)
		if err != nil || kb == nil {
			t.Fatalf("%s: load: %v", step, err)
		}
		if kb.Shared != wantShared {
			t.Fatalf("%s: shared %v, want %v", step, kb.Shared, wantShared)
		}
		rows, err := adminkboverview.NewStore(pool).ListKBs(ctx)
		if err != nil {
			t.Fatalf("%s: overview: %v", step, err)
		}
		for _, r := range rows {
			if r.ID == kbID && r.Shared != wantShared {
				t.Fatalf("%s: overview shared %v, want %v", step, r.Shared, wantShared)
			}
		}
		if got := serve(owner); got != http.StatusOK {
			t.Fatalf("%s: owner got %d, want 200", step, got)
		}
		if got := serve(sysAdmin); got != wantAdmin {
			t.Fatalf("%s: system admin got %d, want %d", step, got, wantAdmin)
		}
	}

	check("active review grant", true, http.StatusOK)
	if _, err := pool.Exec(ctx, `UPDATE kb_members SET expires_at = now() - interval '1 minute' WHERE review_id = $1`, reviewID); err != nil {
		t.Fatal(err)
	}
	check("expired review grant, not yet swept", false, http.StatusForbidden)
}
