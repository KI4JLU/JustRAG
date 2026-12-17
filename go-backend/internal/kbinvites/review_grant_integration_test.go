//go:build integration

package kbinvites_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbinvites"
)

// seedReviewGrant gives userID an expert review's temporary view access on
// kbID (a proposal, a review and the kb_members row carrying its id), with
// the deadline the given SQL interval from now.
func seedReviewGrant(t *testing.T, kbID, ownerID, userID, due string) {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	var proposal, review string
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_proposals (kb_id, proposed_by, status)
		VALUES ($1::uuid, $2::uuid, 'review_requested') RETURNING id::text`, kbID, ownerID).Scan(&proposal); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
		VALUES ($1::uuid, $2::uuid, now() + $3::interval, true) RETURNING id::text`, proposal, userID, due).Scan(&review); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
		VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + $4::interval)`, kbID, userID, review, due)
}

func serveInvite(h *kbinvites.Handler, method, token, userID string) *httptest.ResponseRecorder {
	path := "/api/invites/" + token
	if method == http.MethodPost {
		path += "/redeem"
	}
	req := httptest.NewRequest(method, path, nil)
	req.SetPathValue("token", token)
	req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: userID, Role: "user"}))
	rec := httptest.NewRecorder()
	if method == http.MethodPost {
		h.Redeem(rec, req)
	} else {
		h.Preview(rec, req)
	}
	return rec
}

// Oracle: kb-access.md — an expert review's view access is temporary and no
// membership: a link still invites the reviewer, and redeeming it is a
// permanent grant (role of the link, review_id and expires_at cleared).
func TestRedeemMakesAReviewGrantPermanent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbinvites.NewStore(pool)
	h := kbinvites.NewHandler(store, nil)
	owner := insertUser(t, pool, "rv-owner")
	reviewer := insertUser(t, pool, "rv-reviewer")
	kbID := insertKB(t, pool, owner, false, false)
	seedReviewGrant(t, kbID, owner, reviewer, "1 day")
	tok, _ := kbinvites.NewToken()
	if _, err := store.Create(ctx, kbID, tok, "edit", nil, owner); err != nil {
		t.Fatal(err)
	}

	var preview struct{ Status, Role string }
	if rec := serveInvite(h, http.MethodGet, tok, reviewer); rec.Code != http.StatusOK ||
		json.Unmarshal(rec.Body.Bytes(), &preview) != nil || preview.Status != kbinvites.StatusInvite || preview.Role != "view" {
		t.Fatalf("preview = %d %s, want invite with current role view", rec.Code, rec.Body)
	}
	var res kbinvites.RedeemResult
	if rec := serveInvite(h, http.MethodPost, tok, reviewer); rec.Code != http.StatusOK ||
		json.Unmarshal(rec.Body.Bytes(), &res) != nil || res.AlreadyMember || res.Role != "edit" {
		t.Fatalf("redeem = %d %s, want a join as edit", rec.Code, rec.Body)
	}
	var role string
	var tied bool
	if err := pool.QueryRow(ctx, `SELECT role, review_id IS NOT NULL OR expires_at IS NOT NULL FROM kb_members
		WHERE kb_id = $1::uuid AND user_id = $2::uuid`, kbID, reviewer).Scan(&role, &tied); err != nil {
		t.Fatal(err)
	}
	if role != "edit" || tied {
		t.Fatalf("row after redeem: role %q, still tied to the review %v; want a permanent edit row", role, tied)
	}
}

// Oracle: kbaccess.ActiveMemberSQL — an expired review grant is no access.
// With a revoked link the expired reviewer is an outsider and sees only the
// topic's name, like anyone without access.
func TestExpiredReviewerSeesARevokedLinkLikeAnOutsider(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbinvites.NewStore(pool)
	h := kbinvites.NewHandler(store, nil)
	owner := insertUser(t, pool, "rv-owner")
	reviewer := insertUser(t, pool, "rv-reviewer")
	kbID := insertKB(t, pool, owner, false, false)
	seedReviewGrant(t, kbID, owner, reviewer, "-1 minute")
	tok, _ := kbinvites.NewToken()
	link, err := store.Create(ctx, kbID, tok, "view", nil, owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke(ctx, kbID, link.ID); err != nil {
		t.Fatal(err)
	}

	rec := serveInvite(h, http.MethodGet, tok, reviewer)
	var got map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	if got["status"] != kbinvites.StatusRevoked || got["role"] != "" {
		t.Errorf("status %v role %v, want revoked with no role", got["status"], got["role"])
	}
	for _, k := range []string{"kbId", "description", "linkRole", "fileCount"} {
		if _, ok := got[k]; ok {
			t.Errorf("preview leaks %s to an expired reviewer: %s", k, rec.Body)
		}
	}
}
