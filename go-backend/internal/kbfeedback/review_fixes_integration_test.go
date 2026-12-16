//go:build integration

package kbfeedback_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/kbfeedback"
	"github.com/justrag/go-backend/internal/notifications"
)

func insertUserWithRole(t *testing.T, pool *pgxpool.Pool, prefix, sysRole string) string {
	t.Helper()
	id := insertUser(t, pool, prefix)
	exec(t, pool, `UPDATE users SET role = $2 WHERE id = $1::uuid`, id, sysRole)
	return id
}

// Oracle: kbaccess.EffectiveRole — a superadmin is owner of every topic and
// a system admin admin of every public or shared one, member row or not: a lower row
// (the view row a join writes) does not demote them. The package's counting rule leaves out
// exactly the people whose effective role is admin or owner, for ratings,
// answer feedback, reminders and the per-user check alike.
func TestImplicitManagersDoNotCount(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	th := kbfeedback.DefaultThresholds

	f := newFixture(t, pool) // private topic
	super := insertUserWithRole(t, pool, "fb-super", "superadmin")
	sysadmin := insertUserWithRole(t, pool, "fb-sysadmin", "admin")
	answer(t, pool, f.kb, super, "negative", "", "", false, false, "")
	if err := putRating(ctx, pool, f.kb, super, 1, nil); err != nil {
		t.Fatal(err)
	}
	if err := putRating(ctx, pool, f.kb, f.alice, 4, nil); err != nil {
		t.Fatal(err)
	}
	sum, err := store.Summary(ctx, f.kb, th)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Rating.Count != 1 || sum.Answers.Negative != 0 {
		t.Errorf("private topic: rating %+v, answers %+v — the superadmin counted", sum.Rating, sum.Answers)
	}
	if ok, err := store.FeedbackCounts(ctx, f.kb, super); err != nil || ok {
		t.Errorf("FeedbackCounts(superadmin) = %v, %v; want false", ok, err)
	}
	if mine, err := store.GetRating(ctx, f.kb, super, th.RatingMaxAgeDays); err != nil || mine.Counts {
		t.Errorf("GetRating(superadmin).Counts = %+v, %v; want false", mine, err)
	}
	if users, err := store.UnratedUsers(ctx, f.kb, th.RatingMaxAgeDays); err != nil || len(users) != 0 {
		t.Errorf("unrated = %v, %v; want none (alice rated, the superadmin does not count)", users, err)
	}

	pub := newFixture(t, pool)
	exec(t, pool, `UPDATE knowledge_bases SET visibility = 'public', is_published = true WHERE id = $1::uuid`, pub.kb)
	exec(t, pool, `UPDATE kb_members SET role = 'admin' WHERE kb_id = $1::uuid AND role = 'owner'`, pub.kb)
	viewerAdmin := insertUserWithRole(t, pool, "fb-viewadmin", "admin")
	exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'view')`, pub.kb, viewerAdmin)
	for _, u := range []string{sysadmin, viewerAdmin} {
		answer(t, pool, pub.kb, u, "negative", "", "", false, false, "")
		if err := putRating(ctx, pool, pub.kb, u, 2, nil); err != nil {
			t.Fatal(err)
		}
	}
	sum, err = store.Summary(ctx, pub.kb, th)
	if err != nil {
		t.Fatal(err)
	}
	// Both system admins are admins of the public topic — the one who joined
	// (a view row) too — so neither counts.
	if sum.Rating.Count != 0 || sum.Answers.Negative != 0 {
		t.Errorf("public topic: rating %+v, answers %+v; want none (both run the topic)", sum.Rating, sum.Answers)
	}
	if ok, _ := store.FeedbackCounts(ctx, pub.kb, sysadmin); ok {
		t.Error("a system admin counts on a public topic")
	}
	if ok, _ := store.FeedbackCounts(ctx, pub.kb, viewerAdmin); ok {
		t.Error("a system admin who joined (view membership) counts on a public topic")
	}
	// The private fixture topic has members besides its owner, so it is
	// shared: a system admin holds the admin rung there too. Once nobody
	// shares it, EffectiveRole gives them nothing and they count.
	if ok, _ := store.FeedbackCounts(ctx, f.kb, sysadmin); ok {
		t.Error("a system admin counts on a shared private topic")
	}
	exec(t, pool, `DELETE FROM kb_members WHERE kb_id = $1::uuid AND role <> 'owner'`, f.kb)
	if ok, _ := store.FeedbackCounts(ctx, f.kb, sysadmin); !ok {
		t.Error("a system admin does not count on a private topic nobody shares (EffectiveRole gives them nothing there)")
	}
}

// Oracle: Thresholds.RatingMaxAgeDays — an older rating no longer counts, so
// its author is unrated again: asked by reminders, shown the rating as not
// current (with the old stars to start from), and counted once renewed.
func TestExpiredRatingIsRenewable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	th := kbfeedback.DefaultThresholds
	f := newFixture(t, pool)
	answer(t, pool, f.kb, f.alice, "positive", "", "", false, false, "")
	comment := "gut"
	if err := putRating(ctx, pool, f.kb, f.alice, 4, &comment); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `UPDATE kb_ratings SET updated_at = now() - make_interval(days => $2 + 1)
		WHERE kb_id = $1::uuid`, f.kb, th.RatingMaxAgeDays)

	mine, err := store.GetRating(ctx, f.kb, f.alice, th.RatingMaxAgeDays)
	if err != nil {
		t.Fatal(err)
	}
	if mine.Current || mine.Stars == nil || *mine.Stars != 4 || mine.Comment == nil || *mine.Comment != "gut" {
		t.Errorf("expired rating = %+v; want not current, with the old stars and comment", mine)
	}
	if users, _ := store.UnratedUsers(ctx, f.kb, th.RatingMaxAgeDays); len(users) != 1 || users[0] != f.alice {
		t.Errorf("unrated = %v; want alice, whose rating expired", users)
	}
	if sum, _ := store.Summary(ctx, f.kb, th); sum.Rating.Count != 0 {
		t.Errorf("summary counts an expired rating: %+v", sum.Rating)
	}

	if ok, err := store.RateIfAllowed(ctx, f.kb, f.alice, 5, &comment); err != nil || !ok {
		t.Fatalf("renew rating: stored=%v err=%v", ok, err)
	}
	if mine, _ := store.GetRating(ctx, f.kb, f.alice, th.RatingMaxAgeDays); !mine.Current {
		t.Errorf("renewed rating is not current: %+v", mine)
	}
	if users, _ := store.UnratedUsers(ctx, f.kb, th.RatingMaxAgeDays); len(users) != 0 {
		t.Errorf("unrated after renewal = %v", users)
	}
}

// Oracle: the counting rules (see TestSummaryCountsOnlyTheGroup), written
// out per topic — Counts answers several topics at once with the numbers
// each would get alone, and a topic without any feedback gets zeros.
func TestCountsBatchesTopics(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	a, b, empty := newFixture(t, pool), newFixture(t, pool), newFixture(t, pool)
	comment := "fehlt"
	for _, r := range []struct {
		kb, user string
		stars    int
	}{{a.kb, a.alice, 5}, {a.kb, a.bob, 3}, {b.kb, b.alice, 2}, {a.kb, a.owner, 1}} {
		var c *string
		if r.stars <= 3 {
			c = &comment
		}
		if err := putRating(ctx, pool, r.kb, r.user, r.stars, c); err != nil {
			t.Fatal(err)
		}
	}
	answer(t, pool, b.kb, b.bob, "negative", "", "", false, false, "")

	got, err := store.Counts(ctx, []string{a.kb, b.kb, empty.kb}, kbfeedback.DefaultThresholds)
	if err != nil {
		t.Fatal(err)
	}
	if c := got[a.kb]; c.Rating.Count != 2 || c.Rating.Average != 4 || c.Rating.Distribution != [5]int{0, 0, 1, 0, 1} || c.Open != 1 {
		t.Errorf("topic a = %+v; want 2 ratings (5, 3) averaging 4, one open (the 3 with a comment)", c)
	}
	if c := got[b.kb]; c.Rating.Count != 1 || c.Rating.Average != 2 || c.Open != 2 {
		t.Errorf("topic b = %+v; want one rating of 2, two open (rating + negative answer)", c)
	}
	if c, ok := got[empty.kb]; !ok || c.Rating.Count != 0 || c.Open != 0 {
		t.Errorf("empty topic = %+v (present %v); want zeros", c, ok)
	}
}

// Oracle: ItemDetail.RelatedOpen's doc — at most MaxResolveItems-1 ids, so
// the item and every related one fit the resolve call's limit.
func TestRelatedOpenFitsOneResolve(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)
	src := `[{"index":1,"fileId":"22222222-2222-2222-2222-222222222222","fileName":"Plan.pdf"}]`
	first := answer(t, pool, f.kb, f.alice, "negative", "", "", false, false, src)
	exec(t, pool, `
		INSERT INTO messages (chat_id, role, content, sources, feedback, feedback_updated_at)
		SELECT m.chat_id, 'ai', 'x', m.sources, 'negative', now() FROM messages m, generate_series(1, $2) g
		WHERE m.id = $1::uuid`, first, kbfeedback.MaxResolveItems+5)

	d, err := store.Detail(ctx, f.kb, "a:"+first)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.RelatedOpen) != kbfeedback.MaxResolveItems-1 {
		t.Fatalf("related = %d, want %d", len(d.RelatedOpen), kbfeedback.MaxResolveItems-1)
	}
	res, err := store.Resolve(ctx, f.kb, f.owner, kbfeedback.ResolveInput{
		ItemIDs: append([]string{"a:" + first}, d.RelatedOpen...), Action: "no_change",
	})
	if err != nil || res.Resolved != kbfeedback.MaxResolveItems {
		t.Errorf("resolve item + related = %+v, %v; want %d resolved", res, err, kbfeedback.MaxResolveItems)
	}
}

// copiedContents rates messageID with a chat copy and returns the contents
// of the frozen transcript, oldest first.
func copiedContents(t *testing.T, pool *pgxpool.Pool, messageID, chatID, userID string) []string {
	t.Helper()
	ctx := context.Background()
	rating := "negative"
	if err := chat.NewStore(pool).UpdateMessageFeedback(ctx, messageID, chatID, userID, chat.FeedbackInput{
		Rating: &rating, CopyChat: true,
	}); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT payload FROM kb_feedback_snapshots WHERE message_id = $1 AND NOT technical`,
		messageID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var copy struct{ Messages []struct{ Content string } }
	if err := json.Unmarshal(raw, &copy); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(copy.Messages))
	for _, m := range copy.Messages {
		out = append(out, m.Content)
	}
	return out
}

// insertMessage adds a message at a fixed offset from now (seconds), so the
// chronological order is explicit.
func insertMessage(t *testing.T, pool *pgxpool.Pool, chatID, role, content string, parent *string, at int) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO messages (chat_id, role, content, parent_message_id, created_at)
		VALUES ($1::uuid, $2, $3, $4::uuid, now() + make_interval(secs => $5)) RETURNING id::text`,
		chatID, role, content, parent, at).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func newChat(t *testing.T, pool *pgxpool.Pool, kbID, userID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO chats (kb_id, user_id) VALUES ($1::uuid, $2::uuid) RETURNING id::text`, kbID, userID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Oracle: the conversation view (getPathToRoot in web/src/utils/messageTree.ts)
// shows a message with its ancestors only, following parent pointers. A
// frozen copy holds the same messages: never a sibling version, never another
// branch's turns, and for parentless messages the rated one alone — the view
// opens such a chat on its newest leaf and shows that message by itself
// (web/src/utils/messageTree.test.ts pins the view's side of this fixture).
func TestFrozenCopyFollowsTheRatedBranch(t *testing.T) {
	pool := testPool(t)
	f := newFixture(t, pool)
	str := func(s string) *string { return &s }
	equal := func(a, b []string) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

	t.Run("a root answer in a threaded chat is copied alone", func(t *testing.T) {
		c := newChat(t, pool, f.kb, f.alice)
		q := insertMessage(t, pool, c, "user", "Q1 secret branch", nil, 0)
		insertMessage(t, pool, c, "ai", "A1 secret branch", str(q), 1)
		root := insertMessage(t, pool, c, "ai", "Root answer", nil, 2)
		if got := copiedContents(t, pool, root, c, f.alice); !equal(got, []string{"Root answer"}) {
			t.Errorf("copy = %q; want the root answer alone", got)
		}
	})
	t.Run("a sibling version is left out", func(t *testing.T) {
		c := newChat(t, pool, f.kb, f.alice)
		q := insertMessage(t, pool, c, "user", "Q", nil, 0)
		insertMessage(t, pool, c, "ai", "A old version", str(q), 1)
		a2 := insertMessage(t, pool, c, "ai", "A new version", str(q), 2)
		if got := copiedContents(t, pool, a2, c, f.alice); !equal(got, []string{"Q", "A new version"}) {
			t.Errorf("copy = %q; want Q and the rated version", got)
		}
	})
	t.Run("an unthreaded alternating chat copies the answer alone", func(t *testing.T) {
		c := newChat(t, pool, f.kb, f.alice)
		insertMessage(t, pool, c, "user", "Q1", nil, 0)
		insertMessage(t, pool, c, "ai", "A1", nil, 1)
		insertMessage(t, pool, c, "user", "Q2", nil, 2)
		a2 := insertMessage(t, pool, c, "ai", "A2", nil, 3)
		if got := copiedContents(t, pool, a2, c, f.alice); !equal(got, []string{"A2"}) {
			t.Errorf("copy = %q; want the rated answer alone, as the view shows it", got)
		}
	})
	t.Run("an unthreaded chat with two answers in a row copies the answer alone", func(t *testing.T) {
		c := newChat(t, pool, f.kb, f.alice)
		insertMessage(t, pool, c, "user", "Q1", nil, 0)
		insertMessage(t, pool, c, "ai", "A1 other version", nil, 1)
		a := insertMessage(t, pool, c, "ai", "A1 rated", nil, 2)
		if got := copiedContents(t, pool, a, c, f.alice); !equal(got, []string{"A1 rated"}) {
			t.Errorf("copy = %q; want the rated answer alone", got)
		}
	})
}

// Oracle: the technical-report detail's doc — one page of reports at a time,
// newest first, and a cursor that continues without gaps or repeats until
// every report of the group was listed.
func TestTechDetailIsPaged(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	var group string
	if err := pool.QueryRow(ctx, `INSERT INTO tech_report_groups (kind, model) VALUES ('other', 'paging-test') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { exec(t, pool, `DELETE FROM tech_report_groups WHERE id = $1::uuid`, group) })
	const total = 120
	exec(t, pool, `
		WITH ids AS (SELECT gen_random_uuid() AS id, g FROM generate_series(1, $2) g),
		snaps AS (
			INSERT INTO kb_feedback_snapshots (message_id, technical, payload, created_at)
			SELECT id, true, '{}'::jsonb, now() - make_interval(secs => g / 3) FROM ids RETURNING message_id)
		INSERT INTO tech_reports (message_id, group_id) SELECT message_id, $1::uuid FROM snaps`, group, total)
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM kb_feedback_snapshots s USING tech_reports r
			WHERE r.message_id = s.message_id AND r.group_id = $1::uuid`, group)
	})

	h := kbfeedback.NewAdditionalHandler(kbfeedback.NewStore(pool), func(context.Context, []notifications.Created) {})
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		r := httptest.NewRequest(http.MethodGet, "/?cursor="+cursor, nil)
		r.SetPathValue("groupId", group)
		w := httptest.NewRecorder()
		h.TechDetail(w, r)
		var page struct {
			Reports []struct {
				ID         string
				ReportedAt string
			}
			NextCursor string
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("detail: %d %s", w.Code, w.Body)
		}
		pages++
		if len(page.Reports) > 50 {
			t.Fatalf("page %d holds %d reports, want at most 50", pages, len(page.Reports))
		}
		for _, rep := range page.Reports {
			if seen[rep.ID] {
				t.Fatalf("report %s listed twice", rep.ID)
			}
			seen[rep.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != total || pages != 3 {
		t.Errorf("listed %d reports on %d pages; want %d on 3", len(seen), pages, total)
	}
}

// Oracle: kbaccess.RequiresJoin — on a published public topic only a member
// may rate it: someone who chatted there and left is told to join, and the
// reminder skips them; a staged topic needs no join.
func TestRatingOnPublicTopicNeedsJoin(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	days := kbfeedback.DefaultThresholds.RatingMaxAgeDays

	pub := newFixture(t, pool)
	exec(t, pool, `UPDATE knowledge_bases SET visibility = 'public', is_published = true WHERE id = $1::uuid`, pub.kb)
	exec(t, pool, `UPDATE kb_members SET role = 'admin' WHERE kb_id = $1::uuid AND role = 'owner'`, pub.kb)
	left := insertUser(t, pool, "fb-left")
	answer(t, pool, pub.kb, left, "positive", "", "", false, false, "")
	answer(t, pool, pub.kb, pub.alice, "positive", "", "", false, false, "")

	if mine, err := store.GetRating(ctx, pub.kb, left, days); err != nil || !mine.JoinRequired {
		t.Fatalf("GetRating(not joined) = %+v, %v; want JoinRequired", mine, err)
	}
	if mine, err := store.GetRating(ctx, pub.kb, pub.alice, days); err != nil || mine.JoinRequired {
		t.Fatalf("GetRating(member) = %+v, %v; want no join", mine, err)
	}
	users, err := store.UnratedUsers(ctx, pub.kb, days)
	if err != nil || len(users) != 1 || users[0] != pub.alice {
		t.Fatalf("unrated = %v, %v; want only the member alice", users, err)
	}

	exec(t, pool, `UPDATE knowledge_bases SET is_published = false WHERE id = $1::uuid`, pub.kb)
	if mine, err := store.GetRating(ctx, pub.kb, left, days); err != nil || mine.JoinRequired {
		t.Fatalf("GetRating(staged) = %+v, %v; want no join", mine, err)
	}
}

// Oracle: RateIfAllowed's doc — the rating is stored only for someone with
// an own non-preview chat in the topic, in the same statement.
func TestRateIfAllowedNeedsUse(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	f := newFixture(t, pool)

	answer(t, pool, f.kb, f.bob, "positive", "", "", false, true, "") // a preview chat only
	for _, u := range []string{f.alice, f.bob} {
		if ok, err := store.RateIfAllowed(ctx, f.kb, u, 4, nil); err != nil || ok {
			t.Fatalf("RateIfAllowed(no own chat) = %v, %v; want refused", ok, err)
		}
	}
	answer(t, pool, f.kb, f.alice, "positive", "", "", false, false, "")
	if ok, err := store.RateIfAllowed(ctx, f.kb, f.alice, 4, nil); err != nil || !ok {
		t.Fatalf("RateIfAllowed(after a chat) = %v, %v; want stored", ok, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM kb_ratings WHERE kb_id = $1::uuid`, f.kb).Scan(&n); err != nil || n != 1 {
		t.Fatalf("ratings = %d, %v; want only alice's", n, err)
	}
}

// Oracle: mayRateSQL — the write itself refuses someone who left a
// published public topic, whatever their chats there.
func TestRateIfAllowedNeedsJoin(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	pub := newFixture(t, pool)
	exec(t, pool, `UPDATE knowledge_bases SET visibility = 'public', is_published = true WHERE id = $1::uuid`, pub.kb)
	exec(t, pool, `UPDATE kb_members SET role = 'admin' WHERE kb_id = $1::uuid AND role = 'owner'`, pub.kb)
	left := insertUser(t, pool, "fb-left2")
	answer(t, pool, pub.kb, left, "positive", "", "", false, false, "")
	if ok, err := store.RateIfAllowed(ctx, pub.kb, left, 5, nil); err != nil || ok {
		t.Fatalf("RateIfAllowed(not joined) = %v, %v; want refused", ok, err)
	}
	answer(t, pool, pub.kb, pub.alice, "positive", "", "", false, false, "")
	if ok, err := store.RateIfAllowed(ctx, pub.kb, pub.alice, 5, nil); err != nil || !ok {
		t.Fatalf("RateIfAllowed(member) = %v, %v; want stored", ok, err)
	}
}

// Oracle: kbaccess.StagedReadOnly, mirrored by stagedReadOnlySQL — while a
// public topic is staged, its self-joined reader with chats there cannot
// rate it (RateIfAllowed refuses, GetRating says why, no reminder), an
// explicit viewer and a self-joined system admin can; publishing again lifts
// the refusal.
func TestRatingRefusesStagedSelfJoin(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbfeedback.NewStore(pool)
	days := kbfeedback.DefaultThresholds.RatingMaxAgeDays

	pub := newFixture(t, pool)
	exec(t, pool, `UPDATE knowledge_bases SET visibility = 'public', is_published = true WHERE id = $1::uuid`, pub.kb)
	exec(t, pool, `UPDATE kb_members SET role = 'admin' WHERE kb_id = $1::uuid AND role = 'owner'`, pub.kb)
	reader := insertUser(t, pool, "fb-staged-reader")
	sysadmin := insertUserWithRole(t, pool, "fb-staged-sysadmin", "admin")
	for _, u := range []string{reader, sysadmin} {
		exec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES ($1::uuid, $2::uuid, 'view', true)`, pub.kb, u)
		answer(t, pool, pub.kb, u, "positive", "", "", false, false, "")
	}
	answer(t, pool, pub.kb, pub.alice, "positive", "", "", false, false, "")
	exec(t, pool, `UPDATE knowledge_bases SET is_published = false WHERE id = $1::uuid`, pub.kb)

	if mine, err := store.GetRating(ctx, pub.kb, reader, days); err != nil || !mine.NotPublishedReadOnly {
		t.Fatalf("GetRating(staged reader) = %+v, %v; want NotPublishedReadOnly", mine, err)
	}
	if ok, err := store.RateIfAllowed(ctx, pub.kb, reader, 4, nil); err != nil || ok {
		t.Fatalf("RateIfAllowed(staged reader) = %v, %v; want refused", ok, err)
	}
	users, err := store.UnratedUsers(ctx, pub.kb, days)
	if err != nil || slices.Contains(users, reader) {
		t.Fatalf("unrated = %v, %v; want no staged reader", users, err)
	}
	if mine, err := store.GetRating(ctx, pub.kb, pub.alice, days); err != nil || mine.NotPublishedReadOnly {
		t.Fatalf("GetRating(explicit member) = %+v, %v; want not read-only", mine, err)
	}
	if ok, err := store.RateIfAllowed(ctx, pub.kb, pub.alice, 4, nil); err != nil || !ok {
		t.Fatalf("RateIfAllowed(explicit member) = %v, %v; want stored", ok, err)
	}
	if mine, err := store.GetRating(ctx, pub.kb, sysadmin, days); err != nil || mine.NotPublishedReadOnly {
		t.Fatalf("GetRating(system admin) = %+v, %v; want not read-only", mine, err)
	}

	exec(t, pool, `UPDATE knowledge_bases SET is_published = true WHERE id = $1::uuid`, pub.kb)
	if ok, err := store.RateIfAllowed(ctx, pub.kb, reader, 4, nil); err != nil || !ok {
		t.Fatalf("RateIfAllowed(published again) = %v, %v; want stored", ok, err)
	}
}
