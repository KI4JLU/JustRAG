//go:build integration

package kbfeedback_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbfeedback"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("kbfeedback tests require DB_* env (main Postgres)")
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

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", strings.SplitN(strings.TrimSpace(sql), "\n", 2)[0], err)
	}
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

// fixture is a private topic with an owner, a KB admin and two members.
type fixture struct {
	kb, owner, admin, alice, bob string
}

func newFixture(t *testing.T, pool *pgxpool.Pool) fixture {
	t.Helper()
	f := fixture{
		owner: insertUser(t, pool, "fb-owner"), admin: insertUser(t, pool, "fb-admin"),
		alice: insertUser(t, pool, "fb-alice"), bob: insertUser(t, pool, "fb-bob"),
	}
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO knowledge_bases (name, visibility, user_id) VALUES ('fb-topic', 'private', $1::uuid)
		RETURNING id::text`, f.owner).Scan(&f.kb); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		pool.Exec(ctx, `DELETE FROM chats WHERE kb_id = $1::uuid`, f.kb)                   //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_ratings WHERE kb_id = $1::uuid`, f.kb)              //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_feedback_resolutions WHERE kb_id = $1::uuid`, f.kb) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM kb_members WHERE kb_id = $1::uuid`, f.kb)              //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, f.kb)            //nolint:errcheck
	})
	for user, role := range map[string]string{f.owner: "owner", f.admin: "admin", f.alice: "view", f.bob: "edit"} {
		exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3)`, f.kb, user, role)
	}
	return f
}

// putRating stores userID's rating directly, without the eligibility check
// of RateIfAllowed: a fixture for the readers of kb_ratings.
func putRating(ctx context.Context, pool *pgxpool.Pool, kbID, userID string, stars int, comment *string) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO kb_ratings (kb_id, user_id, stars, comment)
		VALUES ($1::uuid, $2::uuid, $3, $4)
		ON CONFLICT (kb_id, user_id) DO UPDATE
		SET stars = EXCLUDED.stars, comment = EXCLUDED.comment,
		    resolution_id = NULL, updated_at = now()`, kbID, userID, stars, comment)
	if err != nil {
		return fmt.Errorf("putRating: %w", err)
	}
	return nil
}

// answer adds a chat turn by userID whose answer got feedback; it returns
// the AI message id. sources is a jsonb array literal or "".
func answer(t *testing.T, pool *pgxpool.Pool, kbID, userID, rating, reason, comment string, shared, preview bool, sources string) string {
	t.Helper()
	ctx := context.Background()
	var previewRole any
	if preview {
		previewRole = "view"
	}
	var chatID, qID, aID string
	if err := pool.QueryRow(ctx, `INSERT INTO chats (kb_id, user_id, preview_role) VALUES ($1::uuid, $2::uuid, $3) RETURNING id::text`,
		kbID, userID, previewRole).Scan(&chatID); err != nil {
		t.Fatalf("insert chat: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content) VALUES ($1::uuid, 'user', 'Wie viel Budget?') RETURNING id::text`,
		chatID).Scan(&qID); err != nil {
		t.Fatalf("insert question: %v", err)
	}
	var src any
	if sources != "" {
		src = sources
	}
	var reasonArg, commentArg any
	if reason != "" {
		reasonArg = reason
	}
	if comment != "" {
		commentArg = comment
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO messages (chat_id, role, content, parent_message_id, sources, feedback, feedback_reason,
		                      feedback_comment, feedback_shared, feedback_updated_at)
		VALUES ($1::uuid, 'ai', '420.000 €', $2::uuid, $3::jsonb, $4, $5, $6, $7, now())
		RETURNING id::text`, chatID, qID, src, rating, reasonArg, commentArg, shared).Scan(&aID); err != nil {
		t.Fatalf("insert answer: %v", err)
	}
	return aID
}

// Oracle: the counting rules in the package doc — owner/KB-admin feedback
// and preview chats never count, open = negative unresolved answers and
// low ratings with a comment, overdue = open and older than MaxOpenDays.
func TestSummaryCountsOnlyTheGroup(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)

	src := `[{"index":1,"fileId":"11111111-1111-1111-1111-111111111111","fileName":"Haushalt.pdf"}]`
	answer(t, pool, f.kb, f.alice, "negative", "outdated", "veraltet", false, false, src)
	old := answer(t, pool, f.kb, f.bob, "negative", "outdated", "", true, false, src)
	exec(t, pool, `UPDATE messages SET feedback_updated_at = now() - interval '20 days' WHERE id = $1::uuid`, old)
	answer(t, pool, f.kb, f.alice, "positive", "", "", false, false, "")
	answer(t, pool, f.kb, f.owner, "negative", "", "owner", true, false, src)  // owner: does not count
	answer(t, pool, f.kb, f.admin, "negative", "", "admin", true, false, src)  // KB admin: does not count
	answer(t, pool, f.kb, f.alice, "negative", "", "preview", true, true, src) // preview: does not count

	if err := putRating(ctx, pool, f.kb, f.alice, 4, nil); err != nil {
		t.Fatal(err)
	}
	comment := "Fördermittel fehlen"
	if err := putRating(ctx, pool, f.kb, f.bob, 2, &comment); err != nil {
		t.Fatal(err)
	}
	if err := putRating(ctx, pool, f.kb, f.owner, 5, nil); err != nil { // does not count
		t.Fatal(err)
	}

	sum, err := store.Summary(ctx, f.kb, kbfeedback.DefaultThresholds)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Rating.Count != 2 || sum.Rating.Average != 3 {
		t.Errorf("rating = %+v, want 2 ratings averaging 3", sum.Rating)
	}
	if sum.Answers.Positive != 1 || sum.Answers.Negative != 2 {
		t.Errorf("answers = %+v, want 1 positive, 2 negative", sum.Answers)
	}
	if sum.Open != 3 || sum.Overdue != 1 {
		t.Errorf("open = %d overdue = %d, want 3 and 1", sum.Open, sum.Overdue)
	}
	if len(sum.Causes) != 1 || sum.Causes[0].Negative != 2 || sum.Causes[0].Outdated != 2 {
		t.Errorf("causes = %+v, want Haushalt.pdf with 2 negative, 2 outdated", sum.Causes)
	}
}

// Oracle: the privacy rule — the question is shown only with the giver's
// consent, and an item id never contains a user id.
func TestItemsHideUnsharedQuestions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)

	shared := answer(t, pool, f.kb, f.alice, "negative", "wrong", "falsch", true, false, "")
	private := answer(t, pool, f.kb, f.bob, "negative", "wrong", "auch falsch", false, false, "")

	items, _, err := store.ListItems(ctx, f.kb, kbfeedback.ListQuery{State: kbfeedback.StateOpen, MaxOpenDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	for _, it := range items {
		if strings.Contains(it.ID, f.alice) || strings.Contains(it.ID, f.bob) {
			t.Errorf("item id %s leaks a user id", it.ID)
		}
		switch it.ID {
		case "a:" + shared:
			if it.Question == nil {
				t.Error("shared item lost its question")
			}
		case "a:" + private:
			if it.Question != nil {
				t.Error("unshared item shows its question")
			}
		}
	}
	d, err := store.Detail(ctx, f.kb, "a:"+private)
	if err != nil {
		t.Fatal(err)
	}
	if d.Answer != nil || d.Question != nil {
		t.Error("unshared detail shows question or answer")
	}
	if _, err := store.Detail(ctx, f.kb, "a:"+f.alice); !errors.Is(err, kbfeedback.ErrNotFound) {
		t.Errorf("detail of a non-item: %v, want ErrNotFound", err)
	}
}

// Oracle: Resolve closes the items of this topic only, returns their givers,
// and a changed rating reopens it.
func TestResolveAndReopen(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)
	other := newFixture(t, pool)

	a := answer(t, pool, f.kb, f.alice, "negative", "", "", false, false, "")
	foreign := answer(t, pool, other.kb, other.alice, "negative", "", "", false, false, "")
	comment := "zu wenig"
	if err := putRating(ctx, pool, f.kb, f.bob, 1, &comment); err != nil {
		t.Fatal(err)
	}
	items, _, err := store.ListItems(ctx, f.kb, kbfeedback.ListQuery{State: kbfeedback.StateOpen})
	if err != nil || len(items) != 2 {
		t.Fatalf("open items = %d (%v), want 2", len(items), err)
	}
	ids := []string{"a:" + a, "a:" + foreign}
	for _, it := range items {
		if it.Kind == "rating" {
			ids = append(ids, it.ID)
		}
	}
	res, err := store.Resolve(ctx, f.kb, f.owner, kbfeedback.ResolveInput{ItemIDs: ids, Action: "source_updated", Note: "neu"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 2 || len(res.Givers) != 2 {
		t.Errorf("resolved %d with %d givers, want 2 and 2 (the foreign item skipped)", res.Resolved, len(res.Givers))
	}
	sum, _ := store.Summary(ctx, f.kb, kbfeedback.DefaultThresholds)
	if sum.Open != 0 {
		t.Errorf("open after resolve = %d", sum.Open)
	}
	// RateIfAllowed needs an own ordinary chat of bob's.
	exec(t, pool, `INSERT INTO chats (kb_id, user_id) VALUES ($1::uuid, $2::uuid)`, f.kb, f.bob)
	if ok, err := store.RateIfAllowed(ctx, f.kb, f.bob, 2, &comment); err != nil || !ok {
		t.Fatalf("change rating: stored=%v err=%v", ok, err)
	}
	sum, _ = store.Summary(ctx, f.kb, kbfeedback.DefaultThresholds)
	if sum.Open != 1 {
		t.Errorf("open after a changed rating = %d, want 1", sum.Open)
	}
}

// Oracle: RemindInterval — a second reminder within a week is refused; the
// unrated list holds members who chatted, not the owner.
func TestRemindOncePerWeek(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)
	answer(t, pool, f.kb, f.alice, "positive", "", "", false, false, "")
	answer(t, pool, f.kb, f.owner, "positive", "", "", false, false, "")

	if _, err := store.MarkReminded(ctx, f.kb); err != nil {
		t.Fatal(err)
	}
	if _, err := store.MarkReminded(ctx, f.kb); !errors.Is(err, kbfeedback.ErrTooSoon) {
		t.Errorf("second reminder: %v, want ErrTooSoon", err)
	}
	users, err := store.UnratedUsers(ctx, f.kb, kbfeedback.DefaultThresholds.RatingMaxAgeDays)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0] != f.alice {
		t.Errorf("unrated = %v, want only alice", users)
	}
}

// Oracle: feedback from before migration 0040 has no feedback_updated_at.
// It is still listed (owners see old comments), dated by the answer, and
// counts toward the open/overdue numbers like any other.
func TestOldFeedbackWithoutTimestamp(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)

	old := answer(t, pool, f.kb, f.alice, "negative", "", "alter Kommentar", false, false, "")
	exec(t, pool, `UPDATE messages SET feedback_updated_at = NULL, created_at = now() - interval '30 days'
		WHERE id = $1::uuid`, old)

	items, _, err := store.ListItems(ctx, f.kb, kbfeedback.ListQuery{State: kbfeedback.StateOpen, MaxOpenDays: 14})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "a:"+old {
		t.Fatalf("items = %+v, want the old feedback", items)
	}
	if it := items[0]; it.Comment == nil || *it.Comment != "alter Kommentar" || !it.Overdue ||
		time.Since(it.CreatedAt) < 29*24*time.Hour {
		t.Errorf("item = %+v, want its comment, overdue, dated by the answer", it)
	}
	sum, err := store.Summary(ctx, f.kb, kbfeedback.DefaultThresholds)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Open != 1 || sum.Overdue != 1 {
		t.Errorf("open = %d overdue = %d, want 1 and 1", sum.Open, sum.Overdue)
	}
}

// Oracle: Resolve's contract — an item already resolved (another admin, a
// stale view) is skipped: its resolution stays and its giver is not told
// again; nothing left to resolve is ErrNotFound.
func TestResolveTwiceKeepsTheFirstResolution(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)
	a := answer(t, pool, f.kb, f.alice, "negative", "", "", false, false, "")

	if _, err := store.Resolve(ctx, f.kb, f.owner, kbfeedback.ResolveInput{ItemIDs: []string{"a:" + a}, Action: "source_updated"}); err != nil {
		t.Fatal(err)
	}
	var first string
	if err := pool.QueryRow(ctx, `SELECT feedback_resolution_id::text FROM messages WHERE id = $1::uuid`, a).Scan(&first); err != nil {
		t.Fatal(err)
	}
	res, err := store.Resolve(ctx, f.kb, f.owner, kbfeedback.ResolveInput{ItemIDs: []string{"a:" + a}, Action: "no_change"})
	if !errors.Is(err, kbfeedback.ErrNotFound) {
		t.Errorf("second resolve = %+v, %v; want ErrNotFound", res, err)
	}
	var now string
	if err := pool.QueryRow(ctx, `SELECT feedback_resolution_id::text FROM messages WHERE id = $1::uuid`, a).Scan(&now); err != nil {
		t.Fatal(err)
	}
	if now != first {
		t.Errorf("resolution changed from %s to %s", first, now)
	}
}

// Oracle: the KB usage counters (mig 0141 triggers) — every chat and every
// message of the topic counts, whoever wrote it, and a deleted chat keeps
// its counts. Three chats of a question and an answer each = 3 and 6.
func TestSummaryUsageCountsEveryoneAndKeepsDeleted(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)

	answer(t, pool, f.kb, f.alice, "positive", "", "", false, false, "")
	answer(t, pool, f.kb, f.owner, "negative", "", "", false, false, "")
	gone := answer(t, pool, f.kb, f.bob, "positive", "", "", false, false, "")
	exec(t, pool, `DELETE FROM chats WHERE id = (SELECT chat_id FROM messages WHERE id = $1::uuid)`, gone)

	sum, err := store.Summary(ctx, f.kb, kbfeedback.DefaultThresholds)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Usage.Chats != 3 || sum.Usage.Messages != 6 {
		t.Errorf("usage = %+v, want 3 chats, 6 messages", sum.Usage)
	}
}
