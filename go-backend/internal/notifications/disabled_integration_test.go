//go:build integration

// Integration tests for disabled accounts (users.disabled_at) in the
// notification fan-outs and the e-mail job.
//
// Oracle: the contract (docs/api-contracts/notifications.md, Conventions and
// E-mail) checked against raw SQL on the rows and on what the mailer was
// asked to send — a disabled account gets no new entry (targeted, coalesced
// or broadcast) and no mail, also not for an entry queued before it was
// disabled; once re-enabled, later events reach it again. Requires a live
// main Postgres.

package notifications_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/notifications"
)

// setDisabled writes what the admin users panel writes.
func setDisabled(t *testing.T, pool *pgxpool.Pool, userID string, disabled bool) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		UPDATE users SET disabled_at = CASE WHEN $2 THEN now() ELSE NULL END WHERE id = $1`,
		userID, disabled); err != nil {
		t.Fatalf("set disabled: %v", err)
	}
}

// broadcastRows returns userID's entries of the broadcast with key.
func broadcastRows(t *testing.T, pool *pgxpool.Pool, userID, key string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT n.id::text FROM notifications n
		JOIN notification_broadcasts b ON b.id = n.broadcast_id
		WHERE n.user_id = $1 AND b.key = $2`, userID, key)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func cleanupBroadcast(t *testing.T, pool *pgxpool.Pool, key string) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		pool.Exec(ctx, `DELETE FROM notifications WHERE broadcast_id IN (SELECT id FROM notification_broadcasts WHERE key = $1)`, key) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1`, key)                                                      //nolint:errcheck
	})
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func TestDisabledAccountGetsNoEntries(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	a := makeUser(t, pool, "a@example.org")
	d := makeUser(t, pool, "d@example.org")
	// d chose e-mail for both types, so a missed filter would also queue mail.
	if err := s.SetPreferences(ctx, d, []notifications.Preference{
		{Type: notifications.TypeKBUpdated, Delivery: notifications.DeliveryEmail},
		{Type: notifications.TypeRelease, Delivery: notifications.DeliveryEmail},
	}); err != nil {
		t.Fatal(err)
	}
	kbUpdated := notifications.Event{Type: notifications.TypeKBUpdated, CoalesceKey: "kb:" + uuid.NewString(),
		Data: map[string]any{"kbTitle": "K"}}

	// An unread coalescing entry from before the disable.
	if got, err := s.Create(ctx, kbUpdated, []string{d}); err != nil || len(got) != 1 {
		t.Fatalf("create before disable: %+v %v", got, err)
	}
	setDisabled(t, pool, d, true)

	// Targeted fan-out: only the enabled user is written, and the disabled
	// user's unread entry does not absorb the event.
	got, err := s.Create(ctx, kbUpdated, []string{a, d})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserID != a {
		t.Fatalf("create while disabled: %+v", got)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT (data->>'count')::int FROM notifications WHERE user_id = $1`, d).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, pool, d) != 1 || count != 1 {
		t.Fatalf("disabled user's entry changed: rows=%d count=%d", rowCount(t, pool, d), count)
	}

	// Broadcast: no entry for the disabled user, the enabled one gets it,
	// and the reported recipient count is the one persisted. (Counting rows
	// later would race other integration packages deleting their fixture
	// users on the shared database.)
	key := "release:test-" + uuid.NewString()
	cleanupBroadcast(t, pool, key)
	res, err := s.Broadcast(ctx, key, notifications.TypeRelease, map[string]any{"version": "v0.0.0"})
	if err != nil || res.BroadcastID == "" {
		t.Fatalf("broadcast while disabled: %+v %v", res, err)
	}
	if len(broadcastRows(t, pool, d, key)) != 0 {
		t.Fatal("broadcast wrote an entry for a disabled account")
	}
	if len(broadcastRows(t, pool, a, key)) != 1 {
		t.Fatal("broadcast skipped an enabled account")
	}
	var persisted int64
	if err := pool.QueryRow(ctx, `SELECT recipients FROM notification_broadcasts WHERE id = $1::uuid`, res.BroadcastID).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if res.Recipients != persisted {
		t.Fatalf("recipients = %d, persisted = %d", res.Recipients, persisted)
	}

	// Re-enabled: later events reach the user again, by e-mail as chosen.
	setDisabled(t, pool, d, false)
	later := notifications.Event{Type: notifications.TypeKBUpdated, CoalesceKey: "kb:" + uuid.NewString(),
		Data: map[string]any{"kbTitle": "L"}}
	got, err = s.Create(ctx, later, []string{d})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserID != d || !got[0].Inserted || got[0].Delivery != notifications.DeliveryEmail {
		t.Fatalf("create after re-enable: %+v", got)
	}
	key2 := "release:test-" + uuid.NewString()
	cleanupBroadcast(t, pool, key2)
	res2, err := s.Broadcast(ctx, key2, notifications.TypeRelease, map[string]any{"version": "v0.0.1"})
	if err != nil || res2.BroadcastID == "" {
		t.Fatalf("broadcast after re-enable: %+v %v", res2, err)
	}
	ids := broadcastRows(t, pool, d, key2)
	if len(ids) != 1 || !contains(res2.EmailNotificationIDs, ids[0]) {
		t.Fatalf("broadcast after re-enable: rows %v, e-mail ids %v", ids, res2.EmailNotificationIDs)
	}
	// The broadcast made while disabled is not delivered after the fact.
	if len(broadcastRows(t, pool, d, key)) != 0 {
		t.Fatal("re-enable back-filled an earlier broadcast")
	}
}

func TestFileFinishedSkipsDisabledMember(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	owner := makeUser(t, pool, "")
	sub := makeUser(t, pool, "")
	off := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "public", true)
	addMember(t, pool, kb, sub, "view")
	addMember(t, pool, kb, off, "view")
	setDisabled(t, pool, off, true)
	p.FileFinished(ctx, makeFile(t, pool, kb, owner, "completed", "upload"))
	if got := entries(t, pool, sub); got["kb_updated"] != 1 {
		t.Fatalf("enabled member: %v", got)
	}
	if got := entries(t, pool, off); len(got) != 0 {
		t.Fatalf("disabled member told: %v", got)
	}
	setDisabled(t, pool, off, false)
	p.FileFinished(ctx, makeFile(t, pool, kb, owner, "completed", "upload"))
	if got := entries(t, pool, off); got["kb_updated"] != 1 {
		t.Fatalf("re-enabled member: %v", got)
	}
}

// recordingMailer records every message it is asked to send.
type recordingMailer struct {
	mu   sync.Mutex
	sent []string // recipient addresses
}

func (m *recordingMailer) Send(_ context.Context, to, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, to)
	return nil
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func emailTask(t *testing.T, notificationID string) *asynq.Task {
	t.Helper()
	b, err := json.Marshal(map[string]string{"notificationId": notificationID})
	if err != nil {
		t.Fatal(err)
	}
	return asynq.NewTask(jobs.TypeNotificationEmail, b)
}

func TestEmailJobSkipsDisabledRecipient(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := notifications.NewStore(pool)
	d := makeUser(t, pool, "d@example.org")
	if err := s.SetPreferences(ctx, d, []notifications.Preference{
		{Type: notifications.TypeKBShared, Delivery: notifications.DeliveryEmail},
	}); err != nil {
		t.Fatal(err)
	}
	mailer := &recordingMailer{}
	h := notifications.NewEmailHandler(s, mailer, "https://rag.example.org", "JLU RAG")

	// Queued while enabled, disabled before the job runs: no mail.
	got, err := s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared, Data: map[string]any{"kbTitle": "K"}}, []string{d})
	if err != nil || len(got) != 1 || got[0].Delivery != notifications.DeliveryEmail {
		t.Fatalf("create: %+v %v", got, err)
	}
	setDisabled(t, pool, d, true)
	j, err := s.LoadEmailJob(ctx, got[0].ID)
	if err != nil || !j.Disabled {
		t.Fatalf("email job of a disabled recipient: %+v %v", j, err)
	}
	if err := h.ProcessTask(ctx, emailTask(t, got[0].ID)); err != nil {
		t.Fatalf("process while disabled: %v", err)
	}
	if mailer.count() != 0 {
		t.Fatalf("mailed a disabled account: %v", mailer.sent)
	}

	// Re-enabled: the next entry is mailed to the account address.
	setDisabled(t, pool, d, false)
	got, err = s.Create(ctx, notifications.Event{Type: notifications.TypeKBShared, Data: map[string]any{"kbTitle": "L"}}, []string{d})
	if err != nil || len(got) != 1 {
		t.Fatalf("create after re-enable: %+v %v", got, err)
	}
	if err := h.ProcessTask(ctx, emailTask(t, got[0].ID)); err != nil {
		t.Fatalf("process after re-enable: %v", err)
	}
	if mailer.count() != 1 || mailer.sent[0] != "d@example.org" {
		t.Fatalf("mail after re-enable: %v", mailer.sent)
	}
}
