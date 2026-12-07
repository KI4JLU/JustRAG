//go:build integration

package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	mainmigrations "github.com/justrag/go-backend/migrations/main"
)

// topicJoinFixture runs migrations 0130 and 0131 the way goose does — 0130's
// statements in one transaction, 0131's one by one in autocommit, so its DO
// block may COMMIT per topic — against pre-0130 tables in a schema of its own
// on one connection.
type topicJoinFixture struct {
	t    *testing.T
	ctx  context.Context
	conn *sql.Conn
}

func newTopicJoinFixture(t *testing.T) *topicJoinFixture {
	t.Helper()
	ctx := context.Background()
	db := seedTestDB(t)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("test_topic_join_%d", time.Now().UnixNano())
	f := &topicJoinFixture{t: t, ctx: ctx, conn: conn}
	t.Cleanup(func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = conn.Close()
	})
	f.exec(`CREATE SCHEMA ` + schema)
	f.exec(`SET search_path TO ` + schema)
	f.exec(`
		CREATE TABLE users (id uuid PRIMARY KEY, role text);
		CREATE TABLE knowledge_bases (id uuid PRIMARY KEY, visibility text, is_published bool NOT NULL DEFAULT true,
			auto_subscribe bool NOT NULL DEFAULT false, user_id uuid);
		-- kb_members as 0127 leaves it: review_id and expires_at mark an
		-- expert review's temporary view access.
		CREATE TABLE kb_members (kb_id uuid, user_id uuid, role text, created_at timestamptz NOT NULL DEFAULT now(),
			created_by uuid, review_id uuid, expires_at timestamptz,
			CHECK ((review_id IS NULL) = (expires_at IS NULL)),
			PRIMARY KEY (kb_id, user_id));
		CREATE TABLE kb_subscriptions (kb_id uuid, user_id uuid, state text, PRIMARY KEY (kb_id, user_id));
		CREATE TABLE chats (id uuid PRIMARY KEY, kb_id uuid, user_id uuid, preview_role text,
			created_at timestamp NOT NULL DEFAULT now());
		CREATE TABLE messages (chat_id uuid, role text, created_at timestamp NOT NULL DEFAULT now())`)
	return f
}

func (f *topicJoinFixture) exec(query string) {
	f.t.Helper()
	if _, err := f.conn.ExecContext(f.ctx, query); err != nil {
		f.t.Fatalf("%.80s: %v", query, err)
	}
}

func (f *topicJoinFixture) query(query string) string {
	f.t.Helper()
	var out sql.NullString
	if err := f.conn.QueryRowContext(f.ctx, query).Scan(&out); err != nil {
		f.t.Fatalf("%.80s: %v", query, err)
	}
	return out.String
}

// section returns the statements of a migration's Up or Down section, split
// as goose splits them: a StatementBegin/End block is one statement, other
// statements end with a semicolon at the end of a line.
func migrationSection(t *testing.T, file string, down bool) []string {
	t.Helper()
	raw, err := mainmigrations.FS.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	up, downSQL, _ := strings.Cut(string(raw), "-- +goose Down")
	src := up
	if down {
		src = downSQL
	}
	var (
		stmts []string
		cur   strings.Builder
		block bool
	)
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "-- +goose StatementBegin":
			block = true
			continue
		case trimmed == "-- +goose StatementEnd":
			block = false
			stmts = append(stmts, cur.String())
			cur.Reset()
			continue
		case strings.HasPrefix(trimmed, "-- +goose"), !block && (trimmed == "" || strings.HasPrefix(trimmed, "--")):
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		if !block && strings.HasSuffix(trimmed, ";") {
			stmts = append(stmts, cur.String())
			cur.Reset()
		}
	}
	return stmts
}

func (f *topicJoinFixture) up0130() {
	f.t.Helper()
	f.exec(`BEGIN`)
	for _, stmt := range migrationSection(f.t, "0130_topic_membership_usage.sql", false) {
		f.exec(stmt)
	}
	f.exec(`COMMIT`)
}

func (f *topicJoinFixture) up0131() {
	f.t.Helper()
	for _, stmt := range migrationSection(f.t, "0131_topic_membership_backfill.sql", false) {
		f.exec(stmt)
	}
}

func (f *topicJoinFixture) memberships() string {
	return f.query(`
		SELECT string_agg(right(kb_id::text, 1) || '/' || right(user_id::text, 2) || ':' || role || ':' || joined_public::text,
		                  ',' ORDER BY kb_id, user_id)
		FROM kb_members`)
}

func (f *topicJoinFixture) usage() string {
	return f.query(`
		SELECT string_agg(CONCAT_WS(':', right(kb_id::text, 1), day, chats, user_messages, ai_messages), ',' ORDER BY kb_id, day)
		FROM kb_usage_daily`)
}

// Topics: 1 published public, 2 private, 3 staged public (is_published
// false), 4 published public already finished by an interrupted earlier run.
// Users 11–17, 19, 20 are ordinary users, 18 is a system admin. 20 is an
// editor of topic 3, so topic 3 has no creator (no owner, no admin).
const topicJoinSeed = `
	INSERT INTO users SELECT ('00000000-0000-0000-0000-0000000000' || n)::uuid, 'user' FROM generate_series(11, 20) n;
	UPDATE users SET role = 'admin' WHERE id = '00000000-0000-0000-0000-000000000018';

	INSERT INTO knowledge_bases (id, visibility, is_published, user_id) VALUES
		('00000000-0000-0000-0000-000000000001', 'public', true, NULL),
		('00000000-0000-0000-0000-000000000002', 'private', true, '00000000-0000-0000-0000-000000000016'),
		('00000000-0000-0000-0000-000000000003', 'public', false, NULL),
		('00000000-0000-0000-0000-000000000004', 'public', true, NULL);
	INSERT INTO kb_members (kb_id, user_id, role) VALUES
		('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000013', 'admin'),
		('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000020', 'edit');
	INSERT INTO kb_subscriptions VALUES
		('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000011', 'subscribed'),
		('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000013', 'subscribed'),
		('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000015', 'opted_out'),
		('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000016', 'subscribed'),
		('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000011', 'subscribed'),
		('00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000011', 'subscribed');
	INSERT INTO chats (id, kb_id, user_id, preview_role, created_at) VALUES
		('00000000-0000-0000-0000-000000000021', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000012', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000022', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000014', 'view', '2026-10-01'),
		('00000000-0000-0000-0000-000000000023', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000017', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000024', NULL, '00000000-0000-0000-0000-000000000017', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000025', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000018', NULL, '2026-10-01'),
		-- 19 reviewed the staged topic 3 and chatted there; 20 is its editor.
		('00000000-0000-0000-0000-000000000026', '00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000019', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000027', '00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000020', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000028', '00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000012', NULL, '2026-10-01');
	INSERT INTO messages VALUES
		('00000000-0000-0000-0000-000000000021', 'user', '2026-10-01'),
		('00000000-0000-0000-0000-000000000021', 'ai', '2026-10-02'),
		('00000000-0000-0000-0000-000000000024', 'user', '2026-10-01');
`

// Oracle: the backfill rules in 0131's header, applied by hand to the seed —
// memberships only on published public topics, never over an existing row,
// never for a system admin; counters from history before the cutoff plus the
// triggers' live rows, each row once; a topic an earlier run finished and a
// repeated run add nothing.
func TestTopicMembershipBackfill(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.up0130()

	// The creator: the owner mirror (user_id) when set, else the earliest admin.
	if got, want := f.query(`
		SELECT string_agg(right(id::text, 1) || ':' || COALESCE(right(created_by::text, 2), '-'), ',' ORDER BY id)
		FROM knowledge_bases`), "1:13,2:16,3:-,4:-"; got != want {
		t.Errorf("creators = %s, want %s", got, want)
	}

	// An earlier run was cut short after topic 4: its rows are in and must
	// not be added again.
	f.exec(`INSERT INTO kb_topic_join_backfill_kbs VALUES ('00000000-0000-0000-0000-000000000004')`)

	// Live activity between 0130 and 0131: counted by the triggers. The
	// branch copy (dated before its chat) is not counted.
	f.exec(`
		INSERT INTO chats (id, kb_id, user_id) VALUES
			('00000000-0000-0000-0000-000000000031', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000016');
		INSERT INTO messages (chat_id, role) VALUES ('00000000-0000-0000-0000-000000000031', 'user');
		INSERT INTO messages (chat_id, role, created_at) VALUES ('00000000-0000-0000-0000-000000000031', 'ai', now() - interval '1 hour');
		-- A row a transaction older than the cutoff wrote late: the backfill's.
		INSERT INTO chats (id, kb_id, user_id, created_at) VALUES
			('00000000-0000-0000-0000-000000000032', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000016', '2026-10-03')`)
	today := f.query(`SELECT current_date::text`)

	f.up0131()

	wantMembers := "1/11:view:true,1/12:view:true,1/13:admin:false,3/20:edit:false"
	if got := f.memberships(); got != wantMembers {
		t.Errorf("memberships = %s, want %s", got, wantMembers)
	}
	wantUsage := "1:2026-10-01:3:1:0,1:2026-10-02:0:0:1,2:2026-10-01:1:0:0,2:2026-10-03:1:0:0,2:" + today + ":1:1:0,3:2026-10-01:2:0:0"
	if got := f.usage(); got != wantUsage {
		t.Errorf("counters = %s, want %s", got, wantUsage)
	}
	if got := f.query(`SELECT (done_at IS NOT NULL)::text FROM kb_topic_join_backfill`); got != "true" {
		t.Errorf("done marker = %s, want true", got)
	}

	// Replay after a leave and a chat deletion: 11 stays gone, the deleted
	// chat stays counted, nothing is added twice.
	f.exec(`
		DELETE FROM kb_members WHERE user_id = '00000000-0000-0000-0000-000000000011';
		DELETE FROM chats WHERE id = '00000000-0000-0000-0000-000000000021'`)
	f.up0131()
	f.up0130()
	if got, want := f.memberships(), "1/12:view:true,1/13:admin:false,3/20:edit:false"; got != want {
		t.Errorf("memberships after replay = %s, want %s", got, want)
	}
	if got := f.usage(); got != wantUsage {
		t.Errorf("counters after replay = %s, want %s", got, wantUsage)
	}
}

// Oracle: the access rules a previous image must not get around while it
// still serves traffic beside the new one (0130's bridge and revoke
// triggers), and the rollback contract of 0130's Down: a self-joined viewer
// is a subscriber again and keeps no view row.
func TestTopicMembershipTriggersAndDown(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.up0130()
	f.up0131()

	// Previous image: subscribe 14 and the system admin 18 to topic 1, 16 to
	// the staged topic 3; 12 opts out (self-joined), 13 opts out (admin).
	f.exec(`
		INSERT INTO kb_subscriptions VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000014', 'subscribed'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000018', 'subscribed'),
			('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000016', 'subscribed'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000012', 'opted_out');
		UPDATE kb_subscriptions SET state = 'opted_out'
		WHERE kb_id = '00000000-0000-0000-0000-000000000001' AND user_id = '00000000-0000-0000-0000-000000000013'`)
	if got, want := f.memberships(), "1/11:view:true,1/13:admin:false,1/14:view:true,3/20:edit:false,4/11:view:true,4/12:view:true"; got != want {
		t.Errorf("after bridge = %s, want %s", got, want)
	}

	// An explicit viewer grant on topic 1, then a previous image unpublishes
	// it: the self-joined viewers go, the grant and the admin stay.
	f.exec(`
		INSERT INTO kb_members (kb_id, user_id, role) VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000017', 'view');
		UPDATE knowledge_bases SET visibility = 'private', is_published = false
		WHERE id = '00000000-0000-0000-0000-000000000001'`)
	if got, want := f.memberships(), "1/13:admin:false,1/17:view:false,3/20:edit:false,4/11:view:true,4/12:view:true"; got != want {
		t.Errorf("after unpublish = %s, want %s", got, want)
	}

	// Rollback: the self-joined viewers of topic 4 (11, 12 from the
	// backfill, 15 added here) become subscribers again.
	f.exec(`
		INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES
			('00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000015', 'view', true)`)
	f.exec(`BEGIN`)
	for _, stmt := range migrationSection(t, "0130_topic_membership_usage.sql", true) {
		f.exec(stmt)
	}
	f.exec(`COMMIT`)
	if got, want := f.query(`
		SELECT string_agg(right(kb_id::text, 1) || '/' || right(user_id::text, 2) || ':' || role, ',' ORDER BY kb_id, user_id)
		FROM kb_members`), "1/13:admin,1/17:view,3/20:edit"; got != want {
		t.Errorf("members after down = %s, want %s", got, want)
	}
	if got, want := f.query(`
		SELECT string_agg(right(user_id::text, 2) || ':' || state, ',' ORDER BY user_id) FROM kb_subscriptions
		WHERE kb_id = '00000000-0000-0000-0000-000000000004'`), "11:subscribed,12:subscribed,15:subscribed"; got != want {
		t.Errorf("subscriptions after down = %q, want %q", got, want)
	}
}

// reviewState lists the kb_members rows with their review tie, as
// topic/user:role:joined_public:review (review = "-" for none, else
// "active" or "expired").
func (f *topicJoinFixture) reviewState() string {
	return f.query(`
		SELECT string_agg(right(kb_id::text, 1) || '/' || right(user_id::text, 2) || ':' || role || ':' ||
		                  joined_public::text || ':' ||
		                  CASE WHEN review_id IS NULL THEN '-' WHEN expires_at > now() THEN 'active' ELSE 'expired' END,
		                  ',' ORDER BY kb_id, user_id)
		FROM kb_members`)
}

// Oracle: the review rules of 0130's header and 0131's — an expert review's
// temporary access (0127) is no self-join: the backfill and the bridge turn
// it into the self-join rather than leaving the user with access that ends
// (or has ended), a row is never both (the CHECK), and the revoke trigger
// leaves a review's access alone.
func TestTopicMembershipReviewGrants(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	// On topic 1: 16 (subscribed) holds an expired review grant, 17 an
	// active one and no subscription or chat.
	f.exec(`
		INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at) VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000016', 'view',
			 '00000000-0000-0000-0000-000000000096', now() - interval '1 minute'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000017', 'view',
			 '00000000-0000-0000-0000-000000000097', now() + interval '1 day');
		INSERT INTO kb_subscriptions VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000016', 'subscribed')`)
	f.up0130()
	f.up0131()
	want := "1/11:view:true:-,1/12:view:true:-,1/13:admin:false:-,1/16:view:true:-,1/17:view:false:active,3/20:edit:false:-,4/11:view:true:-,4/12:view:true:-"
	if got := f.reviewState(); got != want {
		t.Errorf("after backfill = %s, want %s", got, want)
	}

	if _, err := f.conn.ExecContext(f.ctx, `
		UPDATE kb_members SET joined_public = true
		WHERE user_id = '00000000-0000-0000-0000-000000000017'`); err == nil {
		t.Error("a row both self-joined and a review grant was accepted")
	}

	// A previous image subscribes 17: the review grant becomes the
	// self-join. 19 gets a review grant on topic 1 afterwards.
	f.exec(`
		INSERT INTO kb_subscriptions VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000017', 'subscribed');
		INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at) VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000019', 'view',
			 '00000000-0000-0000-0000-000000000099', now() + interval '1 day')`)
	want = "1/11:view:true:-,1/12:view:true:-,1/13:admin:false:-,1/16:view:true:-,1/17:view:true:-,1/19:view:false:active,3/20:edit:false:-,4/11:view:true:-,4/12:view:true:-"
	if got := f.reviewState(); got != want {
		t.Errorf("after bridge = %s, want %s", got, want)
	}

	// Unpublishing revokes the self-joins; the review's access is not one.
	f.exec(`
		UPDATE knowledge_bases SET visibility = 'private', is_published = false
		WHERE id = '00000000-0000-0000-0000-000000000001'`)
	want = "1/13:admin:false:-,1/19:view:false:active,3/20:edit:false:-,4/11:view:true:-,4/12:view:true:-"
	if got := f.reviewState(); got != want {
		t.Errorf("after unpublish = %s, want %s", got, want)
	}
}
