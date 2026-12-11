//go:build integration

package kbpublication_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/kbpublication"
	"github.com/justrag/go-backend/internal/kbvisibility"
)

// proposeWithReview proposes a fresh topic and asks reviewers (none of them
// members) for a review due in an hour. It returns the topic and proposal.
func proposeWithReview(t *testing.T, store *kbpublication.Store, reviewers ...string) (kb, id string) {
	t.Helper()
	pool := testPool(t)
	ctx := context.Background()
	owner, admin := insertUser(t, pool, "pub-owner"), insertUser(t, pool, "pub-admin")
	kb = insertTopic(t, pool, owner)
	id, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, created, _, err := store.RequestReviews(ctx, kbpublication.RequestInput{
		ProposalID: id, RequestedBy: admin, ReviewerIDs: reviewers, DueAt: time.Now().Add(time.Hour),
	}); err != nil || len(created) != len(reviewers) {
		t.Fatalf("request reviews: %d created, %v", len(created), err)
	}
	return kb, id
}

// Oracle: AdminRequestReviews' contract — a reviewer may see the topic until
// the review's deadline and not after it, whether or not the hourly sweep
// has run; kbaccess.EffectiveRole, fed by GetKBRole as on every route, is
// what "may see" means. A recommendation after the deadline is refused.
func TestReviewAccessEndsAtTheDeadline(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	access := kbaccess.NewStore(pool)
	expert := insertUser(t, pool, "pub-expert")
	kb, _ := proposeWithReview(t, store, expert)

	role := func() string {
		t.Helper()
		k, err := access.GetKBByID(ctx, kb)
		if err != nil || k == nil {
			t.Fatalf("GetKBByID: %v", err)
		}
		member, err := access.GetKBRole(ctx, kb, expert)
		if err != nil {
			t.Fatal(err)
		}
		return kbaccess.EffectiveRole(k, "user", member)
	}
	if got := role(); got != kbaccess.RoleView {
		t.Fatalf("role during the review = %q, want view", got)
	}

	// The deadline passes; the sweep has not run.
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, kb, expert); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE kb_publication_reviews r SET due_at = now() - interval '1 minute'
		FROM kb_publication_proposals p WHERE p.id = r.proposal_id AND p.kb_id = $1::uuid AND r.reviewer_id = $2::uuid`)
	exec(`UPDATE kb_members SET expires_at = now() - interval '1 minute' WHERE kb_id = $1::uuid AND user_id = $2::uuid`)

	if got := role(); got != "" {
		t.Errorf("role after the deadline = %q, want none", got)
	}
	if _, err := store.OpenReview(ctx, kb, expert); !errors.Is(err, kbpublication.ErrNotFound) {
		t.Errorf("open review after the deadline: %v, want ErrNotFound", err)
	}
	if _, err := store.SubmitReview(ctx, kb, expert, "recommend", ""); !errors.Is(err, kbpublication.ErrReviewClosed) {
		t.Errorf("submit after the deadline: %v, want ErrReviewClosed", err)
	}
	if _, err := store.Sweep(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := memberRole(t, pool, kb, expert); got != "" {
		t.Errorf("row after the sweep = %q, want it deleted", got)
	}
}

// Oracle: endReview's doc — a review takes back only the access it granted.
// A role an owner gave the reviewer meanwhile is permanent and stays.
func TestEndingAReviewKeepsAPermanentMembership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	expert := insertUser(t, pool, "pub-expert")
	kb, _ := proposeWithReview(t, store, expert)

	if err := kbmembers.NewStore(pool).SetRole(ctx, kb, expert, kbaccess.RoleView, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitReview(ctx, kb, expert, "recommend", ""); err != nil {
		t.Fatal(err)
	}
	if got := memberRole(t, pool, kb, expert); got != kbaccess.RoleView {
		t.Errorf("role after the review = %q, want the permanent view the owner granted", got)
	}
	var expires *time.Time
	if err := pool.QueryRow(ctx, `SELECT expires_at FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid`,
		kb, expert).Scan(&expires); err != nil || expires != nil {
		t.Errorf("expires_at = %v (%v), want none on a permanent membership", expires, err)
	}
}

// Oracle: SubmitReview's doc — when the last open review ends the proposal
// is back "in review", also when the last two reviewers submit at the same
// moment (the old code let both see the other's review as open and left the
// proposal waiting for reviews forever).
func TestConcurrentLastRecommendationsReopenTheProposal(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	for round := 0; round < 5; round++ {
		e1, e2 := insertUser(t, pool, "pub-e1"), insertUser(t, pool, "pub-e2")
		kb, id := proposeWithReview(t, store, e1, e2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i, e := range []string{e1, e2} {
			wg.Add(1)
			go func(i int, e string) {
				defer wg.Done()
				<-start
				_, errs[i] = store.SubmitReview(ctx, kb, e, "recommend", "")
			}(i, e)
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: submit: %v", round, err)
			}
		}
		p, err := store.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Status != kbpublication.StatusInReview {
			t.Fatalf("round %d: status = %s, want in_review", round, p.Status)
		}
	}
}

// Oracle: kbvisibility.PublishTx's doc — publishing a topic directly closes
// its open proposal (as accepted) and ends the reviews with the access they
// granted, so after a later unpublish the old proposal cannot publish it.
func TestDirectPublishClosesTheOpenProposal(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	expert := insertUser(t, pool, "pub-expert")
	kb, id := proposeWithReview(t, store, expert)
	vis := kbvisibility.NewStore(pool)

	if err := vis.Publish(ctx, kb); err != nil {
		t.Fatal(err)
	}
	p, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != kbpublication.StatusAccepted || p.DecidedAt == nil {
		t.Errorf("proposal after a direct publish = %s (decided %v), want accepted", p.Status, p.DecidedAt)
	}
	if len(p.Reviews) != 1 || p.Reviews[0].EndedAt == nil {
		t.Errorf("reviews = %+v, want the one review ended", p.Reviews)
	}
	if got := memberRole(t, pool, kb, expert); got != "" {
		t.Errorf("expert role after a direct publish = %q, want none", got)
	}

	var owner string
	if err := pool.QueryRow(ctx, `SELECT user_id::text FROM kb_members WHERE kb_id = $1::uuid AND role = 'admin' LIMIT 1`, kb).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := vis.Unpublish(ctx, kb, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Accept(ctx, id, owner); !errors.Is(err, kbpublication.ErrNotOpen) {
		t.Errorf("accepting the old proposal after unpublish: %v, want ErrNotOpen", err)
	}
	if latest, err := store.Latest(ctx, kb); err != nil || latest == nil || latest.ID != id {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
}

// Oracle: AdminList's contract — pages newest first, a cursor continues
// without gaps or repeats, and each open row's summary agrees with the
// detail's full checkup (Checker.Check) on met, total and ready.
func TestQueuePagesAndSummariesAgreeWithTheDetail(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	checker := kbpublication.NewChecker(pool, kbfeedback.NewStore(pool))
	mine := map[string]bool{}
	var topics []kbpublication.SummaryInput
	for i := 0; i < 3; i++ {
		owner := insertUser(t, pool, "pub-owner")
		kb := insertTopic(t, pool, owner)
		id, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner, NewCategory: "Neu"})
		if err != nil {
			t.Fatal(err)
		}
		mine[id] = true
		topics = append(topics, kbpublication.SummaryInput{KBID: kb, NewCategory: "Neu"})
	}

	seen := map[string]bool{}
	page, next, err := store.List(ctx, true, 2, nil)
	for err == nil {
		if len(page) > 2 {
			t.Fatalf("page of %d, want at most 2", len(page))
		}
		for i, p := range page {
			if seen[p.ID] {
				t.Fatalf("proposal %s listed twice", p.ID)
			}
			seen[p.ID] = true
			if i > 0 && page[i-1].CreatedAt.Before(p.CreatedAt) {
				t.Fatalf("page not newest first")
			}
		}
		if next == nil {
			break
		}
		page, next, err = store.List(ctx, true, 2, next)
	}
	if err != nil {
		t.Fatal(err)
	}
	for id := range mine {
		if !seen[id] {
			t.Errorf("open proposal %s never listed", id)
		}
	}

	sums, err := checker.Summaries(ctx, topics, kbfeedback.DefaultThresholds)
	if err != nil {
		t.Fatal(err)
	}
	for _, tp := range topics {
		full, err := checker.Check(ctx, tp.KBID, kbfeedback.DefaultThresholds, tp.NewCategory)
		if err != nil {
			t.Fatal(err)
		}
		s, ok := sums[tp.KBID]
		if !ok || s.Met != full.Met || s.Total != full.Total || s.Ready != full.Ready || s.Rating != full.Rating {
			t.Errorf("summary %+v disagrees with the checkup (met %d/%d ready %v)", s, full.Met, full.Total, full.Ready)
		}
	}
}
