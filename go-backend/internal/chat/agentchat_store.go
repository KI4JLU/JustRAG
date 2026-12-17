package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/pgxutil"
)

func createAgentChat(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope, title string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO chats (user_id, harness_agent_id, kb_id, title, type)
		VALUES ($1, $2, NULLIF($3,'')::uuid, $4, 'agent') RETURNING id::text`,
		sc.UserID, sc.AgentID, sc.KBID, title).Scan(&id)
	return id, err
}

func agentThreadKB(ctx context.Context, db agentChatQuery, userID, agentID, chatID string) (string, error) {
	var bound string
	err := db.QueryRow(ctx, `SELECT COALESCE(kb_id::text,'') FROM chats
		WHERE id = $1 AND user_id = $2 AND harness_agent_id = $3`, chatID, userID, agentID).Scan(&bound)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", agui.ErrThreadNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read agent thread resource: %w", err)
	}
	return bound, nil
}

// Admission holds a row lock. Repeat the preflight comparison under that lock
// so concurrent first attachments cannot change the resource under a turn.
func bindAgentKB(ctx context.Context, tx pgx.Tx, sc adkbridge.Scope, chatID string) error {
	bound, err := agentThreadKB(ctx, tx, sc.UserID, sc.AgentID, chatID)
	if err != nil {
		return err
	}
	if bound == sc.KBID {
		return nil
	}
	if bound != "" {
		return errAgentKBMismatch
	}
	if _, err := tx.Exec(ctx, `UPDATE chats SET kb_id = $2 WHERE id = $1`, chatID, sc.KBID); err != nil {
		return fmt.Errorf("bind agent thread: %w", err)
	}
	// The usage trigger (migration 0141) counts a chat on insert, when this one
	// had no topic. Its earlier messages stay uncounted: they were not about it.
	if _, err := tx.Exec(ctx, `INSERT INTO kb_usage_daily (kb_id, day, chats) VALUES ($1, now()::date, 1)
		ON CONFLICT (kb_id, day) DO UPDATE SET chats = kb_usage_daily.chats + 1`, sc.KBID); err != nil {
		return fmt.Errorf("count agent thread for its topic: %w", err)
	}
	return nil
}

// GetAgentChats returns an owner's history for one agent, including threads
// without an attached resource.
func (s *PGStore) GetAgentChats(ctx context.Context, userID, agentID string) ([]ChatRow, error) {
	const sql = `WITH ` + kbaccess.UserVisibleKBsCTE + ` SELECT ` + chatColumns + historyTurnState + `
		FROM chats c ` + chatturn.HistoryJoins + `
		WHERE c.user_id = $1 AND c.harness_agent_id = $2
		  AND (c.kb_id IS NULL OR EXISTS (SELECT 1 FROM visible_kbs v WHERE v.id = c.kb_id AND v.role IS NOT NULL))
		ORDER BY c.updated_at DESC, c.id DESC`
	rows, err := pgxutil.QueryRows[chatHistoryDBRow](ctx, s.pool, sql, userID, agentID)
	if err != nil {
		return nil, fmt.Errorf("list agent chats: %w", err)
	}
	chats := make([]ChatRow, len(rows))
	for i, r := range rows {
		chats[i] = r.chatRow()
	}
	return chats, nil
}

// canSearchAgentKB reads the current system and membership roles in one
// statement scoped by the KB and user primary keys.
func (s *PGStore) canSearchAgentKB(ctx context.Context, userID, kbID string) (bool, error) {
	const sql = `WITH ` + kbaccess.UserVisibleKBsCTE + `
		SELECT EXISTS (SELECT 1 FROM visible_kbs WHERE id = $2 AND role IS NOT NULL)`
	var allowed bool
	if err := s.pool.QueryRow(ctx, sql, userID, kbID).Scan(&allowed); err != nil {
		return false, fmt.Errorf("check agent retrieval access: %w", err)
	}
	return allowed, nil
}
