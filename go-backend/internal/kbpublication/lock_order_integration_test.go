//go:build integration

package kbpublication_test

import (
	"context"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kbpublication"
)

// Oracle: lockTopicThenOpen's doc — every path that locks a proposal takes
// its topic first, the order Accept and a direct publication use. With the
// topic held FOR UPDATE (Accept's first step), each path must wait before it
// touches the proposal, so the holder can still lock the proposal at once
// (NOWAIT). A path that locks the proposal first fails that NOWAIT — the
// deadlock the review found in RequestReviews — and one that never waits
// fails the "did not wait" check.
func TestProposalPathsLockTheTopicFirst(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)

	type setup struct{ kb, proposal, expert, admin, newReviewer string }
	cases := []struct {
		name string
		prep func(t *testing.T, s *setup)
		run  func(s setup) error
	}{
		{"Claim", nil, func(s setup) error { return store.Claim(ctx, s.proposal, s.admin) }},
		{"Decline", nil, func(s setup) error { _, err := store.Decline(ctx, s.proposal, s.admin, "no"); return err }},
		{"Withdraw", nil, func(s setup) error { _, err := store.Withdraw(ctx, s.kb); return err }},
		{"RequestReviews", nil, func(s setup) error {
			_, _, _, err := store.RequestReviews(ctx, kbpublication.RequestInput{
				ProposalID: s.proposal, RequestedBy: s.admin,
				ReviewerIDs: []string{s.newReviewer}, DueAt: time.Now().Add(time.Hour),
			})
			return err
		}},
		{"SubmitReview", nil, func(s setup) error {
			_, err := store.SubmitReview(ctx, s.kb, s.expert, "recommend", "")
			return err
		}},
		{"Sweep", func(t *testing.T, s *setup) {
			if _, err := pool.Exec(ctx, `UPDATE kb_publication_reviews SET due_at = now() - interval '1 minute'
				WHERE proposal_id = $1::uuid`, s.proposal); err != nil {
				t.Fatal(err)
			}
		}, func(s setup) error { _, err := store.Sweep(ctx, time.Minute); return err }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := setup{
				expert: insertUser(t, pool, "pub-lock-expert"), admin: insertUser(t, pool, "pub-lock-admin"),
				newReviewer: insertUser(t, pool, "pub-lock-new"),
			}
			s.kb, s.proposal = proposeWithReview(t, store, s.expert)
			if c.prep != nil {
				c.prep(t, &s)
			}

			holder, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback(ctx) //nolint:errcheck
			var pid int
			if err := holder.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if _, err := holder.Exec(ctx, `SELECT 1 FROM knowledge_bases WHERE id = $1::uuid FOR UPDATE`, s.kb); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- c.run(s) }()

			waiting := false
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				select {
				case err := <-done:
					t.Fatalf("%s did not wait for the topic lock (returned %v)", c.name, err)
				default:
				}
				if err := pool.QueryRow(ctx,
					`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))`, pid).
					Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
			}
			if !waiting {
				t.Fatalf("%s never waited for the topic lock", c.name)
			}
			if _, err := holder.Exec(ctx,
				`SELECT 1 FROM kb_publication_proposals WHERE id = $1::uuid FOR UPDATE NOWAIT`, s.proposal); err != nil {
				t.Errorf("%s holds the proposal while waiting for the topic: %v", c.name, err)
			}
			if err := holder.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("%s after the topic lock: %v", c.name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not finish after the topic lock was released", c.name)
			}
		})
	}
}
