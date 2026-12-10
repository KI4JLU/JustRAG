//go:build integration

package kbpublication_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/kbpublication"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("kbpublication tests require DB_* env (main Postgres)")
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func insertUser(t *testing.T, pool *pgxpool.Pool, prefix string) string {
	t.Helper()
	var id string
	name := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO users (username, password_hash, role) VALUES ($1, 'x', 'user') RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() { pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
	return id
}

func insertTopic(t *testing.T, pool *pgxpool.Pool, owner string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, description, visibility, user_id)
		VALUES ('pub-topic', 'Beschreibung', 'private', $1::uuid) RETURNING id::text`, owner).Scan(&id); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM kb_publication_proposals WHERE kb_id = $1::uuid`, id) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_category_links WHERE kb_id = $1::uuid`, id)        //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1::uuid`, id)               //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, id)             //nolint:errcheck
	})
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner')`, id, owner); err != nil {
		t.Fatalf("owner row: %v", err)
	}
	return id
}

func memberRole(t *testing.T, pool *pgxpool.Pool, kbID, userID string) string {
	t.Helper()
	var role string
	err := pool.QueryRow(context.Background(),
		`SELECT COALESCE((SELECT role FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid), '')`,
		kbID, userID).Scan(&role)
	if err != nil {
		t.Fatal(err)
	}
	return role
}

// Oracle: the decided process — accept publishes in one step (public and
// live, owner demoted to KB admin), creates the typed category and ends the
// reviews, taking back the access they granted.
func TestAcceptPublishesLiveAndEndsReviews(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	owner, admin := insertUser(t, pool, "pub-owner"), insertUser(t, pool, "pub-admin")
	expert, member := insertUser(t, pool, "pub-expert"), insertUser(t, pool, "pub-member")
	kb := insertTopic(t, pool, owner)
	if _, err := pool.Exec(ctx, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'edit')`, kb, member); err != nil {
		t.Fatal(err)
	}
	cat := fmt.Sprintf("Testkategorie %d", time.Now().UnixNano())
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM kb_categories WHERE name = $1`, cat) }) //nolint:errcheck

	id, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner, Note: "bitte", NewCategory: cat})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner}); !errors.Is(err, kbpublication.ErrOpenProposal) {
		t.Errorf("second proposal: %v, want ErrOpenProposal", err)
	}
	if err := store.Claim(ctx, id, admin); err != nil {
		t.Fatal(err)
	}
	_, created, _, err := store.RequestReviews(ctx, kbpublication.RequestInput{
		ProposalID: id, RequestedBy: admin, ReviewerIDs: []string{expert, member}, DueAt: time.Now().Add(72 * time.Hour),
	})
	if err != nil || len(created) != 2 {
		t.Fatalf("request reviews: %d created, %v", len(created), err)
	}
	if got := memberRole(t, pool, kb, expert); got != "view" {
		t.Errorf("expert role during review = %q, want view", got)
	}
	if _, err := store.OpenReview(ctx, kb, expert); err != nil {
		t.Errorf("open review: %v", err)
	}

	if _, err := store.Accept(ctx, id, admin); err != nil {
		t.Fatal(err)
	}
	var visibility string
	var published bool
	var ownerMirror *string
	if err := pool.QueryRow(ctx, `SELECT visibility, is_published, user_id::text FROM knowledge_bases WHERE id = $1::uuid`, kb).
		Scan(&visibility, &published, &ownerMirror); err != nil {
		t.Fatal(err)
	}
	if visibility != "public" || !published || ownerMirror != nil {
		t.Errorf("after accept: %s published=%v owner=%v, want public, live, no owner", visibility, published, ownerMirror)
	}
	if got := memberRole(t, pool, kb, owner); got != "admin" {
		t.Errorf("former owner = %q, want admin", got)
	}
	if got := memberRole(t, pool, kb, expert); got != "" {
		t.Errorf("expert keeps %q after the decision, want no membership", got)
	}
	if got := memberRole(t, pool, kb, member); got != "edit" {
		t.Errorf("member asked for a review = %q, want their edit role untouched", got)
	}
	var linked bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM kb_category_links l JOIN kb_categories c ON c.id = l.category_id
		               WHERE l.kb_id = $1::uuid AND c.name = $2)`, kb, cat).Scan(&linked); err != nil || !linked {
		t.Errorf("new category linked = %v (%v)", linked, err)
	}
	if _, err := store.Accept(ctx, id, admin); !errors.Is(err, kbpublication.ErrNotOpen) {
		t.Errorf("second accept: %v, want ErrNotOpen", err)
	}
}

// Oracle: a submitted review ends the reviewer's access at once; the
// proposal returns to "in review" when no review is left open; the sweep
// ends a review past its deadline.
func TestSubmitAndSweep(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbpublication.NewStore(pool)
	owner, admin := insertUser(t, pool, "pub-owner"), insertUser(t, pool, "pub-admin")
	e1, e2 := insertUser(t, pool, "pub-e1"), insertUser(t, pool, "pub-e2")
	kb := insertTopic(t, pool, owner)

	id, err := store.Propose(ctx, kbpublication.ProposeInput{KBID: kb, ProposedBy: owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.RequestReviews(ctx, kbpublication.RequestInput{
		ProposalID: id, RequestedBy: admin, ReviewerIDs: []string{e1, e2}, DueAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SubmitReview(ctx, kb, e1, "recommend", ""); err != nil {
		t.Fatal(err)
	}
	if got := memberRole(t, pool, kb, e1); got != "" {
		t.Errorf("e1 role after submit = %q", got)
	}
	if _, err := store.SubmitReview(ctx, kb, e1, "recommend", ""); !errors.Is(err, kbpublication.ErrReviewClosed) {
		t.Errorf("second submit: %v, want ErrReviewClosed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE kb_publication_reviews SET due_at = now() - interval '1 minute' WHERE reviewer_id = $1::uuid`, e2); err != nil {
		t.Fatal(err)
	}
	res, err := store.Sweep(ctx, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ended < 1 || memberRole(t, pool, kb, e2) != "" {
		t.Errorf("sweep ended %d, e2 role %q", res.Ended, memberRole(t, pool, kb, e2))
	}
	p, err := store.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != kbpublication.StatusInReview {
		t.Errorf("status = %s, want in_review", p.Status)
	}
	if _, err := store.Withdraw(ctx, kb); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Decline(ctx, id, admin, "x"); !errors.Is(err, kbpublication.ErrNotOpen) {
		t.Errorf("decline after withdraw: %v, want ErrNotOpen", err)
	}
}

// Oracle: the checkup rules — content met, testing unmet without ratings.
func TestCheckupNeedsRatings(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	owner := insertUser(t, pool, "pub-owner")
	kb := insertTopic(t, pool, owner)
	c, err := kbpublication.NewChecker(pool, kbfeedback.NewStore(pool)).Check(ctx, kb, kbfeedback.DefaultThresholds, "KI")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range c.Rules {
		got[r.ID] = r.Met
	}
	want := map[string]bool{
		"name": true, "description": true, "category": true, "documents": false, "failed_files": true,
		"ratings": false, "average": false, "open_feedback": true,
	}
	for id, met := range want {
		if got[id] != met {
			t.Errorf("rule %s met = %v, want %v", id, got[id], met)
		}
	}
	if c.Ready || c.Total != 8 {
		t.Errorf("ready = %v total = %d", c.Ready, c.Total)
	}
}
