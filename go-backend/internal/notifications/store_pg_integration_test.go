//go:build integration

// Integration tests for migration 0109 and the notifications store.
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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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
	def := makeUser(t, pool, "def@example.org")
	off := makeUser(t, pool, "")
	// a chose e-mail; def never set the type, so it defaults to in-app.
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
	// A user who never chose e-mail gets the entry but no mail.
	if rowCount(t, pool, def) != 1 {
		t.Fatal("broadcast row missing for the user on the default delivery")
	}
	nd, err := s.GetByBroadcast(ctx, def, res.BroadcastID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range res.EmailNotificationIDs {
		if id == nd.ID {
			t.Fatal("e-mail queued for a user who never chose e-mail")
		}
	}
	// The job carries the account address as it is.
	var want string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(email, '') FROM users WHERE id = $1`, a).Scan(&want); err != nil {
		t.Fatal(err)
	}
	j, err := s.LoadEmailJob(ctx, n.ID)
	if err != nil || j.Email != want || j.Delivery != notifications.DeliveryEmail {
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
	// In-app-only types have no delivery choice, so they get no preference.
	want := 0
	for _, typ := range notifications.AllTypes {
		if !typ.InAppOnly() {
			want++
		}
	}
	if len(prefs) != want {
		t.Fatalf("%d preferences, want %d", len(prefs), want)
	}
	for _, p := range prefs {
		if p.Delivery != p.Type.DefaultDelivery() {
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

// Oracle: users.email after each step. A change takes effect only through
// the latest link's token, within its TTL, once, and only for a local account.
func TestEmailChangeConfirmation(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "a@example.org")
	accountEmail := func(id string) string {
		var e string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(email, '') FROM users WHERE id = $1`, id).Scan(&e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	st, err := s.EmailState(ctx, a)
	if err != nil || st != (notifications.EmailState{Email: "a@example.org", Changeable: true}) {
		t.Fatalf("initial state: %+v %v", st, err)
	}
	// The account address gets notification mail without any link.
	created, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared}, []string{a})
	if err != nil || len(created) != 1 {
		t.Fatal(err)
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "a@example.org" {
		t.Fatalf("job address = %q", j.Email)
	}
	if err := s.StartVerification(ctx, a, "b@example.org", "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "c@example.org", "hash2"); err != notifications.ErrTooSoon {
		t.Fatalf("resend within cooldown: %v", err)
	}
	if st, _ := s.EmailState(ctx, a); st.Pending != "b@example.org" || st.Email != "a@example.org" {
		t.Fatalf("pending state: %+v", st)
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "a@example.org" {
		t.Fatalf("job address while a change is pending = %q, want the current one", j.Email)
	}
	if ok, err := s.ConfirmEmailChange(ctx, a, "wrong"); err != nil || ok || accountEmail(a) != "a@example.org" {
		t.Fatalf("wrong token: %v %v", ok, err)
	}
	if ok, err := s.ConfirmEmailChange(ctx, a, "hash1"); err != nil || !ok {
		t.Fatalf("right token: %v %v", ok, err)
	}
	if accountEmail(a) != "b@example.org" {
		t.Fatalf("account address after confirm = %q", accountEmail(a))
	}
	if ok, _ := s.ConfirmEmailChange(ctx, a, "hash1"); ok {
		t.Fatal("a used token confirmed twice")
	}
	if st, _ := s.EmailState(ctx, a); st.Pending != "" || st.Email != "b@example.org" {
		t.Fatalf("after confirm: %+v", st)
	}
	// Confirming does not reset the resend cooldown.
	if err := s.StartVerification(ctx, a, "c@example.org", "hash3"); err != notifications.ErrTooSoon {
		t.Fatalf("resend right after confirm: %v", err)
	}
	if j, _ := s.LoadEmailJob(ctx, created[0].ID); j.Email != "b@example.org" {
		t.Fatalf("job address = %q, want the new one", j.Email)
	}

	// A newer link replaces the older one; an expired link changes nothing.
	if _, err := pool.Exec(ctx, `UPDATE notification_email_verifications SET sent_at = now() - interval '2 minutes' WHERE user_id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "c@example.org", "hash3"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_email_verifications SET sent_at = now() - interval '2 minutes' WHERE user_id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "d@example.org", "hash4"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ConfirmEmailChange(ctx, a, "hash3"); ok {
		t.Fatal("a replaced link confirmed")
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_email_verifications SET sent_at = now() - interval '25 hours' WHERE user_id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.EmailState(ctx, a); st.Pending != "" {
		t.Fatalf("an expired link still pending: %+v", st)
	}
	if ok, _ := s.ConfirmEmailChange(ctx, a, "hash4"); ok || accountEmail(a) != "b@example.org" {
		t.Fatal("an expired link changed the address")
	}

	// A link whose mail failed is void: not pending, not confirmable.
	if _, err := pool.Exec(ctx, `UPDATE notification_email_verifications SET sent_at = now() - interval '2 minutes' WHERE user_id = $1`, a); err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification(ctx, a, "e@example.org", "hash6"); err != nil {
		t.Fatal(err)
	}
	if err := s.DropVerification(ctx, a, "hash6"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.EmailState(ctx, a); st.Pending != "" {
		t.Fatalf("a dropped link still pending: %+v", st)
	}
	if ok, _ := s.ConfirmEmailChange(ctx, a, "hash6"); ok {
		t.Fatal("a dropped link confirmed")
	}

	// An SSO account is not changeable, and a link cannot change it.
	o := makeUser(t, pool, "o@example.org")
	if _, err := pool.Exec(ctx, `UPDATE users SET auth_method = 'oidc' WHERE id = $1`, o); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.EmailState(ctx, o); st.Changeable {
		t.Fatal("an SSO account is changeable")
	}
	if err := s.StartVerification(ctx, o, "x@example.org", "hash5"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ConfirmEmailChange(ctx, o, "hash5"); ok || accountEmail(o) != "o@example.org" {
		t.Fatal("a link changed an SSO account's address")
	}

	// A user without an account address has none, and no notification mail.
	b := makeUser(t, pool, "")
	if st, _ := s.EmailState(ctx, b); st.Email != "" || st.Pending != "" {
		t.Fatalf("no address: %+v", st)
	}
}

// Oracle: the broadcast record after a fan-out (its stored type, data and
// recipient count against the rows the fan-out wrote), the read count against
// a row marked read, and the keyset order of two broadcasts.
func TestListBroadcastsHistory(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	makeUser(t, pool, "")
	keys := []string{"announcement:hist-" + uuid.NewString(), "announcement:hist-" + uuid.NewString()}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = ANY($1))`, keys) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = ANY($1)`, keys)                                                      //nolint:errcheck
	})
	first, err := s.Broadcast(ctx, keys[0], notifications.TypeAnnouncement, map[string]any{"title": "Wartung", "text": "Freitag"})
	if err != nil || first.BroadcastID == "" {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := s.Broadcast(ctx, keys[1], notifications.TypeAnnouncement, map[string]any{"text": "Neu"})
	if err != nil || second.BroadcastID == "" {
		t.Fatalf("second: %+v %v", second, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notifications SET read_at = now() WHERE broadcast_id = $1 AND user_id = $2`, first.BroadcastID, a); err != nil {
		t.Fatal(err)
	}
	// The same instant for both: the id must break the tie, page by page.
	if _, err := pool.Exec(ctx, `UPDATE notification_broadcasts SET created_at = '2026-01-01T00:00:00Z' WHERE id = ANY($1::uuid[])`,
		[]string{first.BroadcastID, second.BroadcastID}); err != nil {
		t.Fatal(err)
	}
	newer, older := second.BroadcastID, first.BroadcastID
	if older > newer {
		newer, older = older, newer
	}

	var got []notifications.PastBroadcast
	var before *notifications.Cursor
	for {
		page, err := s.ListBroadcasts(ctx, []notifications.Type{notifications.TypeAnnouncement}, 1, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, p := range page {
			if p.ID == first.BroadcastID || p.ID == second.BroadcastID {
				got = append(got, p)
			}
		}
		last := page[len(page)-1]
		before = &notifications.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if len(got) != 2 || got[0].ID != newer || got[1].ID != older {
		t.Fatalf("order (id descending at equal time): %+v", got)
	}
	old := got[0]
	if old.ID != first.BroadcastID {
		old = got[1]
	}
	if old.Type != notifications.TypeAnnouncement || old.Data["title"] != "Wartung" || old.Data["text"] != "Freitag" {
		t.Fatalf("content: %+v", old)
	}
	if old.Recipients == nil || *old.Recipients != first.Recipients || old.Read != 1 || !old.Current {
		t.Fatalf("counts: %+v (fan-out reached %d)", old, first.Recipients)
	}
	// Once its rows are pruned, the broadcast stays listed with its content.
	if _, err := pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id = $1`, first.BroadcastID); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListBroadcasts(ctx, []notifications.Type{notifications.TypeAnnouncement}, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range page {
		if p.ID == first.BroadcastID {
			found = true
			if p.Current || p.Read != 0 || p.Data["text"] != "Freitag" {
				t.Fatalf("after prune: %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("a pruned broadcast left the history")
	}
	// Other types are not listed.
	if page, _ := s.ListBroadcasts(ctx, []notifications.Type{notifications.TypeRelease}, 100, nil); len(page) > 0 {
		for _, p := range page {
			if p.ID == first.BroadcastID || p.ID == second.BroadcastID {
				t.Fatal("an announcement listed as a release")
			}
		}
	}
}

// Oracle: the feed rows of one user (count, read state, data) and the history
// item after each admin action.
func TestBroadcastAdminActions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "")
	key := "announcement:admin-" + uuid.NewString()
	corrected := "Korrigiert " + key
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, key)           //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notifications_withdrawn WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, key) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1 OR (deleted_at IS NOT NULL AND data->>'text' = $2)`, key, corrected)  //nolint:errcheck
	})
	res, err := s.Broadcast(ctx, key, notifications.TypeAnnouncement, map[string]any{"text": "Alt", "tone": "info", "titleEn": "Notice", "textEn": "Original"})
	if err != nil || res.BroadcastID == "" {
		t.Fatalf("broadcast: %+v %v", res, err)
	}
	id := res.BroadcastID
	n, err := s.GetByBroadcast(ctx, a, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRead(ctx, a, n.ID, true); err != nil {
		t.Fatal(err)
	}
	history := func() notifications.PastBroadcast {
		t.Helper()
		page, err := s.ListBroadcasts(ctx, []notifications.Type{notifications.TypeAnnouncement}, 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range page {
			if p.ID == id {
				return p
			}
		}
		return notifications.PastBroadcast{}
	}

	if err := s.WithdrawBroadcast(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetByBroadcast(ctx, a, id); err != notifications.ErrNotFound {
		t.Fatalf("withdrawn entry still in the feed: %v", err)
	}
	if h := history(); !h.Withdrawn || !h.Current || h.Read < 1 {
		t.Fatalf("history while withdrawn: %+v", h)
	}
	if err := s.WithdrawBroadcast(ctx, id); err != nil {
		t.Fatalf("withdraw twice: %v", err)
	}
	h := notifications.NewHandler(s, nil, nil, notifications.EmailOptions{})
	patch := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/admin/announcements/"+id, strings.NewReader(body))
		req.SetPathValue("id", id)
		h.EditAnnouncement(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
		}
	}
	patch(fmt.Sprintf(`{"text":%q,"tone":"warning"}`, corrected))
	if err := s.PublishBroadcast(ctx, id); err != nil {
		t.Fatal(err)
	}
	back, err := s.GetByBroadcast(ctx, a, id)
	if err != nil || back.ID != n.ID || back.ReadAt == nil || back.Data["text"] != corrected || back.Data["titleEn"] != "Notice" || back.Data["textEn"] != "Original" {
		t.Fatalf("published again (same id, still read, edited text): %+v %v", back, err)
	}
	if h := history(); h.Withdrawn || h.Data["text"] != corrected || h.Data["titleEn"] != "Notice" || h.Data["textEn"] != "Original" || h.Data["tone"] != "warning" {
		t.Fatalf("history after publish: %+v", h)
	}
	// The deduplication key includes the translation retained by the legacy PATCH.
	newProducers(pool).Announce(ctx, notifications.Announcement{Text: corrected, TitleEn: "Notice", TextEn: "Original", Tone: "warning"})
	if got := rowCount(t, pool, a); got != 1 {
		t.Fatalf("saving the corrected notice left %d feed entries, want 1", got)
	}
	patch(fmt.Sprintf(`{"text":%q,"tone":"warning","titleEn":""}`, corrected))
	back, err = s.GetByBroadcast(ctx, a, id)
	if err != nil || back.Data["titleEn"] != nil || back.Data["textEn"] != "Original" {
		t.Fatalf("clear English title in feed: %+v %v", back, err)
	}
	if h := history(); h.Data["titleEn"] != nil || h.Data["textEn"] != "Original" {
		t.Fatalf("clear English title in history: %+v", h)
	}
	// An entry past the retention does not come back on publish.
	if err := s.WithdrawBroadcast(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notifications_withdrawn SET created_at = now() - interval '91 days' WHERE broadcast_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := s.PublishBroadcast(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetByBroadcast(ctx, a, id); err != notifications.ErrNotFound {
		t.Fatalf("an expired entry returned: %v", err)
	}

	if err := s.DeleteBroadcast(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetByBroadcast(ctx, a, id); err != notifications.ErrNotFound {
		t.Fatalf("deleted entry still in the feed: %v", err)
	}
	if h := history(); h.ID != "" {
		t.Fatalf("deleted broadcast still listed: %+v", h)
	}
	if err := s.WithdrawBroadcast(ctx, id); err != notifications.ErrNotFound {
		t.Fatalf("action on a deleted broadcast: %v", err)
	}
	if err := s.WithdrawBroadcast(ctx, "urn:uuid:"+uuid.NewString()); err != notifications.ErrNotFound {
		t.Fatalf("unknown urn id: %v", err)
	}
	// Its key stays taken: the same content does not broadcast again.
	if again, err := s.Broadcast(ctx, key, notifications.TypeAnnouncement, map[string]any{"text": "Alt"}); err != nil || again.BroadcastID != "" {
		t.Fatalf("deleted key broadcast again: %+v %v", again, err)
	}
	// A release entry cannot be edited.
	rkey := "release:v99.1." + uuid.NewString()[:4]
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, rkey) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1`, rkey)                                                      //nolint:errcheck
	})
	rel, err := s.Broadcast(ctx, rkey, notifications.TypeRelease, map[string]any{"version": "v99.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditBroadcast(ctx, rel.BroadcastID, notifications.AnnouncementEdit{Text: "x"}); err != notifications.ErrBroadcastNotEditable {
		t.Fatalf("release edited: %v", err)
	}
}

// An account deleted while a broadcast fans out to everyone must not fail the
// broadcast on the notifications FK: the fan-out is run again and leaves the
// gone account out.
func TestBroadcastSurvivesAConcurrentAccountDelete(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	stays := makeUser(t, pool, "")
	gone := makeUser(t, pool, "")
	key := "announcement:test-" + uuid.NewString()
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, key) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1`, key)                                                      //nolint:errcheck
	})

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, gone); err != nil {
		t.Fatalf("delete in the open transaction: %v", err)
	}

	type result struct {
		res notifications.BroadcastResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := s.Broadcast(ctx, key, notifications.TypeAnnouncement, map[string]any{"text": "race"})
		done <- result{res, err}
	}()
	// Let the broadcast reach the deleted row (its FK check waits on it), then commit the delete.
	time.Sleep(300 * time.Millisecond)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit the delete: %v", err)
	}
	got := <-done
	if got.err != nil {
		t.Fatalf("broadcast failed on the concurrent delete: %v", got.err)
	}
	if rowCount(t, pool, stays) == 0 {
		t.Error("the account that stays got no notification")
	}
}
