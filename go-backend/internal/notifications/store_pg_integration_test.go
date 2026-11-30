//go:build integration

// Integration tests for migration 0113 and the notifications store.
//
// Oracle: the contract (docs/api-contracts/notifications.md) checked against
// raw SQL on the rows — coalescing keeps one unread row per key and sums its
// count, "off" writes nothing, a broadcast key fans out once, read state and
// counts follow the rows, paging returns every row exactly once, and the
// retention sweep deletes only old rows. Requires a live main Postgres;
// skipped when DB_* env is unset. Every test creates its own users and
// removes them (and their rows, by FK) afterwards.

package notifications_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/notifications"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("notifications tests require DB_* env (main Postgres)")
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

func makeUser(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	ctx := context.Background()
	id := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, username, password_hash, first_name, last_name, email)
		VALUES ($1, $2, 'x', 'Test', 'User', NULLIF($3, ''))`, id, "notif-"+id[:8], email); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id) }) //nolint:errcheck
	return id
}

func rowCount(t *testing.T, pool *pgxpool.Pool, userID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM notifications WHERE user_id = $1`, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateCoalescesAndRespectsOff(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	b := makeUser(t, pool, "")
	if err := s.SetPreferences(ctx, b, []notifications.Preference{{Type: notifications.TypeIngestCompleted, Delivery: notifications.DeliveryOff}}); err != nil {
		t.Fatal(err)
	}
	ev := func(file string) notifications.Event {
		return notifications.Event{Type: notifications.TypeIngestCompleted, CoalesceKey: "ingest:kb1",
			Data: map[string]any{"kbTitle": "K", "fileName": file}}
	}
	first := ev("a.pdf")
	got, err := s.Create(ctx, first, []string{a, b})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserID != a || !got[0].Inserted || got[0].Delivery != notifications.DeliveryInApp {
		t.Fatalf("first create: %+v", got)
	}
	if _, ok := first.Data["count"]; ok {
		t.Fatal("Create wrote into the caller's data map")
	}
	if rowCount(t, pool, b) != 0 {
		t.Fatal("delivery off still wrote a row")
	}
	got, err = s.Create(ctx, ev("b.pdf"), []string{a})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Inserted || got[0].ID == "" {
		t.Fatalf("second create should coalesce: %+v", got)
	}
	if rowCount(t, pool, a) != 1 {
		t.Fatal("coalesced event added a row")
	}
	if c, _ := got[0].Data["count"].(float64); c != 2 {
		t.Fatalf("count = %v, want 2", got[0].Data["count"])
	}
	if _, ok := got[0].Data["fileName"]; ok {
		t.Fatal("fileName kept on a coalesced entry")
	}
	// Once read, the next event starts a new entry.
	if err := s.SetRead(ctx, a, got[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, ev("c.pdf"), []string{a}); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, pool, a) != 2 {
		t.Fatal("event after read did not start a new entry")
	}
	// Marking the old one unread again would make two unread entries with
	// one key: the store refuses with ErrSuperseded and keeps it read.
	if err := s.SetRead(ctx, a, got[0].ID, false); err != notifications.ErrSuperseded {
		t.Fatalf("mark superseded entry unread: %v, want ErrSuperseded", err)
	}
	u, err := s.Unread(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if u.Count != 1 {
		t.Fatalf("unread = %+v, want count 1", u)
	}
	// A malformed recipient never reaches SQL through the service, but the
	// store must also skip unknown users rather than fail on the FK.
	if got, err := s.Create(ctx, ev("d.pdf"), []string{uuid.NewString()}); err != nil || len(got) != 0 {
		t.Fatalf("unknown user: %v %+v", err, got)
	}
}

func TestUnreadCountsAndReadAll(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	for _, typ := range []notifications.Type{notifications.TypeKBShared, notifications.TypeIngestFailed, notifications.TypeAnnouncement} {
		if _, err := s.Create(ctx, notifications.Event{Type: typ, Data: map[string]any{"x": 1}}, []string{a}); err != nil {
			t.Fatal(err)
		}
	}
	u, err := s.Unread(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if u.Count != 2 || u.Announcements != 1 {
		t.Fatalf("unread = %+v, want {2 1}", u)
	}
	c, err := s.Counts(ctx, a, true)
	if err != nil {
		t.Fatal(err)
	}
	if c.All != 3 || c.Shares != 1 || c.Processing != 1 || c.Announcements != 1 || c.Topics != 0 {
		t.Fatalf("counts = %+v", c)
	}
	if n, err := s.ReadAll(ctx, a, notifications.CategoryShares); err != nil || n != 1 {
		t.Fatalf("read-all shares: %d %v", n, err)
	}
	if n, err := s.ReadAll(ctx, a, ""); err != nil || n != 2 {
		t.Fatalf("read-all: %d %v", n, err)
	}
	if u, _ := s.Unread(ctx, a); u != (notifications.Unread{}) {
		t.Fatalf("after read-all: %+v", u)
	}
}

func TestListPagingAndOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	other := makeUser(t, pool, "")
	for i := 0; i < 7; i++ {
		if _, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared, Data: map[string]any{"i": i}}, []string{a}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	var cursor *notifications.Cursor
	var last time.Time
	for pages := 0; ; pages++ {
		items, next, err := s.List(ctx, a, notifications.ListQuery{Limit: 3, Before: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range items {
			if seen[n.ID] {
				t.Fatalf("%s listed twice", n.ID)
			}
			if !last.IsZero() && n.CreatedAt.After(last) {
				t.Fatal("not newest first")
			}
			seen[n.ID] = true
			last = n.CreatedAt
		}
		if next == "" {
			break
		}
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		if cursor, err = notifications.DecodeCursor(next); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 7 {
		t.Fatalf("listed %d of 7", len(seen))
	}
	var any string
	for id := range seen {
		any = id
		break
	}
	if _, err := s.Get(ctx, other, any); err != notifications.ErrNotFound {
		t.Fatalf("foreign get: %v", err)
	}
	if err := s.SetRead(ctx, other, any, true); err != notifications.ErrNotFound {
		t.Fatalf("foreign read: %v", err)
	}
	if err := s.Delete(ctx, other, any); err != notifications.ErrNotFound {
		t.Fatalf("foreign delete: %v", err)
	}
	if err := s.Delete(ctx, a, any); err != nil {
		t.Fatal(err)
	}
}

func TestBroadcastOncePerKey(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "a@example.org")
	off := makeUser(t, pool, "")
	if err := s.SetPreferences(ctx, a, []notifications.Preference{{Type: notifications.TypeRelease, Delivery: notifications.DeliveryEmail}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPreferences(ctx, off, []notifications.Preference{{Type: notifications.TypeRelease, Delivery: notifications.DeliveryOff}}); err != nil {
		t.Fatal(err)
	}
	key := "release:test-" + uuid.NewString()
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, key) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1`, key)                                                      //nolint:errcheck
	})
	res, err := s.Broadcast(ctx, key, notifications.TypeRelease, map[string]any{"version": "v0.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if res.BroadcastID == "" || res.Recipients < 1 {
		t.Fatalf("first broadcast: %+v", res)
	}
	if rowCount(t, pool, a) != 1 || rowCount(t, pool, off) != 0 {
		t.Fatal("broadcast rows wrong: want one for a, none for the user with delivery off")
	}
	n, err := s.GetByBroadcast(ctx, a, res.BroadcastID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, id := range res.EmailNotificationIDs {
		found = found || id == n.ID
	}
	if !found {
		t.Fatal("e-mail recipient not reported")
	}
	// Unconfirmed address: the job gets none (double opt-in).
	j, err := s.LoadEmailJob(ctx, n.ID)
	if err != nil || j.Email != "" || j.Delivery != notifications.DeliveryEmail {
		t.Fatalf("email job: %+v %v", j, err)
	}
	again, err := s.Broadcast(ctx, key, notifications.TypeRelease, nil)
	if err != nil || again.BroadcastID != "" {
		t.Fatalf("second broadcast of the key: %+v %v", again, err)
	}
	if rowCount(t, pool, a) != 1 {
		t.Fatal("key broadcast twice")
	}
}

func TestPreferencesDefaultsAndPrune(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	prefs, err := s.Preferences(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(prefs) != len(notifications.AllTypes) {
		t.Fatalf("%d preferences, want %d", len(prefs), len(notifications.AllTypes))
	}
	for _, p := range prefs {
		if p.Delivery != notifications.DefaultDelivery {
			t.Fatalf("default for %s = %s", p.Type, p.Delivery)
		}
	}
	if _, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared}, []string{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared}, []string{a}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE notifications SET created_at = now() - interval '91 days'
		WHERE id = (SELECT id FROM notifications WHERE user_id = $1 LIMIT 1)`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(ctx, time.Now().Add(-notifications.Retention)); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, pool, a) != 1 {
		t.Fatal("prune did not keep exactly the recent entry")
	}
}

func TestEmailVerificationDoubleOptIn(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "a@example.org")
	st, err := s.EmailState(ctx, a)
	if err != nil || st.Email != "a@example.org" || st.Verified {
		t.Fatalf("initial state (account address, unconfirmed): %+v %v", st, err)
	}
	if err := s.StartVerification(ctx, a, st.Email, "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "b@example.org", "hash2"); err != notifications.ErrTooSoon {
		t.Fatalf("resend within cooldown, even to another address: %v", err)
	}
	if ok, err := s.ConfirmVerification(ctx, a, "wrong"); err != nil || ok {
		t.Fatalf("wrong token confirmed: %v %v", ok, err)
	}
	if ok, err := s.ConfirmVerification(ctx, a, "hash1"); err != nil || !ok {
		t.Fatalf("right token: %v %v", ok, err)
	}
	if ok, _ := s.ConfirmVerification(ctx, a, "hash1"); ok {
		t.Fatal("a used token confirmed twice")
	}
	if st, _ := s.EmailState(ctx, a); !st.Verified {
		t.Fatal("not verified after confirm")
	}
	created, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared}, []string{a})
	if err != nil || len(created) != 1 {
		t.Fatal(err)
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "a@example.org" {
		t.Fatalf("job address = %q", j.Email)
	}
	// The confirmed notification address stays when the account's changes.
	if _, err := pool.Exec(ctx, `UPDATE users SET email = 'new@example.org' WHERE id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.EmailState(ctx, a); st.Email != "a@example.org" || !st.Verified {
		t.Fatalf("after account change: %+v", st)
	}
	// A link to another address replaces it: unconfirmed, no mail, and the
	// earlier token is gone.
	if _, err := pool.Exec(ctx, `UPDATE notification_email_verifications SET sent_at = now() - interval '2 minutes' WHERE user_id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "c@example.org", "hash3"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.EmailState(ctx, a); st.Email != "c@example.org" || st.Verified {
		t.Fatalf("after a new link: %+v", st)
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "" {
		t.Fatalf("job address while unconfirmed = %q, want none", j.Email)
	}
	if ok, _ := s.ConfirmVerification(ctx, a, "hash3"); !ok {
		t.Fatal("new link not confirmed")
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "c@example.org" {
		t.Fatalf("job address = %q, want the new one", j.Email)
	}

	// A user without an account address has none until they enter one.
	b := makeUser(t, pool, "")
	if st, _ := s.EmailState(ctx, b); st.Email != "" || st.Verified {
		t.Fatalf("no address: %+v", st)
	}
}
