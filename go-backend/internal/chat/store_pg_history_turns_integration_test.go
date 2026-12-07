//go:build integration

package chat

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/chatturn"
)

func TestHistoryListsIncludeTurnState(t *testing.T) {
	// All three history queries expose the same latest turn, including a
	// running turn over an older unread completion and a chat with no turns.
	ctx := t.Context()
	pool := conflictTestPool(t)
	empty := seedChat(t, pool, "history-turn-state")
	kbID, userID := chatOwner(t, pool, empty)
	ensureOwner(t, pool, kbID, userID)
	store := NewStore(pool)
	running, err := store.CreateChat(ctx, kbID, userID, "running")
	require.NoError(t, err)
	failed, err := store.CreateChat(ctx, kbID, userID, "failed")
	require.NoError(t, err)
	require.NoError(t, store.SetChatPinned(ctx, failed.ID, userID, true, nil))
	library, err := store.CreateLibraryChat(ctx, userID, "library")
	require.NoError(t, err)
	var agentID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO chats (user_id, title)
		VALUES ($1, 'personal agent') RETURNING id::text`, userID).Scan(&agentID))

	turn := func(chatID, kind, status string, reason *chatturn.Reason, revision int, age string) string {
		t.Helper()
		var id string
		require.NoError(t, pool.QueryRow(ctx, `WITH q AS (
			INSERT INTO messages (chat_id, role, content) VALUES ($1, 'user', 'question') RETURNING id
		), a AS (
			INSERT INTO messages (chat_id, role, content, parent_message_id, turn_status, turn_reason)
			SELECT $1, 'ai', 'answer', id, $4, $5 FROM q RETURNING id
		) INSERT INTO chat_turns (chat_id, user_id, question_message_id, answer_message_id,
			client_request_id, kind, status, reason, owner_token, started_at, deadline_at,
			lease_until, finished_at, completion_revision)
		SELECT $1, $2, q.id, a.id, gen_random_uuid()::text, $3, $4, $5, gen_random_uuid(),
			now() - $7::interval, now(), now(), CASE WHEN $6 > 0 THEN now() END, $6
		FROM q, a RETURNING id::text`, chatID, userID, kind, status, reason, revision, age).Scan(&id))
		return id
	}
	turn(running.ID, "rag", "finished", nil, 1, "2 minutes")
	runningID := turn(running.ID, "rag", "running", nil, 0, "1 minute")
	interrupted := chatturn.Interrupted
	failedID := turn(failed.ID, "rag", "failed", &interrupted, 1, "1 minute")
	_, err = pool.Exec(ctx, `INSERT INTO chat_read_state (chat_id, user_id, read_revision)
		VALUES ($1, $2, 1)`, failed.ID, userID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO chat_read_state (chat_id, user_id, read_revision, manual_unread, manual_unread_revision)
		VALUES ($1, $3, 0, true, 1), ($2, $3, 0, true, 1)`, empty, library.ID, userID)
	require.NoError(t, err)
	turn(agentID, "agent", "stopped", nil, 1, "1 minute")
	require.NoError(t, store.SetChatPinned(ctx, agentID, userID, true, nil))

	want := map[string]chatturn.HistoryState{
		empty:      {Unread: true, ManualUnread: true, ManualUnreadRevision: 1, Seq: 1},
		running.ID: {Turn: &chatturn.HistoryTurn{ID: runningID, Status: chatturn.Running, Revision: 1}, Unread: true, Seq: 3},
		failed.ID:  {Turn: &chatturn.HistoryTurn{ID: failedID, Status: chatturn.Failed, Reason: &interrupted, Revision: 1}, Seq: 3},
	}
	check := func(rows []ChatRow) {
		t.Helper()
		got := make(map[string]chatturn.HistoryState, len(rows))
		for _, row := range rows {
			require.NotNil(t, row.HistoryState)
			got[row.ID] = *row.HistoryState
		}
		require.Equal(t, want, got)
	}
	kbRows, err := store.GetChats(ctx, kbID, userID)
	require.NoError(t, err)
	check(kbRows)
	for _, paged := range []bool{false, true} {
		var rows []ChatListRow
		if paged {
			rows, err = store.GetChatHistoryPage(ctx, userID, "user", HistoryPageParams{Limit: 20})
		} else {
			rows, err = store.GetAllChats(ctx, userID, "user", 20)
		}
		require.NoError(t, err)
		chats := make([]ChatRow, 0, len(rows))
		for _, row := range rows {
			chats = append(chats, row.ChatRow)
		}
		// A topicless agent thread cannot be opened from history, even if pinned.
		for _, row := range chats {
			require.NotEqual(t, agentID, row.ID, "topicless agent thread listed")
		}
		check(chats)
	}
	libraryRows, err := store.GetLibraryChats(ctx, userID)
	require.NoError(t, err)
	require.Len(t, libraryRows, 1)
	require.Equal(t, library.ID, libraryRows[0].ID)
	require.Equal(t, &chatturn.HistoryState{Unread: true, ManualUnread: true, ManualUnreadRevision: 1, Seq: 1}, libraryRows[0].HistoryState)
	detail, err := store.GetChatByID(ctx, empty)
	require.NoError(t, err)
	require.Equal(t, &chatturn.HistoryState{Unread: true, ManualUnread: true, ManualUnreadRevision: 1, Seq: 1}, detail.HistoryState)
}

func TestHistoryTurnQueryUsesIndexes(t *testing.T) {
	if os.Getenv("ATLAS_EXPLAIN_CHAT_HISTORY") != "1" {
		t.Skip("set ATLAS_EXPLAIN_CHAT_HISTORY=1 on a disposable Postgres")
	}
	ctx := t.Context()
	pool := conflictTestPool(t)
	chatID := seedChat(t, pool, "history-turn-explain")
	kbID, userID := chatOwner(t, pool, chatID)
	ensureOwner(t, pool, kbID, userID)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(ctx)) }()
	_, err = tx.Exec(ctx, `WITH fresh AS (
		INSERT INTO chats (kb_id, user_id, title)
		SELECT $1, $2, 'chat ' || n FROM generate_series(1, 3500) n RETURNING id
	), questions AS (
		INSERT INTO messages (chat_id, role, content)
		SELECT id, 'user', '' FROM fresh RETURNING id, chat_id
	), answers AS (
		INSERT INTO messages (chat_id, role, content, parent_message_id)
		SELECT chat_id, 'ai', '', id FROM questions RETURNING id, chat_id, parent_message_id
	) INSERT INTO chat_turns (chat_id, user_id, question_message_id, answer_message_id,
		client_request_id, kind, status, owner_token, started_at, deadline_at,
		lease_until, finished_at, completion_revision)
	SELECT chat_id, $2, parent_message_id, id, gen_random_uuid()::text, 'rag', 'finished',
		gen_random_uuid(), now(), now(), now(), now(), 1 FROM answers`, kbID, userID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `ANALYZE chats, chat_turns, messages, chat_read_state`)
	require.NoError(t, err)
	sql, args := historyPageQuery(userID, "user", HistoryPageParams{Limit: 20})
	rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+sql, args...)
	require.NoError(t, err)
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	for _, line := range plan {
		if strings.Contains(line, "chat_turns_") {
			t.Log(line)
		}
	}
	text := strings.Join(plan, "\n")
	// The running lookup can use either partial index when few turns are active.
	require.Regexp(t, `chat_turns_running_(chat|user)_idx`, text)
	require.Contains(t, text, "using chat_turns_completion_idx")
}
