package chat

import (
	"context"
	"fmt"
	"strconv"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbsubs"
	"github.com/justrag/go-backend/internal/pgxutil"
)

const plainChat = "pinned_at IS NULL AND section_id IS NULL"
const keptChat = "(pinned_at IS NOT NULL OR section_id IS NOT NULL)"

// GetChatHistoryPage reads plain and kept chats in one snapshot. Inlining
// mine lets each arm seek its own partial index before checking for branches.
func (s *PGStore) GetChatHistoryPage(ctx context.Context, userID, sysRole string, p HistoryPageParams) ([]ChatListRow, error) {
	p.includeAgentChats = readBool(ctx, s, "agent_chat_enabled", false)
	sql, args := historyPageQuery(userID, sysRole, p)
	rows, err := pgxutil.QueryRows[allChatsDBRow](ctx, s.pool, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("GetChatHistoryPage: %w", err)
	}
	return chatListRows(rows), nil
}

func historyPageQuery(userID, sysRole string, p HistoryPageParams) (string, []any) {
	// $3 scopes VisibleKBsCTE. Keep all visible topics available to the
	// unfiltered kept arm, even if the plain page is scoped to one KB.
	args := []any{userID, sysRole, nil, p.Limit + 1}
	bind := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}
	key := "updated_at"
	if p.Sort == "created" {
		key = "created_at"
	}
	plain := "SELECT * FROM mine WHERE " + plainChat
	if p.KBID != "" {
		plain += " AND kb_id = " + bind(p.KBID) + "::uuid"
	}
	if p.Since != nil {
		plain += " AND updated_at >= " + bind(*p.Since) + "::timestamp"
	}
	if p.Cursor != nil {
		plain += " AND (" + key + ", id) < (" + bind(p.Cursor.key) + "::timestamp, " + bind(p.Cursor.id) + "::uuid)"
	}
	if p.Section != "" {
		// web/src/utils/topicSection.ts uses the effective role for private
		// topics and membership of the caller's public overview otherwise.
		plain += ` AND kb_id IS NOT NULL AND CASE
			WHEN kb_visibility = 'public' THEN CASE WHEN kb_id IN (
			    SELECT kb.id FROM knowledge_bases kb WHERE kb.visibility = 'public' AND ` + kbsubs.SubscribedSQL + `
			) THEN 'shared-topics' ELSE 'discover' END
			WHEN kb_role = '` + kbaccess.RoleOwner + `' THEN 'my-topics'
			ELSE 'shared-topics' END = ` + bind(p.Section)
	}
	recent := "(" + plain + " ORDER BY " + key + " DESC, id DESC LIMIT $4)"
	order := key
	if p.Cursor == nil {
		recent += " UNION ALL (SELECT * FROM mine WHERE " + keptChat + " ORDER BY updated_at DESC, id DESC LIMIT " + bind(MaxPinnedOrder) + ")"
		if p.Sort == "created" {
			order = "CASE WHEN " + keptChat + " THEN updated_at ELSE created_at END"
		}
	}
	return "WITH " + kbaccess.VisibleKBsCTE + ", mine AS NOT MATERIALIZED (" + visibleChatHistory(p.includeAgentChats) +
		"), recent AS (" + recent + ") " + chatHistoryResult + " ORDER BY " + order + " DESC, id DESC", args
}
