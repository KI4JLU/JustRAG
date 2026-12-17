//go:build integration

package kbpublication_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kbmembers"
	"github.com/justrag/go-backend/internal/kbpublication"
)

// Oracle: GET /api/kb/{id}/publication keeps reviewers anonymous to the
// owner, so the topic's member list does not show their temporary access,
// and the owner cannot take it away (it ends with the review).
func TestReviewGrantIsNoListedMembership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	members := kbmembers.NewStore(pool)
	expert := insertUser(t, pool, "pub-expert")
	kb, _ := proposeWithReview(t, store, expert)

	list, err := members.ListMembers(ctx, kb)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range list {
		if m.UserID == expert {
			t.Errorf("reviewer %s listed as a member (%s)", expert, m.Role)
		}
	}
	if err := members.RemoveMember(ctx, kb, expert); !errors.Is(err, kbmembers.ErrNotFound) {
		t.Errorf("remove reviewer: %v, want ErrNotFound", err)
	}
	if got := memberRole(t, pool, kb, expert); got != "view" {
		t.Errorf("reviewer access after remove = %q, want view", got)
	}
}

// Oracle: RequestReviews' contract — someone asked before on the proposal
// is reported, not silently dropped; a permanent member asked for a review
// keeps their membership and gets no temporary grant.
func TestRequestReviewsReportsAlreadyAskedAndKeepsMembers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	admin := insertUser(t, pool, "pub-admin")
	expert, member := insertUser(t, pool, "pub-expert"), insertUser(t, pool, "pub-member")
	kb, id := proposeWithReview(t, store, expert)
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'edit')`, kb, member); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitReview(ctx, kb, expert, "recommend", ""); err != nil {
		t.Fatal(err)
	}

	_, created, again, err := store.RequestReviews(ctx, kbpublication.RequestInput{
		ProposalID: id, RequestedBy: admin, ReviewerIDs: []string{expert, member}, DueAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || created[0].ReviewerID != member {
		t.Errorf("created = %+v, want only the member", created)
	}
	if len(again) != 1 || again[0] != expert {
		t.Errorf("alreadyAsked = %v, want [%s]", again, expert)
	}
	var role string
	var review *string
	if err := pool.QueryRow(ctx, `SELECT role, review_id::text FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid`,
		kb, member).Scan(&role, &review); err != nil {
		t.Fatal(err)
	}
	if role != "edit" || review != nil {
		t.Errorf("member row = %s review=%v, want edit without a review", role, review)
	}
}

// Oracle: Propose's contract — the chosen category is linked only on
// accept, so a declined proposal leaves the topic's categories as they were.
func TestDeclinedProposalKeepsTheCategories(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	owner, admin := insertUser(t, pool, "pub-owner"), insertUser(t, pool, "pub-admin")
	kb := insertTopic(t, pool, owner)
	stamp := time.Now().UnixNano()
	category := func(name string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO kb_categories (name, sort_order, color_slot)
			VALUES ($1, 999, 1) RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_categories WHERE id = $1::uuid`, id) }) //nolint:errcheck
		return id
	}
	a, b := category(fmt.Sprintf("Alt %d", stamp)), category(fmt.Sprintf("Bkat %d", stamp))
	if _, err := pool.Exec(ctx, `INSERT INTO kb_category_links (kb_id, category_id) VALUES ($1::uuid, $2::uuid)`, kb, a); err != nil {
		t.Fatal(err)
	}
	links := func() []string {
		t.Helper()
		var ids []string
		if err := pool.QueryRow(ctx, `SELECT ARRAY(SELECT category_id::text FROM kb_category_links WHERE kb_id = $1::uuid)`, kb).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}

	typed := fmt.Sprintf("bkat %d", stamp) // an existing one, other case
	id, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner, NewCategory: typed})
	if err != nil {
		t.Fatal(err)
	}
	if got := links(); len(got) != 1 || got[0] != a {
		t.Errorf("links after propose = %v, want only %s", got, a)
	}
	p, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Category == nil || *p.Category != typed || p.NewCategory != nil {
		t.Errorf("proposal category=%v new=%v, want %q and no new one", p.Category, p.NewCategory, typed)
	}
	if _, err := store.Decline(ctx, id, admin, "nein"); err != nil {
		t.Fatal(err)
	}
	if got := links(); len(got) != 1 || got[0] != a {
		t.Errorf("links after decline = %v, want only %s", got, a)
	}

	id, err = store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner, NewCategory: typed})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Accept(ctx, id, admin); err != nil {
		t.Fatal(err)
	}
	if got := links(); len(got) != 1 || got[0] != b {
		t.Errorf("links after accept = %v, want only %s", got, b)
	}
}
