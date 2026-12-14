//go:build integration

package kbmembers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/kbvisibility"
)

// insertReviewGrant gives userID an expert review's temporary view access on
// kbID (internal/kbpublication's RequestReviews shape): a review of the
// topic's proposal and the kb_members row carrying its id, expiring after
// expires (an SQL interval; negative = already expired). It returns the
// review's id.
func insertReviewGrant(t *testing.T, pool *pgxpool.Pool, proposalID, kbID, userID, expires string) string {
	t.Helper()
	var review string
	if err := mustQueryRow(t, pool, `
		INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
		VALUES ($1::uuid, $2::uuid, now() + $3::interval, true) RETURNING id::text`,
		proposalID, userID, expires).Scan(&review); err != nil {
		t.Fatalf("insert review: %v", err)
	}
	mustExec(t, pool, `
		INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
		VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + $4::interval)`, kbID, userID, review, expires)
	return review
}

func insertProposal(t *testing.T, pool *pgxpool.Pool, kbID string) string {
	t.Helper()
	var id string
	if err := mustQueryRow(t, pool, `INSERT INTO kb_publication_proposals (kb_id) VALUES ($1::uuid) RETURNING id::text`,
		kbID).Scan(&id); err != nil {
		t.Fatalf("insert proposal: %v", err)
	}
	return id
}

// memberState is a kb_members row as role/joined_public/review tie ("-" when
// there is no row).
func memberState(t *testing.T, pool *pgxpool.Pool, kbID, userID string) string {
	t.Helper()
	var state string
	err := mustQueryRow(t, pool, `
		SELECT role || '/' || CASE WHEN joined_public THEN 'self-joined' ELSE 'granted' END || '/' ||
		       CASE WHEN review_id IS NULL AND expires_at IS NULL THEN 'permanent' ELSE 'review' END
		FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid`, kbID, userID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "-"
	}
	if err != nil {
		t.Fatalf("member state: %v", err)
	}
	return state
}

// Oracle: kbmembers.JoinPublicKB's rule for an expert review's temporary
// access — expired or not, joining turns it into the self-join (permanent
// until unpublished), so the end of the review takes nothing away; a system
// admin's join turns their expired review row into the self-join too, and
// their rung keeps them at admin above it.
func TestJoinPublicKB_OverReviewGrant(t *testing.T) {
	pool := testPool(t)
	store := kbmembers.NewStore(pool)
	ctx := context.Background()
	kbID := insertKB(t, pool, "", true, true)
	proposal := insertProposal(t, pool, kbID)
	expired := insertUser(t, pool, "review-join-expired")
	active := insertUser(t, pool, "review-join-active")
	admin := insertUser(t, pool, "review-join-sysadmin")
	mustExec(t, pool, `UPDATE users SET role = 'admin' WHERE id = $1::uuid`, admin)
	insertReviewGrant(t, pool, proposal, kbID, expired, "-1 minute")
	activeReview := insertReviewGrant(t, pool, proposal, kbID, active, "1 day")
	insertReviewGrant(t, pool, proposal, kbID, admin, "-1 minute")

	for _, id := range []string{expired, active} {
		got, err := store.JoinPublicKB(ctx, kbID, id, auth.RoleUser)
		if err != nil || got.Role != kbaccess.RoleView || !got.Joined {
			t.Fatalf("join over review grant: %+v, %v, want joined view", got, err)
		}
		if s := memberState(t, pool, kbID, id); s != "view/self-joined/permanent" {
			t.Errorf("row after join = %s, want view/self-joined/permanent", s)
		}
	}

	// Ending the active review (the path every review end takes) no longer
	// finds a row of its own to remove.
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		removed, err := kbvisibility.RevokeReviewGrantTx(ctx, tx, kbID, activeReview)
		if err == nil && removed {
			t.Error("ending the review removed the self-join")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if role, err := store.GetRole(ctx, kbID, active); err != nil || role != kbaccess.RoleView {
		t.Errorf("role after the review ended = %q, %v, want view", role, err)
	}

	got, err := store.JoinPublicKB(ctx, kbID, admin, auth.RoleAdmin)
	if err != nil || got.Role != kbaccess.RoleAdmin || !got.Joined {
		t.Fatalf("admin join: %+v, %v, want admin and joined", got, err)
	}
	if s := memberState(t, pool, kbID, admin); s != "view/self-joined/permanent" {
		t.Errorf("admin row after join = %s, want view/self-joined/permanent", s)
	}
}

// Oracle: an expired review grant is no membership (kbaccess.ActiveMemberSQL)
// for GetRole and LeaveKB; a bulk invite over an active one makes it a grant.
func TestReviewGrant_GetRoleLeaveAndBulkInvite(t *testing.T) {
	pool := testPool(t)
	store := kbmembers.NewStore(pool)
	ctx := context.Background()
	owner := insertUser(t, pool, "review-grant-owner")
	kbID := insertKB(t, pool, owner, false, false)
	proposal := insertProposal(t, pool, kbID)
	expired := insertUser(t, pool, "review-grant-expired")
	invited := insertUser(t, pool, "review-grant-invited")
	insertReviewGrant(t, pool, proposal, kbID, expired, "-1 minute")
	invitedReview := insertReviewGrant(t, pool, proposal, kbID, invited, "1 day")

	if _, err := store.GetRole(ctx, kbID, expired); !errors.Is(err, kbmembers.ErrNotFound) {
		t.Errorf("GetRole over an expired review grant = %v, want ErrNotFound", err)
	}
	if _, err := store.LeaveKB(ctx, kbID, expired, false); !errors.Is(err, kbmembers.ErrNotAMember) {
		t.Errorf("LeaveKB over an expired review grant = %v, want ErrNotAMember", err)
	}
	if s := memberState(t, pool, kbID, expired); s != "view/granted/review" {
		t.Errorf("expired row after the refused leave = %s, want it left for the sweep", s)
	}

	if role, err := store.GetRole(ctx, kbID, invited); err != nil || role != kbaccess.RoleView {
		t.Fatalf("GetRole over an active review grant = %q, %v, want view", role, err)
	}
	if ok, err := store.AddMember(ctx, kbID, invited, kbaccess.RoleEdit, owner); err != nil || !ok {
		t.Fatalf("AddMember over a review grant = %v, %v, want true", ok, err)
	}
	if s := memberState(t, pool, kbID, invited); s != "edit/granted/permanent" {
		t.Errorf("row after the invite = %s, want edit/granted/permanent", s)
	}
	mustExec(t, pool, `DELETE FROM kb_publication_reviews WHERE id = $1::uuid`, invitedReview)
	if s := memberState(t, pool, kbID, invited); s != "edit/granted/permanent" {
		t.Errorf("row after the review went = %s, want the grant kept", s)
	}
}

// Oracle: migration 0141's CHECK — a row is never both a self-join and a
// review grant.
func TestSelfJoinIsNeverAReviewGrant(t *testing.T) {
	pool := testPool(t)
	kbID := insertKB(t, pool, "", true, true)
	proposal := insertProposal(t, pool, kbID)
	user := insertUser(t, pool, "review-grant-check")
	insertReviewGrant(t, pool, proposal, kbID, user, "1 day")
	if _, err := pool.Exec(context.Background(),
		`UPDATE kb_members SET joined_public = true WHERE kb_id = $1::uuid AND user_id = $2::uuid`, kbID, user); err == nil {
		t.Fatal("a row both self-joined and a review grant was accepted")
	}
}
