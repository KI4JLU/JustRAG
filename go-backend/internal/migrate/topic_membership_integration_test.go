//go:build integration

package migrate

import (
	"context"
	"strings"
	"testing"

	mainmigrations "github.com/justrag/go-backend/migrations/main"
)

func TestTopicMembershipBackfill(t *testing.T) {
	ctx := context.Background()
	db := seedTestDB(t)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(query string) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}

	// Run the actual goose Up SQL against isolated pre-0130 fixtures.
	exec(`
		CREATE SCHEMA test_topic_membership;
		SET LOCAL search_path TO test_topic_membership;
		CREATE TABLE knowledge_bases (id uuid PRIMARY KEY, visibility text, auto_subscribe bool, user_id uuid);
		CREATE TABLE kb_members (kb_id uuid, user_id uuid, role text, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (kb_id, user_id));
		CREATE TABLE kb_subscriptions (kb_id uuid, user_id uuid, state text);
		CREATE TABLE chats (id uuid PRIMARY KEY, kb_id uuid, user_id uuid, preview_role text, created_at timestamp);
		CREATE TABLE messages (chat_id uuid, role text, created_at timestamp);
		CREATE TABLE users (id uuid PRIMARY KEY, role text);
		INSERT INTO users SELECT ('00000000-0000-0000-0000-0000000000' || n)::uuid, 'user' FROM generate_series(11, 17) n;
		-- 18 is a system admin with a chat: no view row, it would demote them.
		INSERT INTO users VALUES ('00000000-0000-0000-0000-000000000018', 'admin');

		INSERT INTO knowledge_bases VALUES
			('00000000-0000-0000-0000-000000000001', 'public', true, NULL),
			('00000000-0000-0000-0000-000000000002', 'private', false, '00000000-0000-0000-0000-000000000016');
		INSERT INTO kb_members (kb_id, user_id, role) VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000013', 'admin');
		INSERT INTO kb_subscriptions VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000011', 'subscribed'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000013', 'subscribed'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000015', 'opted_out'),
			('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000016', 'subscribed');
		INSERT INTO chats VALUES
			('00000000-0000-0000-0000-000000000021', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000012', NULL, '2026-10-01'),
			('00000000-0000-0000-0000-000000000022', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000014', 'view', '2026-10-01'),
			('00000000-0000-0000-0000-000000000023', '00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000017', NULL, '2026-10-01'),
			('00000000-0000-0000-0000-000000000024', NULL, '00000000-0000-0000-0000-000000000017', NULL, '2026-10-01'),
			('00000000-0000-0000-0000-000000000025', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000018', NULL, '2026-10-01');
		INSERT INTO messages VALUES
			('00000000-0000-0000-0000-000000000021', 'user', '2026-10-01'),
			('00000000-0000-0000-0000-000000000021', 'ai', '2026-10-02'),
			('00000000-0000-0000-0000-000000000024', 'user', '2026-10-01');
	`)
	src, err := mainmigrations.FS.ReadFile("0130_topic_membership_usage.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(src), "-- +goose Down")
	exec(up)

	// The creator: the owner mirror (user_id) when set, else the earliest admin.
	var creators string
	if err := tx.QueryRowContext(ctx, `
		SELECT string_agg(right(id::text, 1) || ':' || right(created_by::text, 2), ',' ORDER BY id)
		FROM knowledge_bases`).Scan(&creators); err != nil {
		t.Fatal(err)
	}
	if want := "1:13,2:16"; creators != want {
		t.Errorf("creators = %s, want %s", creators, want)
	}

	var memberships, usage string
	if err := tx.QueryRowContext(ctx, `
		SELECT string_agg(right(user_id::text, 2) || ':' || role || ':' || joined_public::text, ',' ORDER BY user_id)
		FROM kb_members`).Scan(&memberships); err != nil {
		t.Fatal(err)
	}
	if want := "11:view:true,12:view:true,13:admin:false"; memberships != want {
		t.Errorf("memberships = %s, want %s", memberships, want)
	}
	if err := tx.QueryRowContext(ctx, `
		SELECT string_agg(CONCAT_WS(':', right(kb_id::text, 1), day, chats, user_messages, ai_messages), ',' ORDER BY kb_id, day)
		FROM kb_usage_daily`).Scan(&usage); err != nil {
		t.Fatal(err)
	}
	if want := "1:2026-10-01:3:1:0,1:2026-10-02:0:0:1,2:2026-10-01:1:0:0"; usage != want {
		t.Errorf("counters = %s, want %s", usage, want)
	}
}
