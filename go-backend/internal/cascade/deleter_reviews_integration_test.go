//go:build integration

package cascade_test

import (
	"context"
	"testing"

	"github.com/justrag/go-backend/internal/cascade"
	"github.com/justrag/go-backend/internal/storage"
)

// Oracle: kbpublication's rule (reopenWhenReviewsEnded) — a proposal
// waiting for expert reviews goes back to "in review" once none is open. An
// account deletion that removes the last open review follows it; one that
// leaves another reviewer's open review keeps the proposal waiting.
func TestDeleteUser_ReopensProposalWhoseLastReviewGoes(t *testing.T) {
	mp, vp := openTestPools(t)
	ctx := context.Background()
	stor, err := storage.New(storage.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d := cascade.New(mp, vp, stor)

	owner, kbID, _ := seedFixture(t, mp, false)
	first, _, _ := seedFixture(t, mp, false)
	second, _, _ := seedFixture(t, mp, false)
	var proposal string
	if err := mp.QueryRow(ctx, `INSERT INTO kb_publication_proposals (kb_id, proposed_by, status)
		VALUES ($1::uuid, $2::uuid, 'review_requested') RETURNING id::text`, kbID, owner).Scan(&proposal); err != nil {
		t.Fatal(err)
	}
	for _, reviewer := range []string{first, second} {
		var review string
		if err := mp.QueryRow(ctx, `INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
			VALUES ($1::uuid, $2::uuid, now() + interval '1 day', true) RETURNING id::text`, proposal, reviewer).Scan(&review); err != nil {
			t.Fatal(err)
		}
		if _, err := mp.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
			VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + interval '1 day')`, kbID, reviewer, review); err != nil {
			t.Fatal(err)
		}
	}
	status := func() string {
		t.Helper()
		var s string
		if err := mp.QueryRow(ctx, `SELECT status FROM kb_publication_proposals WHERE id = $1::uuid`, proposal).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	if err := d.DeleteUser(ctx, first); err != nil {
		t.Fatalf("DeleteUser first reviewer: %v", err)
	}
	if got := status(); got != "review_requested" {
		t.Fatalf("after the first reviewer's deletion: %q, want review_requested (one review still open)", got)
	}
	if err := d.DeleteUser(ctx, second); err != nil {
		t.Fatalf("DeleteUser last reviewer: %v", err)
	}
	if got := status(); got != "in_review" {
		t.Fatalf("after the last reviewer's deletion: %q, want in_review", got)
	}
	assertCountZero(t, mp, `SELECT count(*) FROM kb_publication_reviews WHERE proposal_id = $1::uuid`, proposal)
}
