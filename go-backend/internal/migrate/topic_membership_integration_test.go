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

// topicJoinFixture runs migrations 0141 and 0142 the way goose does — 0141's
// statements in one transaction, 0142's one by one in autocommit, so its DO
// block may COMMIT per batch — against pre-0141 tables in a schema of its own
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
		-- kb_members as 0136 leaves it: review_id and expires_at mark an
		-- expert review's temporary view access.
		CREATE TABLE kb_members (kb_id uuid, user_id uuid, role text, created_at timestamptz NOT NULL DEFAULT now(),
			created_by uuid, review_id uuid, expires_at timestamptz,
			CHECK ((review_id IS NULL) = (expires_at IS NULL)),
			PRIMARY KEY (kb_id, user_id));
		CREATE TABLE kb_subscriptions (kb_id uuid, user_id uuid, state text, PRIMARY KEY (kb_id, user_id));
		CREATE TABLE chats (id uuid PRIMARY KEY, kb_id uuid, user_id uuid, preview_role text,
			created_at timestamp NOT NULL DEFAULT now());
		CREATE TABLE messages (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), chat_id uuid, role text,
			created_at timestamp NOT NULL DEFAULT now())`)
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

func (f *topicJoinFixture) up0141() {
	f.t.Helper()
	f.exec(`BEGIN`)
	for _, stmt := range migrationSection(f.t, "0141_topic_membership_usage.sql", false) {
		f.exec(stmt)
	}
	f.exec(`COMMIT`)
}

func (f *topicJoinFixture) up0142() {
	f.t.Helper()
	for _, stmt := range migrationSection(f.t, "0142_topic_membership_backfill.sql", false) {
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
// false), 4 published public. Users 11–17, 19, 20 are ordinary users, 18 is
// a system admin. 20 is an editor of topic 3, so topic 3 has no creator (no
// owner, no admin).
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
		('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000018', 'subscribed'),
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
		('00000000-0000-0000-0000-000000000028', '00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000012', NULL, '2026-10-01'),
		('00000000-0000-0000-0000-000000000029', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000012', NULL, '2026-10-03');
	INSERT INTO messages (id, chat_id, role, created_at) VALUES
		('00000000-0000-0000-0000-000000000041', '00000000-0000-0000-0000-000000000021', 'user', '2026-10-01'),
		('00000000-0000-0000-0000-000000000042', '00000000-0000-0000-0000-000000000021', 'ai', '2026-10-02'),
		-- A branch copy, dated before its chat: not counted.
		('00000000-0000-0000-0000-000000000043', '00000000-0000-0000-0000-000000000023', 'ai', '2026-09-30'),
		('00000000-0000-0000-0000-000000000044', '00000000-0000-0000-0000-000000000024', 'user', '2026-10-01'),
		('00000000-0000-0000-0000-000000000045', '00000000-0000-0000-0000-000000000029', 'user', '2026-10-03');
`

// The backfill's result for topicJoinSeed, worked out by hand from 0142's
// header: memberships only on the published public topics 1 and 4, never
// over an existing row (13), never for a preview chat (14); a system admin
// (18) joins like everyone else; the subscriptions it turned into
// memberships are gone, the rest stay; every chat and message once, the branch copy not at all.
const (
	topicJoinMembers = "1/11:view:true,1/12:view:true,1/13:admin:false,1/18:view:true,3/20:edit:false,4/11:view:true,4/12:view:true"
	topicJoinSubs    = "1/15:opted_out,2/16:subscribed,3/11:subscribed"
	topicJoinUsage   = "1:2026-10-01:3:1:0,1:2026-10-02:0:0:1,1:2026-10-03:1:1:0,2:2026-10-01:1:0:0,3:2026-10-01:2:0:0,4:2026-10-01:1:0:0"
)

func (f *topicJoinFixture) subscriptions() string {
	return f.query(`
		SELECT string_agg(right(kb_id::text, 1) || '/' || right(user_id::text, 2) || ':' || state, ',' ORDER BY kb_id, user_id)
		FROM kb_subscriptions`)
}

// Oracle: topicJoinMembers/Subs/Usage, the backfill rules applied by hand;
// after the backfill the triggers count new activity, and a repeated run
// (done_at set) re-adds no member who left and counts nothing twice.
func TestTopicMembershipBackfill(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.up0141()

	// The creator: the owner mirror (user_id) when set, else the earliest admin.
	if got, want := f.query(`
		SELECT string_agg(right(id::text, 1) || ':' || COALESCE(right(created_by::text, 2), '-'), ',' ORDER BY id)
		FROM knowledge_bases`), "1:13,2:16,3:-,4:-"; got != want {
		t.Errorf("creators = %s, want %s", got, want)
	}

	f.up0142()

	if got := f.memberships(); got != topicJoinMembers {
		t.Errorf("memberships = %s, want %s", got, topicJoinMembers)
	}
	if got := f.subscriptions(); got != topicJoinSubs {
		t.Errorf("subscriptions = %s, want %s", got, topicJoinSubs)
	}
	if got := f.usage(); got != topicJoinUsage {
		t.Errorf("counters = %s, want %s", got, topicJoinUsage)
	}
	if got := f.query(`SELECT (done_at IS NOT NULL)::text FROM kb_topic_join_backfill`); got != "true" {
		t.Errorf("done marker = %s, want true", got)
	}

	// New activity: counted by the triggers. The branch copy (dated before
	// its chat) is not.
	f.exec(`
		INSERT INTO chats (id, kb_id, user_id) VALUES
			('00000000-0000-0000-0000-000000000031', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000016');
		INSERT INTO messages (chat_id, role) VALUES ('00000000-0000-0000-0000-000000000031', 'user');
		INSERT INTO messages (chat_id, role, created_at) VALUES ('00000000-0000-0000-0000-000000000031', 'ai', now() - interval '1 hour')`)
	today := f.query(`SELECT current_date::text`)
	wantUsage := strings.Replace(topicJoinUsage, "2:2026-10-01:1:0:0", "2:2026-10-01:1:0:0,2:"+today+":1:1:0", 1)
	if got := f.usage(); got != wantUsage {
		t.Errorf("counters after new activity = %s, want %s", got, wantUsage)
	}

	// Replay after a leave and a chat deletion: 11 stays gone, the deleted
	// chat stays counted, nothing is added twice.
	f.exec(`
		DELETE FROM kb_members WHERE user_id = '00000000-0000-0000-0000-000000000011';
		DELETE FROM chats WHERE id = '00000000-0000-0000-0000-000000000021'`)
	f.up0142()
	f.up0141()
	if got, want := f.memberships(), "1/12:view:true,1/13:admin:false,1/18:view:true,3/20:edit:false,4/12:view:true"; got != want {
		t.Errorf("memberships after replay = %s, want %s", got, want)
	}
	if got := f.usage(); got != wantUsage {
		t.Errorf("counters after replay = %s, want %s", got, wantUsage)
	}
}

// Oracle: 0142's header — the backfill takes only chats and messages from
// before 0141's cutoff (counted_before), so activity the new image writes
// between 0141 and 0142 is counted once (by the triggers) and its author is
// not joined by the backfill; and a chat author who had opted out of a topic
// (15) is not joined, though the chat is counted.
func TestTopicMembershipBackfillCutoffAndOptOut(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.exec(`INSERT INTO chats (id, kb_id, user_id, created_at) VALUES
		('00000000-0000-0000-0000-000000000030', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000015', '2026-10-01')`)
	f.up0141()
	if got := f.query(`SELECT (counted_before IS NOT NULL)::text FROM kb_topic_join_backfill`); got != "true" {
		t.Fatalf("cutoff set = %s, want true", got)
	}
	// Written after 0141, before 0142: 17 chats in topic 1.
	f.exec(`
		INSERT INTO chats (id, kb_id, user_id) VALUES
			('00000000-0000-0000-0000-000000000032', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000017');
		INSERT INTO messages (chat_id, role) VALUES ('00000000-0000-0000-0000-000000000032', 'user')`)
	f.up0142()

	if got := f.memberships(); got != topicJoinMembers {
		t.Errorf("memberships = %s, want %s", got, topicJoinMembers)
	}
	today := f.query(`SELECT current_date::text`)
	want := strings.Replace(topicJoinUsage, "1:2026-10-01:3:1:0", "1:2026-10-01:4:1:0", 1)
	want = strings.Replace(want, "1:2026-10-03:1:1:0", "1:2026-10-03:1:1:0,1:"+today+":1:1:0", 1)
	if got := f.usage(); got != want {
		t.Errorf("counters = %s, want %s", got, want)
	}
}

// Oracle: the same hand-worked result as TestTopicMembershipBackfill. With
// two rows per batch, topic 1's chats (21, 22 | 25 | 29) span three batches
// and the messages (41, 42 | 43, 44 | 45) three more, on their own cursor.
// A run stopped in the second chat batch keeps the first; a run stopped in
// the second message batch keeps every chat and the first message batch;
// the next run continues after the recorded keys, so every row ends up
// counted once.
func TestTopicMembershipBackfillResumes(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.up0141()
	f.exec(`SET jlurag.topic_join_batch_size = '2'`)
	// Fails the batch that would record jlurag.test_stop_at as done, before
	// its COMMIT.
	f.exec(`
		CREATE FUNCTION stop_backfill() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF current_setting('jlurag.test_stop_at', true) IN (NEW.chats_after::text, NEW.messages_after::text) THEN
				RAISE EXCEPTION 'interrupted';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER stop_backfill BEFORE UPDATE ON kb_topic_join_backfill
		FOR EACH ROW EXECUTE FUNCTION stop_backfill()`)

	interrupted := func(stopAt, wantProgress, wantUsage string) {
		t.Helper()
		f.exec(`SET jlurag.test_stop_at = '` + stopAt + `'`)
		var runErr error
		for _, stmt := range migrationSection(t, "0142_topic_membership_backfill.sql", false) {
			if _, runErr = f.conn.ExecContext(f.ctx, stmt); runErr != nil {
				break
			}
		}
		if runErr == nil || !strings.Contains(runErr.Error(), "interrupted") {
			t.Fatalf("run stopped at %s: error = %v, want the interruption", stopAt, runErr)
		}
		if got := f.query(`SELECT chats_after::text || ':' || messages_after::text || ':' || (done_at IS NULL)::text
			FROM kb_topic_join_backfill`); got != wantProgress {
			t.Errorf("progress after stopping at %s = %s, want %s", stopAt, got, wantProgress)
		}
		if got := f.usage(); got != wantUsage {
			t.Errorf("counters after stopping at %s = %s, want %s", stopAt, got, wantUsage)
		}
	}
	const zero = "00000000-0000-0000-0000-000000000000"
	// Every subscription batch and the first chat batch (21, 22) are in.
	interrupted("00000000-0000-0000-0000-000000000024",
		"00000000-0000-0000-0000-000000000022:"+zero+":true",
		"1:2026-10-01:2:0:0")
	// Every chat and the first message batch (41, 42) are in.
	interrupted("00000000-0000-0000-0000-000000000044",
		"00000000-0000-0000-0000-000000000029:00000000-0000-0000-0000-000000000042:true",
		"1:2026-10-01:3:1:0,1:2026-10-02:0:0:1,1:2026-10-03:1:0:0,2:2026-10-01:1:0:0,3:2026-10-01:2:0:0,4:2026-10-01:1:0:0")

	f.exec(`DROP TRIGGER stop_backfill ON kb_topic_join_backfill`)
	f.up0142()
	if got := f.memberships(); got != topicJoinMembers {
		t.Errorf("memberships = %s, want %s", got, topicJoinMembers)
	}
	if got := f.subscriptions(); got != topicJoinSubs {
		t.Errorf("subscriptions = %s, want %s", got, topicJoinSubs)
	}
	if got := f.usage(); got != topicJoinUsage {
		t.Errorf("counters = %s, want %s", got, topicJoinUsage)
	}
}

// Oracle: the rollback contract of 0141's Down — a self-joined viewer is a
// subscriber again and keeps no view row, someone who left after the upgrade
// stays gone, the rows the backfill kept (opt-out, KB admin, private, staged)
// are untouched.
func TestTopicMembershipDown(t *testing.T) {
	f := newTopicJoinFixture(t)
	f.exec(topicJoinSeed)
	f.up0141()
	f.up0142()

	// After the upgrade: 12 leaves topic 4, 15 joins it.
	f.exec(`
		DELETE FROM kb_members
		WHERE kb_id = '00000000-0000-0000-0000-000000000004' AND user_id = '00000000-0000-0000-0000-000000000012';
		INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES
			('00000000-0000-0000-0000-000000000004', '00000000-0000-0000-0000-000000000015', 'view', true)`)
	f.exec(`BEGIN`)
	for _, stmt := range migrationSection(t, "0141_topic_membership_usage.sql", true) {
		f.exec(stmt)
	}
	f.exec(`COMMIT`)
	if got, want := f.query(`
		SELECT string_agg(right(kb_id::text, 1) || '/' || right(user_id::text, 2) || ':' || role, ',' ORDER BY kb_id, user_id)
		FROM kb_members`), "1/13:admin,3/20:edit"; got != want {
		t.Errorf("members after down = %s, want %s", got, want)
	}
	if got, want := f.subscriptions(),
		"1/11:subscribed,1/12:subscribed,1/15:opted_out,1/18:subscribed,2/16:subscribed,3/11:subscribed,4/11:subscribed,4/15:subscribed"; got != want {
		t.Errorf("subscriptions after down = %s, want %s", got, want)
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

// Oracle: the review rules of 0141's header and 0142's — an expert review's
// temporary access (0136) is no self-join: the backfill turns a subscriber's
// into the self-join rather than leaving them with access that ends (or has
// ended), leaves one without a subscription or chat alone, and a row is
// never both (the CHECK).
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
	f.up0141()
	f.up0142()
	want := "1/11:view:true:-,1/12:view:true:-,1/13:admin:false:-,1/16:view:true:-,1/17:view:false:active,1/18:view:true:-,3/20:edit:false:-,4/11:view:true:-,4/12:view:true:-"
	if got := f.reviewState(); got != want {
		t.Errorf("after backfill = %s, want %s", got, want)
	}

	if _, err := f.conn.ExecContext(f.ctx, `
		UPDATE kb_members SET joined_public = true
		WHERE user_id = '00000000-0000-0000-0000-000000000017'`); err == nil {
		t.Error("a row both self-joined and a review grant was accepted")
	}
}
