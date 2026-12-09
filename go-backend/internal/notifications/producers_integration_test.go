//go:build integration

// Integration tests for the producers: who is told what when an ingest
// ends, a topic is shared, the system notice is saved or a release ships.
//
// Oracle: the routing rules in Producers.FileFinished's doc, checked on the
// rows each user ends up with; visibility through the real
// kbaccess.EffectiveRole (a subscriber of a topic that went private, or was
// never published, hears nothing). Requires a live main Postgres.

package notifications_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/notifications"
)

func makeKB(t *testing.T, pool *pgxpool.Pool, owner, visibility string, published bool) string {
	t.Helper()
	ctx := context.Background()
	id := uuid.NewString()
	if _, err := pool.Exec(ctx, `
		INSERT INTO knowledge_bases (id, name, visibility, is_published) VALUES ($1, $2, $3, $4)`,
		id, "Thema "+id[:6], visibility, published); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1`, id) }) //nolint:errcheck
	if owner != "" {
		addMember(t, pool, id, owner, "owner")
	}
	return id
}

func addMember(t *testing.T, pool *pgxpool.Pool, kbID, userID, role string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, $3)`, kbID, userID, role); err != nil {
		t.Fatalf("insert member: %v", err)
	}
}

func subscribe(t *testing.T, pool *pgxpool.Pool, kbID, userID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO kb_subscriptions (kb_id, user_id, state) VALUES ($1, $2, 'subscribed')`, kbID, userID); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}
}

func makeFile(t *testing.T, pool *pgxpool.Pool, kbID, uploader, status, origin string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO files (id, kb_id, name, type, status, origin, uploaded_by, error_message)
		VALUES ($1, $2, 'bericht.pdf', 'pdf', $3::text, $4, NULLIF($5, '')::uuid,
		        CASE WHEN $3::text = 'error' THEN 'Embedding service unavailable' END)`,
		id, kbID, status, origin, uploader); err != nil {
		t.Fatalf("insert file: %v", err)
	}
	return id
}

// makeReportCopy inserts the topic copy of a research report: a library
// file of runner, a run that wrote it and ended finishedAgo ago, and the
// copy (origin research) in kbID uploaded by uploader.
func makeReportCopy(t *testing.T, pool *pgxpool.Pool, kbID, runner, uploader, status string, finishedAgo time.Duration) string {
	t.Helper()
	ctx := context.Background()
	var ufID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO user_files (owner_user_id, name, mime, size, sha256, storage_path, origin)
		VALUES ($1::uuid, 'bericht.md', 'text/markdown', 1, md5(random()::text), 'p', 'research')
		RETURNING id::text`, runner).Scan(&ufID); err != nil {
		t.Fatalf("insert library file: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO research_runs (user_id, kb_id, goal, status, user_file_id, finished_at)
		VALUES ($1::uuid, $2::uuid, 'g', 'complete', $3::uuid, now() - make_interval(secs => $4))`,
		runner, kbID, ufID, finishedAgo.Seconds()); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	id := makeFile(t, pool, kbID, uploader, status, "research")
	if _, err := pool.Exec(ctx, `UPDATE files SET user_file_id = $2::uuid WHERE id = $1::uuid`, id, ufID); err != nil {
		t.Fatalf("link copy: %v", err)
	}
	return id
}

// typesOf returns user's entry types (with counts) as "type:count" strings.
func entries(t *testing.T, pool *pgxpool.Pool, userID string) map[string]int {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT type, COALESCE((data->>'count')::int, 1) FROM notifications WHERE user_id = $1`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var typ string
		var n int
		if err := rows.Scan(&typ, &n); err != nil {
			t.Fatal(err)
		}
		out[typ] += n
	}
	return out
}

func newProducers(pool *pgxpool.Pool) *notifications.Producers {
	return notifications.NewProducers(pool, notifications.NewService(notifications.NewStore(pool), nil, nil, false))
}

func TestFileFinishedRouting(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)

	owner := makeUser(t, pool, "")
	uploader := makeUser(t, pool, "")
	subscriber := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "public", true)
	addMember(t, pool, kb, uploader, "edit")
	subscribe(t, pool, kb, subscriber)
	subscribe(t, pool, kb, uploader) // told as uploader, not twice

	// Two uploads: one coalesced ingest_completed for the uploader, one
	// coalesced kb_updated for the subscriber.
	p.FileFinished(ctx, makeFile(t, pool, kb, uploader, "completed", "upload"))
	p.FileFinished(ctx, makeFile(t, pool, kb, uploader, "partial", "upload"))
	if got := entries(t, pool, uploader); got["ingest_completed"] != 2 || len(got) != 1 {
		t.Fatalf("uploader: %v", got)
	}
	if got := entries(t, pool, subscriber); got["kb_updated"] != 2 || len(got) != 1 {
		t.Fatalf("subscriber: %v", got)
	}
	if got := entries(t, pool, owner); len(got) != 0 {
		t.Fatalf("owner told about an upload: %v", got)
	}

	// A failed upload: only the uploader, with the reason; subscribers hear nothing.
	p.FileFinished(ctx, makeFile(t, pool, kb, uploader, "error", "upload"))
	if got := entries(t, pool, uploader); got["ingest_failed"] != 1 {
		t.Fatalf("uploader after failure: %v", got)
	}
	var reason string
	if err := pool.QueryRow(ctx, `SELECT data->>'reason' FROM notifications WHERE user_id = $1 AND type = 'ingest_failed'`, uploader).Scan(&reason); err != nil || reason == "" {
		t.Fatalf("failure reason: %q %v", reason, err)
	}
	if got := entries(t, pool, subscriber); got["kb_updated"] != 2 {
		t.Fatalf("subscriber after failure: %v", got)
	}

	// A crawl page without an uploader: the topic's owner gets source_updated.
	p.FileFinished(ctx, makeFile(t, pool, kb, "", "completed", "crawl"))
	if got := entries(t, pool, owner); got["source_updated"] != 1 {
		t.Fatalf("owner after sync: %v", got)
	}

	// Still processing: nothing.
	before := entries(t, pool, subscriber)["kb_updated"]
	p.FileFinished(ctx, makeFile(t, pool, kb, uploader, "processing", "upload"))
	if entries(t, pool, subscriber)["kb_updated"] != before {
		t.Fatal("a file still processing was reported")
	}
}

func TestFileFinishedSkipsSubscribersWhoCannotSee(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	owner := makeUser(t, pool, "")
	sub := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "public", false) // staged, not published
	subscribe(t, pool, kb, sub)
	p.FileFinished(ctx, makeFile(t, pool, kb, owner, "completed", "upload"))
	if got := entries(t, pool, sub); len(got) != 0 {
		t.Fatalf("subscriber of an unpublished topic told: %v", got)
	}
}

func TestKBSharedAndBroadcasts(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	owner := makeUser(t, pool, "")
	invitee := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "private", false)

	p.KBShared(ctx, kb, invitee, owner, "view")
	p.KBShared(ctx, kb, owner, owner, "view") // to yourself: nothing
	if got := entries(t, pool, invitee); got["kb_shared"] != 1 {
		t.Fatalf("invitee: %v", got)
	}
	if got := entries(t, pool, owner); len(got) != 0 {
		t.Fatalf("self-share reported: %v", got)
	}
	var actor string
	if err := pool.QueryRow(ctx, `SELECT actor_id::text FROM notifications WHERE user_id = $1`, invitee).Scan(&actor); err != nil || actor != owner {
		t.Fatalf("actor = %q %v", actor, err)
	}

	text := "Wartung " + uuid.NewString()
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE type IN ('announcement', 'release') AND data->>'text' = $1`, text) //nolint:errcheck
	})
	p.Announce(ctx, notifications.Announcement{Text: text, Tone: "info"})
	p.Announce(ctx, notifications.Announcement{Text: text, Tone: "info"}) // same content: once
	if got := entries(t, pool, invitee); got["announcement"] != 1 {
		t.Fatalf("announcement: %v", got)
	}
	p.AnnounceRelease(ctx, "development") // branch builds are no release
	p.AnnounceRelease(ctx, "3f2a9c1")
	if got := entries(t, pool, invitee); got["release"] != 0 {
		t.Fatalf("non-release announced: %v", got)
	}
}

// Oracle: a removed member who can no longer open the topic gets one
// kb_removed entry without a kb_id and loses their unread entries about the
// topic (read ones stay); on a public topic the removal is a role change
// and nothing is reported; removing yourself reports nothing.
func TestKBRemoved(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	owner := makeUser(t, pool, "")
	gone := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "private", false)

	p.KBShared(ctx, kb, gone, owner, "view") // unread, about kb
	if _, err := pool.Exec(ctx, `
		INSERT INTO notifications (user_id, type, kb_id, read_at) VALUES ($1, 'kb_updated', $2, now())`, gone, kb); err != nil {
		t.Fatal(err)
	}
	// The title as read before the removal; a later rename must not reach them.
	if _, err := pool.Exec(ctx, `UPDATE knowledge_bases SET name = 'Renamed later' WHERE id = $1`, kb); err != nil {
		t.Fatal(err)
	}
	p.KBRemoved(ctx, kb, gone, owner, "view", "Before") // gone has no membership row: no access left
	if got := entries(t, pool, gone); got["kb_removed"] != 1 || got["kb_shared"] != 0 || got["kb_updated"] != 1 {
		t.Fatalf("removed member: %v", got)
	}
	var kbID *string
	var title string
	if err := pool.QueryRow(ctx, `
		SELECT kb_id::text, data->>'kbTitle' FROM notifications WHERE user_id = $1 AND type = 'kb_removed'`, gone).Scan(&kbID, &title); err != nil {
		t.Fatal(err)
	}
	if kbID != nil || title != "Before" {
		t.Fatalf("kb_removed: kb_id = %v, title = %q", kbID, title)
	}

	// On a public topic the removed editor keeps viewing: a role change.
	public := makeKB(t, pool, "", "public", true)
	viewer := makeUser(t, pool, "")
	p.KBRemoved(ctx, public, viewer, owner, "edit", "Public")
	p.KBRemoved(ctx, kb, owner, owner, "owner", "Before")
	if got := entries(t, pool, viewer); len(got) != 1 || got["kb_role_changed"] != 1 {
		t.Fatalf("still sees a public topic: %v", got)
	}
	var role, prev string
	if err := pool.QueryRow(ctx, `
		SELECT data->>'role', data->>'previousRole' FROM notifications WHERE user_id = $1`, viewer).Scan(&role, &prev); err != nil || role != "view" || prev != "edit" {
		t.Fatalf("public removal: %q→%q %v", prev, role, err)
	}
	if got := entries(t, pool, owner); len(got) != 0 {
		t.Fatalf("self-removal reported: %v", got)
	}
}

// Oracle: a role change by someone else is one kb_role_changed entry with
// the topic, the new and the previous role; the same role or your own
// change reports nothing.
func TestKBRoleChanged(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	owner := makeUser(t, pool, "")
	member := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "private", false)

	p.KBRoleChanged(ctx, kb, member, owner, "view", "admin")
	p.KBRoleChanged(ctx, kb, member, owner, "admin", "admin")
	p.KBRoleChanged(ctx, kb, member, member, "admin", "view")
	if got := entries(t, pool, member); len(got) != 1 || got["kb_role_changed"] != 1 {
		t.Fatalf("member: %v", got)
	}
	var kbID, role, prev string
	if err := pool.QueryRow(ctx, `
		SELECT kb_id::text, data->>'role', data->>'previousRole' FROM notifications WHERE user_id = $1`, member).Scan(&kbID, &role, &prev); err != nil {
		t.Fatal(err)
	}
	if kbID != kb || role != "admin" || prev != "view" {
		t.Fatalf("entry: kb %s, %s→%s", kbID, prev, role)
	}
}

func TestFileFinishedReviewCases(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	s := notifications.NewStore(pool)

	owner := makeUser(t, pool, "")
	admin := makeUser(t, pool, "")
	crawler := makeUser(t, pool, "")
	gone := makeUser(t, pool, "")
	kb := makeKB(t, pool, owner, "private", false)
	addMember(t, pool, kb, admin, "admin")
	addMember(t, pool, kb, crawler, "admin")

	// A crawl the admin "crawler" started: they get ingest_completed, the
	// other responsible admins (owner, admin) get source_updated, nobody twice.
	p.FileFinished(ctx, makeFile(t, pool, kb, crawler, "completed", "crawl"))
	if got := entries(t, pool, crawler); got["ingest_completed"] != 1 || len(got) != 1 {
		t.Fatalf("crawler: %v", got)
	}
	for _, u := range []string{owner, admin} {
		if got := entries(t, pool, u); got["source_updated"] != 1 || len(got) != 1 {
			t.Fatalf("admin %s: %v", u, got)
		}
	}

	// An uploader who lost access before the ingest ended hears nothing.
	p.FileFinished(ctx, makeFile(t, pool, kb, gone, "error", "upload"))
	if got := entries(t, pool, gone); len(got) != 0 {
		t.Fatalf("revoked uploader told: %v", got)
	}

	// ingest_completed off must not swallow kb_updated for a subscribed uploader.
	pub := makeKB(t, pool, owner, "public", true)
	up := makeUser(t, pool, "")
	addMember(t, pool, pub, up, "edit")
	subscribe(t, pool, pub, up)
	if err := s.SetPreferences(ctx, up, []notifications.Preference{{Type: notifications.TypeIngestCompleted, Delivery: notifications.DeliveryOff}}); err != nil {
		t.Fatal(err)
	}
	p.FileFinished(ctx, makeFile(t, pool, pub, up, "completed", "upload"))
	if got := entries(t, pool, up); got["kb_updated"] != 1 || got["ingest_completed"] != 0 {
		t.Fatalf("subscribed uploader with ingest off: %v", got)
	}
}

func TestAnnounceReleaseUsesTheReleaseVersion(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	u := makeUser(t, pool, "")
	v := "v99.1.4242"
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM notifications WHERE type = 'release' AND data->>'version' = $1`, v) //nolint:errcheck
		pool.Exec(ctx, `DELETE FROM notification_broadcasts WHERE key = $1`, "release:"+v)              //nolint:errcheck
	})
	p.AnnounceRelease(ctx, v+"-rc.1") // the promoted image reports its candidate
	p.AnnounceRelease(ctx, v+"-rc.2")
	p.AnnounceRelease(ctx, v)
	var n int
	var got string
	if err := pool.QueryRow(ctx, `SELECT count(*), max(data->>'version') FROM notifications WHERE user_id = $1 AND type = 'release'`, u).Scan(&n, &got); err != nil {
		t.Fatal(err)
	}
	if n != 1 || got != v {
		t.Fatalf("release entries = %d (%q), want one for %s", n, got, v)
	}
}

// Oracle: the contract's research rows — the indexing of a report a run just
// wrote tells its runner research_completed (one entry per report, with the
// goal) instead of ingest_completed; a failed indexing stays ingest_failed
// (the report is in the library); a re-ingest long after the run, or a file
// of origin research no run wrote, is an ordinary ingest_completed; a report
// without an uploader tells the runner nothing; ResearchFailed reports a run
// that ended without a report.
func TestFileFinishedResearchReport(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	p := newProducers(pool)
	runner := makeUser(t, pool, "")
	kb := makeKB(t, pool, runner, "private", false)

	p.FileFinished(ctx, makeReportCopy(t, pool, kb, runner, runner, "completed", time.Minute))
	p.FileFinished(ctx, makeReportCopy(t, pool, kb, runner, runner, "completed", time.Minute))
	if got := entries(t, pool, runner); got["research_completed"] != 2 || len(got) != 1 {
		t.Fatalf("runner: %v", got)
	}
	var rows int
	var goal string
	if err := pool.QueryRow(ctx, `SELECT count(*)::int, max(data->>'goal') FROM notifications WHERE user_id = $1 AND type = 'research_completed'`, runner).Scan(&rows, &goal); err != nil || rows != 2 || goal != "bericht.pdf" {
		t.Fatalf("research entries: %d rows, goal %q, %v; want two uncoalesced entries naming the goal", rows, goal, err)
	}

	p.FileFinished(ctx, makeReportCopy(t, pool, kb, runner, runner, "error", time.Minute))
	if got := entries(t, pool, runner); got["research_failed"] != 0 || got["ingest_failed"] != 1 {
		t.Fatalf("runner after failed indexing: %v", got)
	}

	before := entries(t, pool, runner)
	p.FileFinished(ctx, makeReportCopy(t, pool, kb, runner, runner, "completed", 48*time.Hour))
	p.FileFinished(ctx, makeFile(t, pool, kb, runner, "completed", "research"))
	if got := entries(t, pool, runner); got["research_completed"] != before["research_completed"] || got["ingest_completed"] == 0 {
		t.Fatalf("a re-ingest or a file no run wrote: %v", got)
	}

	before = entries(t, pool, runner)
	p.FileFinished(ctx, makeReportCopy(t, pool, kb, runner, "", "completed", time.Minute))
	if got := entries(t, pool, runner); got["research_completed"] != before["research_completed"] {
		t.Fatalf("a migrated report told its runner: %v", got)
	}

	p.ResearchFailed(ctx, runner, kb, "Klimawandel")
	var kbTitle string
	if err := pool.QueryRow(ctx, `SELECT data->>'kbTitle' FROM notifications WHERE user_id = $1 AND type = 'research_failed' AND data->>'goal' = 'Klimawandel'`, runner).Scan(&kbTitle); err != nil || kbTitle == "" {
		t.Fatalf("ResearchFailed entry: kbTitle %q, %v", kbTitle, err)
	}

	// A report no ingest follows: ResearchCompleted tells the runner, with
	// the topic when the report is searchable there, without it otherwise.
	p.ResearchCompleted(ctx, runner, kb, "Im Thema")
	p.ResearchCompleted(ctx, runner, "", "Nur Bibliothek")
	var inTopic, libOnly string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(kb_id::text, ''), COALESCE(data->>'kbTitle', '') FROM notifications WHERE user_id = $1 AND type = 'research_completed' AND data->>'goal' = 'Im Thema'`, runner).Scan(&inTopic, &kbTitle); err != nil || inTopic != kb || kbTitle == "" {
		t.Fatalf("ResearchCompleted in topic: kb %q title %q, %v", inTopic, kbTitle, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(kb_id::text, '') || COALESCE(data->>'kbTitle', '') FROM notifications WHERE user_id = $1 AND type = 'research_completed' AND data->>'goal' = 'Nur Bibliothek'`, runner).Scan(&libOnly); err != nil || libOnly != "" {
		t.Fatalf("ResearchCompleted library only: topic %q, %v", libOnly, err)
	}
}
