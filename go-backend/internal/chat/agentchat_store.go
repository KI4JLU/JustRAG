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

// topicState is whether an agent may search a topic it can open.
type topicState uint8

const (
	topicAvailable topicState = iota
	// topicWithdrawn: a public topic taken offline, for a reader who joined
	// it themselves (kbaccess.StagedReadOnly).
	topicWithdrawn
	// topicNotJoined: a published public topic the user holds no membership
	// of (kbaccess.RequiresJoin). The agent may recommend it, but neither
	// searches nor cites it until the user joins.
	topicNotJoined
)

// errTopicWithdrawn and errTopicNotJoined refuse a search in a topic the
// user can open but the agent may not search. The turn goes on without it.
var (
	errTopicWithdrawn = errors.New("topic withdrawn")
	errTopicNotJoined = errors.New("topic not joined")
)

// err is the refusal of a search in a topic in state s, nil when available.
func (s topicState) err() error {
	switch s {
	case topicWithdrawn:
		return errTopicWithdrawn
	case topicNotJoined:
		return errTopicNotJoined
	}
	return nil
}

// topicUnavailable reports whether err refuses a search in a topic the turn
// goes on without.
func topicUnavailable(err error) bool {
	return errors.Is(err, errTopicWithdrawn) || errors.Is(err, errTopicNotJoined)
}

// canSearchAgentKB reads the current system and membership roles in one
// statement scoped by the KB and user primary keys. A withdrawn or unjoined
// topic is not searched either.
func (s *PGStore) canSearchAgentKB(ctx context.Context, userID, kbID string) (bool, error) {
	visible, state, err := s.agentKBAccess(ctx, userID, kbID)
	return visible && state == topicAvailable, err
}

// agentKBAccess reports whether the user may open the topic and whether the
// agent may search it for them.
func (s *PGStore) agentKBAccess(ctx context.Context, userID, kbID string) (visible bool, state topicState, err error) {
	sql := `WITH ` + kbaccess.UserVisibleKBsCTE + `
		SELECT v.visibility = 'public', v.is_published, v.joined_public, u.role,
		       COALESCE((SELECT m.role FROM kb_members m
		                 WHERE m.kb_id = v.id AND m.user_id = $1::uuid AND ` + kbaccess.ActiveMemberSQL("m") + `), '')
		FROM visible_kbs v JOIN users u ON u.id = $1::uuid
		WHERE v.id = $2 AND v.role IS NOT NULL`
	var memberRole, sysRole string
	var kb kbaccess.KnowledgeBase
	var joined bool
	err = s.pool.QueryRow(ctx, sql, userID, kbID).Scan(&kb.IsGlobal, &kb.IsPublished, &joined, &sysRole, &memberRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, topicAvailable, nil
	}
	if err != nil {
		return false, topicAvailable, fmt.Errorf("check agent topic access: %w", err)
	}
	switch {
	case kbaccess.RequiresJoin(&kb, memberRole):
		return true, topicNotJoined, nil
	case kbaccess.StagedReadOnly(&kb, sysRole, memberRole, joined):
		return true, topicWithdrawn, nil
	}
	return true, topicAvailable, nil
}

// topicUpdatedSince reports whether the topic was released again (republished_at)
// after one of the chat's answers.
func (s *PGStore) topicUpdatedSince(ctx context.Context, chatID, kbID string) (bool, error) {
	var updated bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages m JOIN knowledge_bases kb ON kb.id = $2
		WHERE m.chat_id = $1 AND m.role = 'ai' AND m.created_at < kb.republished_at)`, chatID, kbID).Scan(&updated)
	if err != nil {
		return false, fmt.Errorf("check topic update: %w", err)
	}
	return updated, nil
}
