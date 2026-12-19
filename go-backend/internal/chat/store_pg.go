package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"

	"github.com/justrag/go-backend/internal/agentresults"
	"github.com/justrag/go-backend/internal/chatturn"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbbehavior"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/store"
)

// siteConfigStoreCacheTTL bounds how long an admin edit waits to propagate
// to the chat hot path. Matches the search package's
// loadSiteConfigCached convention so operators see consistent staleness
// behaviour across subsystems that read site_configs.
const siteConfigStoreCacheTTL = 10 * time.Second

// siteConfigStoreCacheEntry is the immutable whole-table snapshot stored in
// the atomic pointer. site_configs is bounded (a few dozen admin-managed
// keys) so a full-table fetch is cheaper than per-key queries with a per-key
// cache; readers do a map lookup on the snapshot.
type siteConfigStoreCacheEntry struct {
	values    map[string]*string
	expiresAt time.Time
}

// PGStore is a PostgreSQL-backed implementation of the chat Store interface.
type PGStore struct {
	pool *pgxpool.Pool

	// siteConfigCache memoises a whole-table snapshot of site_configs for
	// siteConfigStoreCacheTTL. The chat dispatch path reads ~10+ feature-flag
	// keys per request through GetSiteConfigValue; without this cache every
	// flag is a separate DB round-trip before retrieval starts.
	//
	// atomic.Pointer + singleflight follows the pattern in
	// internal/vector/search.go: hot reads are a wait-free pointer load + a
	// time comparison; refreshes coalesce into one DB round-trip per TTL
	// window. Admin writes go through siteconfig.PGStore (uncached) and
	// become visible to chat within one TTL.
	siteConfigCache atomic.Pointer[siteConfigStoreCacheEntry]
	siteConfigSF    singleflight.Group
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertions catch drift between the chat.Store
// contract and its production implementation. Mirrors the convention used in
// adminconfigs, apikeys, siteconfig, etc.
var _ Store = (*PGStore)(nil)

// chatDBRow is an internal struct with db tags for scanning the chats table.
type chatDBRow struct {
	AgentID   *string   `db:"harness_agent_id"`
	ID        string    `db:"id"`
	KbID      string    `db:"kb_id"`
	UserID    string    `db:"user_id"`
	Title     string    `db:"title"`
	Type      string    `db:"type"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	// BranchedFromChatID: see ChatRow.
	BranchedFromChatID *string `db:"branched_from_chat_id"`
	// RoleID: see ChatRow.
	RoleID *string `db:"role_id"`
	// PreviewRole: see ChatRow.
	PreviewRole *string `db:"preview_role"`
}

// messageDBRow is an internal struct with db tags for scanning the messages
// table. Sources and Verification are scanned as raw JSONB bytes
// (json.RawMessage) and decoded into the typed MessageRow fields by
// toMessageRow — that keeps the SQL-scanning layer independent of the
// concrete shapes and avoids paying for a decode on rows whose JSONB column
// is empty/null.
type messageDBRow struct {
	ID                string          `db:"id"`
	ChatID            string          `db:"chat_id"`
	ParentMessageID   *string         `db:"parent_message_id"`
	Role              string          `db:"role"`
	Content           string          `db:"content"`
	Sources           json.RawMessage `db:"sources"`
	IsEnhanced        bool            `db:"is_enhanced"`
	EnhancedQuery     *string         `db:"enhanced_query"`
	Reasoning         *string         `db:"reasoning"`
	Feedback          *string         `db:"feedback"`
	FeedbackComment   *string         `db:"feedback_comment"`
	FeedbackUpdatedAt *time.Time      `db:"feedback_updated_at"`
	FeedbackReason    *string         `db:"feedback_reason"`
	FeedbackNamed     bool            `db:"feedback_named"`
	FeedbackShared    bool            `db:"feedback_shared"`
	Verification      json.RawMessage `db:"verification"`
	TraceID           *string         `db:"trace_id"`
	TurnStatus        *string         `db:"turn_status"`
	TurnReason        *string         `db:"turn_reason"`
	StructuredTable   json.RawMessage `db:"structured_table"`
	Conflicts         json.RawMessage `db:"conflicts"`
	Trajectory        json.RawMessage `db:"trajectory"`
	CreatedAt         time.Time       `db:"created_at"`
}

func toChatRow(r chatDBRow) ChatRow {
	agentID := ""
	if r.AgentID != nil {
		agentID = *r.AgentID
	}
	return ChatRow{
		AgentID:            agentID,
		ID:                 r.ID,
		KbID:               r.KbID,
		UserID:             r.UserID,
		Title:              r.Title,
		Type:               r.Type,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
		BranchedFromChatID: r.BranchedFromChatID,
		RoleID:             r.RoleID,
		PreviewRole:        r.PreviewRole,
	}
}

// chatHistoryDBRow is a chat and its owner's turn and read state.
type chatHistoryDBRow struct {
	chatDBRow
	AgentSteps           int64                 `db:"harness_steps"`
	AgentPaused          bool                  `db:"agent_paused"`
	Turn                 *chatturn.HistoryTurn `db:"turn"`
	Unread               bool                  `db:"unread"`
	ManualUnread         bool                  `db:"manual_unread"`
	ManualUnreadRevision int64                 `db:"manual_unread_revision"`
	Seq                  int64                 `db:"seq"`
}

func (r chatHistoryDBRow) chatRow() ChatRow {
	row := toChatRow(r.chatDBRow)
	row.agentSteps, row.agentPaused = r.AgentSteps, r.AgentPaused
	row.HistoryState = &chatturn.HistoryState{Turn: r.Turn, Unread: r.Unread, ManualUnread: r.ManualUnread, ManualUnreadRevision: r.ManualUnreadRevision, Seq: r.Seq}
	return row
}

// chatListDBRow adds the history's branch and pin fields.
type chatListDBRow struct {
	chatHistoryDBRow
	HasBranches bool       `db:"has_branches"`
	PinnedAt    *time.Time `db:"pinned_at"`
	PinPosition *int       `db:"pin_position"`
	SectionID   *string    `db:"section_id"`
}

func (r chatListDBRow) chatRow() ChatRow {
	row := r.chatHistoryDBRow.chatRow()
	row.HasBranches = r.HasBranches
	row.PinnedAt = r.PinnedAt
	row.PinPosition = r.PinPosition
	row.SectionID = r.SectionID
	return row
}

func toMessageRow(r messageDBRow) (MessageRow, error) {
	out := MessageRow{
		ID:                r.ID,
		ChatID:            r.ChatID,
		ParentMessageID:   r.ParentMessageID,
		Role:              r.Role,
		Content:           r.Content,
		IsEnhanced:        r.IsEnhanced,
		EnhancedQuery:     r.EnhancedQuery,
		Reasoning:         r.Reasoning,
		Feedback:          r.Feedback,
		FeedbackComment:   r.FeedbackComment,
		FeedbackUpdatedAt: r.FeedbackUpdatedAt,
		FeedbackReason:    r.FeedbackReason,
		FeedbackShared:    r.FeedbackShared,
		FeedbackNamed:     r.FeedbackNamed,
		TraceID:           r.TraceID,
		TurnStatus:        r.TurnStatus,
		TurnReason:        r.TurnReason,
		CreatedAt:         r.CreatedAt,
	}
	if len(r.Sources) > 0 && !isJSONNull(r.Sources) {
		// Decode purely to validate: a malformed or type-drifted column must
		// still surface as an error rather than reaching the client. The
		// decoded value is deliberately discarded — see MessageRow.Sources.
		var sources []ChatSource
		if err := json.Unmarshal(r.Sources, &sources); err != nil {
			return MessageRow{}, fmt.Errorf("decode sources for message %s: %w", r.ID, err)
		}
		out.Sources = r.Sources
	}
	if len(r.Verification) > 0 && !isJSONNull(r.Verification) {
		var v MessageVerification
		if err := json.Unmarshal(r.Verification, &v); err != nil {
			return MessageRow{}, fmt.Errorf("decode verification for message %s: %w", r.ID, err)
		}
		out.Verification = &v
	}
	if len(r.StructuredTable) > 0 && !isJSONNull(r.StructuredTable) {
		var t StructuredTable
		if err := json.Unmarshal(r.StructuredTable, &t); err != nil {
			return MessageRow{}, fmt.Errorf("decode structured_table for message %s: %w", r.ID, err)
		}
		out.StructuredTable = &t
	}
	if len(r.Conflicts) > 0 && !isJSONNull(r.Conflicts) {
		// The column holds the bare array — the same shape the SSE frame and
		// the response body carry (W5 "one wire shape" ruling).
		var c []MessageConflict
		if err := json.Unmarshal(r.Conflicts, &c); err != nil {
			return MessageRow{}, fmt.Errorf("decode conflicts for message %s: %w", r.ID, err)
		}
		out.Conflicts = c
	}
	if len(r.Trajectory) > 0 && !isJSONNull(r.Trajectory) {
		var steps []TrajectoryEvent
		if err := json.Unmarshal(r.Trajectory, &steps); err != nil {
			return MessageRow{}, fmt.Errorf("decode trajectory for message %s: %w", r.ID, err)
		}
		out.Trajectory = steps
	}
	return out, nil
}

// isJSONNull returns true when raw is the JSON literal `null`. pgx scans a
// SQL-NULL jsonb column as a nil RawMessage and a JSON-`null` value as the
// literal bytes; both must be treated as "no value" by toMessageRow.
func isJSONNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 4 && string(trimmed) == "null"
}

// GetChats returns all chats for the given kbID and userID, ordered by
// updated_at DESC. Besides branchedFromChatId (a chat made by branching),
// each carries HasBranches: whether two of its messages share a parent (two
// root messages count too — GROUP BY puts the NULL parents in one group), so
// chats that branched inside themselves — edits, regenerations and forks from
// before branching opened a new chat — are marked as well. is_enhanced is
// not a filter: it flags a question asked with prompt enhancement, which is
// a real question row like any other. The subquery reads one chat's
// messages through messages_chat_id_idx.
func (s *PGStore) GetChats(ctx context.Context, kbID, userID string) ([]ChatRow, error) {
	const sql = `
		SELECT ` + historyChatColumns + historyChatState + `
		FROM chats c ` + chatturn.HistoryJoins + `
		WHERE c.kb_id = $1 AND c.user_id = $2
		ORDER BY c.updated_at DESC`

	rows, err := pgxutil.QueryRows[chatListDBRow](ctx, s.pool, sql, kbID, userID)
	if err != nil {
		return nil, fmt.Errorf("GetChats: %w", err)
	}
	result := make([]ChatRow, len(rows))
	for i, r := range rows {
		result[i] = r.chatRow()
	}
	return result, nil
}

// allChatsDBRow scans a row of GetAllChats.
type allChatsDBRow struct {
	chatListDBRow
	KBName       string `db:"kb_name"`
	KBVisibility string `db:"kb_visibility"`
	KBRole       string `db:"kb_role"`
	KBPublished  bool   `db:"kb_published"`
	JoinedPublic bool   `db:"joined_public"`
}

const historySelection = `
	SELECT c.id, c.kb_id, c.user_id, c.title, c.type, c.created_at, c.updated_at,
	       c.branched_from_chat_id, c.role_id, c.preview_role, c.harness_agent_id, c.harness_steps,
	       c.harness_paused_limit, c.turn_revision_floor, c.pinned_at, c.pin_position, c.section_id, `

func visibleChatHistory(includeAgentChats bool) string {
	sql := historySelection + `v.name AS kb_name, v.visibility AS kb_visibility, v.role AS kb_role,
			v.is_published AS kb_published, v.joined_public
		FROM chats c JOIN visible_kbs v ON v.id = c.kb_id
		WHERE c.user_id = $1::uuid AND v.role IS NOT NULL`
	if includeAgentChats {
		sql += " UNION ALL " + historySelection + `'' AS kb_name, '' AS kb_visibility, '' AS kb_role,
			false AS kb_published, false AS joined_public
			FROM chats c WHERE c.user_id=$1::uuid AND c.kb_id IS NULL AND c.harness_agent_id IS NOT NULL`
	}
	return sql
}

const chatColumns = `
	c.id, COALESCE(c.kb_id::text, '') AS kb_id, c.user_id, c.title, c.type,
	c.created_at, c.updated_at, c.branched_from_chat_id, c.role_id, c.preview_role, c.harness_agent_id`

const historyChatColumns = chatColumns + `, c.pinned_at, c.pin_position, c.section_id::text AS section_id`

// A turn's blank answer is no branch: an approval resume answers the same
// question again beside the paused run's empty message.
const historyChatState = `,
	EXISTS (
		SELECT 1 FROM messages m
		WHERE m.chat_id = c.id AND NOT (m.role = 'ai' AND m.turn_status IS NOT NULL AND m.content = '')
		GROUP BY m.parent_message_id
		HAVING count(*) > 1
	) AS has_branches` + historyTurnState

const historyTurnState = `, c.harness_steps, (c.harness_paused_limit IS NOT NULL) AS agent_paused, ` + chatturn.HistoryTurnSQL + ` AS turn, ` + chatturn.HistoryUnreadSQL + ` AS unread,
	` + chatturn.HistoryManualUnreadSQL + ` AS manual_unread,
	` + chatturn.HistoryManualUnreadRevisionSQL + ` AS manual_unread_revision, ` + chatturn.HistorySeqSQL + ` AS seq`

const chatHistoryResult = `
	SELECT ` + historyChatColumns + `, c.kb_name, c.kb_visibility, c.kb_role, c.kb_published, c.joined_public ` + historyChatState + `
	FROM recent c ` + chatturn.HistoryJoins

// GetAllChats returns the user's chats across topics, ordered by updated_at
// DESC: every chat the user keeps at hand (pinned or filed; at most
// MaxPinnedOrder, the most recently active first), and of the rest the limit
// most recently active. The cap is on the plain history only, so it never
// drops a kept chat however many there are or however long ago one was
// used. A chat is listed only while the user can still
// open its topic. Independent agents without a topic join the list when their
// global surface is enabled. The join against kbaccess.VisibleKBsCTE drops chats in a
// topic whose membership was removed or that was unpublished, which the
// chat's own routes would refuse anyway. Library chats have their own list.
// Branch and turn state are computed for the capped rows only.
func (s *PGStore) GetAllChats(ctx context.Context, userID, sysRole string, limit int) ([]ChatListRow, error) {
	sql := `
		WITH ` + kbaccess.VisibleKBsCTE + `,
		mine AS (
			` + visibleChatHistory(readBool(ctx, s, "agent_chat_enabled", false)) + `
		),
		recent AS (
			(SELECT * FROM mine WHERE ` + keptChat + ` ORDER BY updated_at DESC LIMIT $5)
			UNION ALL
			(SELECT * FROM mine WHERE ` + plainChat + ` ORDER BY updated_at DESC LIMIT $4)
		)
		` + chatHistoryResult + `
		ORDER BY c.updated_at DESC`

	// $3 is the CTE's scoping topic: NULL lists every topic.
	rows, err := pgxutil.QueryRows[allChatsDBRow](ctx, s.pool, sql, userID, sysRole, nil, limit, MaxPinnedOrder)
	if err != nil {
		return nil, fmt.Errorf("GetAllChats: %w", err)
	}
	return chatListRows(rows, sysRole), nil
}

// chatListRows builds the history rows for a caller with system role
// sysRole. ChatReadOnly is kbaccess.StagedReadOnly over the row's raw facts;
// the member role it takes is kb_role, which is the kb_members role whenever
// the rule can hold (a self-join exists and the caller is no superadmin). A
// chat started in a preview is never read-only, as on the KB payload. Nor is an
// agent chat: only its topic is left out (errTopicWithdrawn).
func chatListRows(rows []allChatsDBRow, sysRole string) []ChatListRow {
	result := make([]ChatListRow, len(rows))
	for i, r := range rows {
		// Shared is not loaded: StagedReadOnly holds only on a public KB.
		kb := &kbaccess.KnowledgeBase{IsGlobal: r.KBVisibility == "public", IsPublished: r.KBPublished}
		result[i] = ChatListRow{
			ChatRow:      r.chatRow(),
			KBName:       r.KBName,
			KBVisibility: r.KBVisibility,
			KBRole:       r.KBRole,
			ChatReadOnly: r.PreviewRole == nil && r.Type != "agent" && kbaccess.StagedReadOnly(kb, sysRole, r.KBRole, r.JoinedPublic),
		}
	}
	return result
}

// GetChatByID returns the chat with the given ID, or nil if not found.
func (s *PGStore) GetChatByID(ctx context.Context, chatID string) (*ChatRow, error) {
	const sql = `SELECT ` + chatColumns + historyTurnState + `
		FROM chats c ` + chatturn.HistoryJoins + ` WHERE c.id = $1`

	row, err := pgxutil.QueryOne[chatHistoryDBRow](ctx, s.pool, sql, chatID)
	if err != nil {
		return nil, fmt.Errorf("GetChatByID: %w", err)
	}
	if row == nil {
		return nil, nil
	}
	r := row.chatRow()
	return &r, nil
}

// CreateChat inserts a new chat and returns the created row.
func (s *PGStore) CreateChat(ctx context.Context, kbID, userID, title string) (*ChatRow, error) {
	const sql = `
		INSERT INTO chats (kb_id, user_id, title)
		VALUES ($1, $2, $3)
		RETURNING id, COALESCE(kb_id::text, '') AS kb_id, user_id, title, type, created_at, updated_at, branched_from_chat_id, role_id, preview_role, harness_agent_id`

	row, err := pgxutil.QueryOne[chatDBRow](ctx, s.pool, sql, kbID, userID, title)
	if err != nil {
		return nil, fmt.Errorf("CreateChat: %w", err)
	}
	if row == nil {
		return nil, fmt.Errorf("CreateChat: no row returned")
	}
	r := toChatRow(*row)
	return &r, nil
}

// CreateChatWithRole inserts a new chat started in roleID (chats.role_id)
// and/or in a preview as previewRole (chats.preview_role); "" leaves either
// NULL. The caller checked the role with KBHasRole and the preview role with
// kbaccess.ParsePreviewRole.
func (s *PGStore) CreateChatWithRole(ctx context.Context, kbID, userID, title, roleID, previewRole string) (*ChatRow, error) {
	return createChatWithRole(ctx, s.pool, &kbID, userID, title, roleID, previewRole)
}

// CreateChatWithRoleTx creates a chat in the caller's admission transaction.
// An empty KB ID creates a chat with no knowledge base.
func (s *PGStore) CreateChatWithRoleTx(ctx context.Context, tx pgx.Tx, kbID, userID, title, roleID, previewRole string) (*ChatRow, error) {
	var nullableKB *string
	if kbID != "" {
		nullableKB = &kbID
	}
	return createChatWithRole(ctx, tx, nullableKB, userID, title, roleID, previewRole)
}

func createChatWithRole(ctx context.Context, q pgxutil.Querier, kbID *string, userID, title, roleID, previewRole string) (*ChatRow, error) {
	const sql = `
		INSERT INTO chats (kb_id, user_id, title, role_id, preview_role)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''))
		RETURNING id, COALESCE(kb_id::text, '') AS kb_id, user_id, title, type, created_at, updated_at, branched_from_chat_id, role_id, preview_role, harness_agent_id`

	row, err := pgxutil.QueryOne[chatDBRow](ctx, q, sql, kbID, userID, title, roleID, previewRole)
	if err != nil {
		return nil, fmt.Errorf("CreateChatWithRole: %w", err)
	}
	if row == nil {
		return nil, fmt.Errorf("CreateChatWithRole: no row returned")
	}
	r := toChatRow(*row)
	return &r, nil
}

// CreateChatWithID inserts a chat with a caller-chosen id (the agent chat's
// thread id, handed to the client before the chat exists).
func (s *PGStore) CreateChatWithID(ctx context.Context, id, kbID, userID, title string) (*ChatRow, error) {
	const sql = `
		INSERT INTO chats (id, kb_id, user_id, title)
		VALUES ($1, $2, $3, $4)
		RETURNING id, kb_id, user_id, title, type, created_at, updated_at, branched_from_chat_id, role_id, preview_role, harness_agent_id`

	row, err := pgxutil.QueryOne[chatDBRow](ctx, s.pool, sql, id, kbID, userID, title)
	if err != nil {
		return nil, fmt.Errorf("CreateChatWithID: %w", err)
	}
	if row == nil {
		return nil, fmt.Errorf("CreateChatWithID: no row returned")
	}
	r := toChatRow(*row)
	return &r, nil
}

// CreateLibraryChat inserts a KB-less library chat (kb_id NULL, type
// 'library') and returns the created row (KbID "").
func (s *PGStore) CreateLibraryChat(ctx context.Context, userID, title string) (*ChatRow, error) {
	const sql = `
		INSERT INTO chats (kb_id, user_id, title, type)
		VALUES (NULL, $1, $2, 'library')
		RETURNING id, COALESCE(kb_id::text, '') AS kb_id, user_id, title, type, created_at, updated_at, branched_from_chat_id, role_id, preview_role, harness_agent_id`

	row, err := pgxutil.QueryOne[chatDBRow](ctx, s.pool, sql, userID, title)
	if err != nil {
		return nil, fmt.Errorf("CreateLibraryChat: %w", err)
	}
	if row == nil {
		return nil, fmt.Errorf("CreateLibraryChat: no row returned")
	}
	r := toChatRow(*row)
	return &r, nil
}

// LastMessageID returns the id of the chat's newest message, nil when the
// chat has none.
func (s *PGStore) LastMessageID(ctx context.Context, chatID string) (*string, error) {
	var id string
	err := s.pool.QueryRow(ctx,
		`SELECT id::text FROM messages WHERE chat_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, chatID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("LastMessageID: %w", err)
	}
	return &id, nil
}

// GetLibraryChats returns the user's library chats, newest activity first.
func (s *PGStore) GetLibraryChats(ctx context.Context, userID string) ([]ChatRow, error) {
	const sql = `SELECT ` + chatColumns + historyTurnState + `
		FROM chats c ` + chatturn.HistoryJoins + `
		WHERE c.type = 'library' AND c.kb_id IS NULL AND c.user_id = $1
		ORDER BY c.updated_at DESC`

	rows, err := pgxutil.QueryRows[chatHistoryDBRow](ctx, s.pool, sql, userID)
	if err != nil {
		return nil, fmt.Errorf("GetLibraryChats: %w", err)
	}
	result := make([]ChatRow, len(rows))
	for i, r := range rows {
		result[i] = r.chatRow()
	}
	return result, nil
}

// GetChatFileRefs returns the library file ids selected for a chat, in the
// order they were added.
func (s *PGStore) GetChatFileRefs(ctx context.Context, chatID string) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT user_file_id::text FROM chat_file_refs WHERE chat_id = $1::uuid ORDER BY added_at, user_file_id`, chatID)
	if err != nil {
		return nil, fmt.Errorf("GetChatFileRefs: %w", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("GetChatFileRefs scan: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetChatFileRefs: %w", err)
	}
	return ids, nil
}

// GetChatsFileRefs returns the selected library file ids of several chats in
// one query, keyed by chat id, each list in the order GetChatFileRefs uses.
// A chat without refs is absent from the map.
func (s *PGStore) GetChatsFileRefs(ctx context.Context, chatIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(chatIDs))
	if len(chatIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT chat_id::text, user_file_id::text FROM chat_file_refs
		 WHERE chat_id = ANY($1::uuid[]) ORDER BY chat_id, added_at, user_file_id`, chatIDs)
	if err != nil {
		return nil, fmt.Errorf("GetChatsFileRefs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var chatID, id string
		if err := rows.Scan(&chatID, &id); err != nil {
			return nil, fmt.Errorf("GetChatsFileRefs scan: %w", err)
		}
		out[chatID] = append(out[chatID], id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetChatsFileRefs: %w", err)
	}
	return out, nil
}

// ErrChatFileRefGone means a library file (or the chat) was deleted between
// validation and ReplaceChatFileRefs, so a reference row could not be written.
var ErrChatFileRefGone = errors.New("chat file reference target no longer exists")

// ReplaceChatFileRefs atomically replaces a chat's selected library files.
// The given order is preserved: rows get strictly increasing added_at
// within the transaction. The chat row is locked first, so two concurrent
// replacements serialize (the later one wins whole) instead of interleaving
// their DELETE/INSERT into the union of both selections. A chat deleted
// meanwhile locks nothing and the INSERT's FK failure reports it.
func (s *PGStore) ReplaceChatFileRefs(ctx context.Context, chatID string, userFileIDs []string) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM chats WHERE id = $1::uuid FOR UPDATE`, chatID); err != nil {
			return fmt.Errorf("ReplaceChatFileRefs lock: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chat_file_refs WHERE chat_id = $1::uuid`, chatID); err != nil {
			return fmt.Errorf("ReplaceChatFileRefs delete: %w", err)
		}
		if len(userFileIDs) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_file_refs (chat_id, user_file_id, added_at)
			SELECT $1::uuid, f.id, now() + f.ord * interval '1 microsecond'
			FROM unnest($2::uuid[]) WITH ORDINALITY AS f(id, ord)
			ON CONFLICT DO NOTHING`, chatID, userFileIDs); err != nil {
			if pgxutil.IsForeignKeyViolation(err) {
				return fmt.Errorf("ReplaceChatFileRefs insert: %w", ErrChatFileRefGone)
			}
			return fmt.Errorf("ReplaceChatFileRefs insert: %w", err)
		}
		return nil
	})
}

// DeleteChat deletes the chat with the given ID (cascade deletes messages via
// FK) and, in the same transaction, the agent chat's ADK session (events
// cascade) and runs of that thread: they are keyed by the chat id without an
// FK, so nothing else removes them.
func (s *PGStore) DeleteChat(ctx context.Context, chatID string) error {
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`DELETE FROM adk_sessions WHERE app_name = $1 AND id = $2`, agentChatApp, chatID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM agent_runs WHERE app_name = $1 AND thread_id = $2`, agentChatApp, chatID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM chats WHERE id = $1`, chatID)
		return err
	})
	if err != nil {
		return fmt.Errorf("DeleteChat: %w", err)
	}
	return nil
}

// UpdateChatTitle renames a chat for its owner. One statement checks
// ownership and writes, so there is no read-then-write window. updated_at is
// deliberately left alone: the history list orders by it, and a cosmetic
// rename must not move a chat to the top.
func (s *PGStore) UpdateChatTitle(ctx context.Context, chatID, userID, title string) error {
	ct, err := s.pool.Exec(ctx,
		`UPDATE chats SET title = $3 WHERE id = $1 AND user_id = $2`,
		chatID, userID, title)
	if err != nil {
		return fmt.Errorf("UpdateChatTitle: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	return nil
}

// SetChatPinned keeps a chat at hand for its owner (pinned_at = now, in the
// section sectionID or, with nil, the built-in "Angepinnt") or lets it go
// (all three columns NULL), in one statement like UpdateChatTitle. Keeping a
// chat that is kept already leaves its first pinned_at; it keeps its place
// only while it stays in the same section, and otherwise lands on top of the
// new one. The section must be the user's own: checked in the same
// statement, so a section id of someone else's matches no row.
// updated_at is left alone: a pin is not activity.
func (s *PGStore) SetChatPinned(ctx context.Context, chatID, userID string, pinned bool, sectionID *string) error {
	ct, err := s.pool.Exec(ctx, `
		UPDATE chats
		SET pinned_at = CASE WHEN $3 THEN COALESCE(pinned_at, now()) END,
		    pin_position = CASE WHEN $3 AND section_id IS NOT DISTINCT FROM $4::uuid THEN pin_position END,
		    section_id = CASE WHEN $3 THEN $4::uuid END
		WHERE id = $1 AND user_id = $2
		  AND (NOT $3 OR $4::uuid IS NULL OR EXISTS (
		        SELECT 1 FROM chat_sections cs WHERE cs.id = $4::uuid AND cs.user_id = $2))`,
		chatID, userID, pinned, sectionID)
	if err != nil {
		return fmt.Errorf("SetChatPinned: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
	}
	return nil
}

// SetPinnedOrder writes the user's order of one section's chats (nil: the
// built-in "Angepinnt") in one statement: every kept chat of the user in
// that section gets its 1-based place in chatIDs, or NULL when it is not
// listed. Ids that are not such chats match no row and are ignored; of a
// repeated id the first place counts. A chat whose place does not change is
// not written: a drag moves a few rows, not the section. updated_at is left
// alone, as in SetChatPinned.
func (s *PGStore) SetPinnedOrder(ctx context.Context, userID string, sectionID *string, chatIDs []string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE chats c
		SET pin_position = o.ord
		FROM (
			SELECT ch.id, min(l.ord)::int AS ord
			FROM chats ch
			LEFT JOIN unnest($3::uuid[]) WITH ORDINALITY AS l(id, ord) ON l.id = ch.id
			WHERE ch.user_id = $1::uuid AND ch.pinned_at IS NOT NULL
			  AND ch.section_id IS NOT DISTINCT FROM $2::uuid
			GROUP BY ch.id
		) o
		WHERE c.id = o.id AND c.pin_position IS DISTINCT FROM o.ord`,
		userID, sectionID, chatIDs)
	if err != nil {
		return fmt.Errorf("SetPinnedOrder: %w", err)
	}
	return nil
}

// BranchChat copies the conversation of chatID, from its first message down
// to messageID, into a new chat for the same user and KB that records chatID
// as its origin ("Verzweigen" on an answer). Only that path is copied — the
// message and its ancestors, with the parent links remapped to the copies —
// not the sibling versions beside it. Answers keep their sources,
// verification, reasoning and the rest of what the reader sees; feedback is
// the reader's verdict on the original and stays with it. Chat attachments
// are re-linked (not copied: the files are the user's, and the chat that
// reads them is what changes). One transaction: no half-copied chat on error.
//
// Independent agent chats also carry the selected runs' session history and
// the agent's workspace files as they are now, not as they were at messageID.
// Legacy KB agent, library and research chats each have a different history model.
//
// An empty messageID copies no message: the branch before the first
// question (editing the first question opens one).
//
// store.ErrNotFound when the chat is not the user's or not branchable, or
// messageID is not in it.
func (s *PGStore) BranchChat(ctx context.Context, chatID, messageID, userID string) (*BranchResult, error) {
	var out *BranchResult
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialize the cut with agent turn admission and manual compaction.
		var kind string
		var readable bool
		err := tx.QueryRow(ctx, `WITH `+kbaccess.UserVisibleKBsCTE+`
			SELECT c.type, c.type <> 'agent' OR c.kb_id IS NULL OR EXISTS (
				SELECT 1 FROM visible_kbs v WHERE v.id=c.kb_id AND v.role IS NOT NULL)
			FROM chats c WHERE c.user_id=$1 AND c.id=$2 AND (c.type='agent'
				OR (c.type='chat' AND c.kb_id IS NOT NULL AND NOT EXISTS (
					SELECT 1 FROM adk_sessions s WHERE s.app_name=$3 AND s.id=c.id::text)))
			FOR NO KEY UPDATE OF c`, userID, chatID, agentChatApp).Scan(&kind, &readable)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("lock branch source: %w", err)
		}
		if !readable {
			return chatturn.ErrAccessDenied
		}
		if kind == "agent" {
			if err := checkAgentBranchIdle(ctx, tx, chatID, userID); err != nil {
				return err
			}
		}

		// The path: messageID and its ancestors, never leaving the chat (the
		// same guard as GetMessageAncestors).
		var oldIDs []string
		if messageID != "" {
			ids, err := branchPath(ctx, tx, chatID, messageID)
			if err != nil {
				return err
			}
			oldIDs = ids
		}
		workspaceOmitted := false
		newIDs := make([]string, len(oldIDs))
		for i := range oldIDs {
			newIDs[i] = uuid.NewString()
		}

		row, err := pgxutil.QueryOne[chatDBRow](ctx, tx, `
			INSERT INTO chats (kb_id, user_id, title, type, branched_from_chat_id, role_id, preview_role, harness_agent_id, harness_steps)
			SELECT kb_id, user_id, title, type, id, role_id, preview_role, harness_agent_id, harness_steps
			FROM chats WHERE id = $1
			RETURNING id, COALESCE(kb_id::text, '') AS kb_id, user_id, title, type, created_at, updated_at, branched_from_chat_id, role_id, preview_role, harness_agent_id`,
			chatID)
		if err != nil {
			return fmt.Errorf("create chat: %w", err)
		}
		if row == nil {
			return fmt.Errorf("chat %s: %w", chatID, store.ErrNotFound)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO messages (id, chat_id, parent_message_id, role, content, sources, is_enhanced, enhanced_query,
			                      reasoning, verification, trace_id, structured_table, conflicts, trajectory, answer_diagnostics, turn_status, turn_reason, created_at)
			SELECT map.new_id, $3, parent.new_id, m.role,
			       -- An agent answer resumed after a pause shows the paused runs' text before its own
			       -- (AgentChatView); the branch keeps no siblings, so the copy carries it in its content.
			       CASE WHEN $4 AND m.role = 'ai' AND m.parent_message_id IS NOT NULL THEN concat_ws(E'\n\n',
			           (SELECT string_agg(btrim(p.content), E'\n\n' ORDER BY p.created_at) FROM messages p
			            WHERE p.chat_id = m.chat_id AND p.parent_message_id = m.parent_message_id AND p.role = 'ai'
			              AND p.created_at < m.created_at AND p.turn_status = 'finished' AND btrim(p.content) <> ''),
			           NULLIF(m.content, ''))
			       ELSE m.content END,
			       m.sources, m.is_enhanced, m.enhanced_query,
			       m.reasoning, m.verification, m.trace_id, m.structured_table, m.conflicts, m.trajectory, m.answer_diagnostics,
			       CASE WHEN m.turn_status = 'running' THEN 'failed' ELSE m.turn_status END,
			       CASE WHEN m.turn_status = 'running' THEN 'interrupted' ELSE m.turn_reason END, m.created_at
			FROM unnest($1::uuid[], $2::uuid[]) AS map(old_id, new_id)
			JOIN messages m ON m.id = map.old_id
			LEFT JOIN unnest($1::uuid[], $2::uuid[]) AS parent(old_id, new_id) ON parent.old_id = m.parent_message_id`,
			oldIDs, newIDs, row.ID, kind == "agent"); err != nil {
			return fmt.Errorf("copy messages: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO message_attachments (message_id, user_file_id, position)
			SELECT map.new_id, a.user_file_id, a.position
			FROM unnest($1::uuid[], $2::uuid[]) AS map(old_id, new_id)
			JOIN message_attachments a ON a.message_id = map.old_id`,
			oldIDs, newIDs); err != nil {
			return fmt.Errorf("link attachments: %w", err)
		}
		if kind == "agent" {
			if err := copyAgentSession(ctx, tx, userID, chatID, row.ID, oldIDs, newIDs); err != nil {
				return err
			}
			copied, err := copyAgentWorkspace(ctx, tx, userID, chatID, row.ID)
			if err != nil {
				return err
			}
			workspaceOmitted = !copied
			if err := agentresults.CopyTx(ctx, tx, userID, chatID, row.ID); err != nil {
				return err
			}
			// The topic set as it is, stopped topics included (not counted as
			// a new chat of each topic: the branch continues the chat).
			if _, err := tx.Exec(ctx, `INSERT INTO agent_chat_topics (chat_id, kb_id, added_by, added_at, stopped_at)
				SELECT $2, kb_id, added_by, added_at, stopped_at FROM agent_chat_topics WHERE chat_id = $1`,
				chatID, row.ID); err != nil {
				return fmt.Errorf("copy chat topics: %w", err)
			}
		}
		out = &BranchResult{ChatRow: toChatRow(*row), WorkspaceOmitted: workspaceOmitted}
		if kind == "agent" {
			// The answer carries the copied set: the web app opens the branch from it.
			topics, err := chatTopics(ctx, tx, row.ID)
			if err != nil {
				return err
			}
			out.Topics = topics
		}
		if len(newIDs) > 0 {
			out.CopiedMessageID = newIDs[0]
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("BranchChat: %w", err)
	}
	return out, nil
}

// branchPath returns messageID and its ancestors inside chatID, messageID
// first, never leaving the chat (the same guard as GetMessageAncestors).
// store.ErrNotFound when messageID is not in the chat.
func branchPath(ctx context.Context, tx pgx.Tx, chatID, messageID string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		WITH RECURSIVE chain AS (
			SELECT m.id, m.parent_message_id, 0 AS depth
			FROM messages m WHERE m.id = $1 AND m.chat_id = $2
			UNION ALL
			SELECT p.id, p.parent_message_id, ch.depth + 1
			FROM messages p JOIN chain ch ON ch.parent_message_id = p.id
			WHERE p.chat_id = $2
		)
		SELECT id::text FROM chain ORDER BY depth`, messageID, chatID)
	if err != nil {
		return nil, fmt.Errorf("path: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("path: %w", err)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("chat %s message %s: %w", chatID, messageID, store.ErrNotFound)
	}
	return ids, nil
}

// GetChatMessages returns all messages for the given chatID, ordered by created_at ASC.
//
// An agent answer stored before the agent_worked step existed gets that step
// here, from its finished turn's own times, so old threads show how long the
// agent worked without a data migration. A stored step always wins.
func (s *PGStore) GetChatMessages(ctx context.Context, chatID string) ([]MessageRow, error) {
	const sql = `
		SELECT m.id, m.chat_id, m.parent_message_id, m.role, m.content, m.sources,
		       m.is_enhanced, m.enhanced_query, m.reasoning, m.feedback, m.feedback_comment, m.feedback_updated_at, m.feedback_reason, m.feedback_shared, m.feedback_named,
		       m.verification, m.trace_id, m.structured_table, m.conflicts,
		       CASE WHEN w.ms IS NOT NULL AND COALESCE(jsonb_typeof(m.trajectory), 'null') IN ('array', 'null')
		                 AND NOT COALESCE(m.trajectory @> '[{"stage":"` + AgentWorkedStage + `"}]', false)
		            THEN COALESCE(NULLIF(m.trajectory, 'null'), '[]') || jsonb_build_array(jsonb_build_object('stage', '` + AgentWorkedStage + `', 'duration_ms', w.ms))
		            ELSE m.trajectory END AS trajectory,
		       m.turn_status, m.turn_reason, m.created_at
		FROM messages m
		LEFT JOIN LATERAL (
			SELECT GREATEST(1, round(extract(epoch FROM t.finished_at - COALESCE(t.dequeued_at, t.started_at)) * 1000))::bigint AS ms
			FROM chat_turns t
			WHERE t.answer_message_id = m.id AND t.kind = 'agent' AND t.status = 'finished' AND t.finished_at IS NOT NULL
		) w ON true
		WHERE m.chat_id = $1
		ORDER BY m.created_at ASC`

	rows, err := pgxutil.QueryRows[messageDBRow](ctx, s.pool, sql, chatID)
	if err != nil {
		return nil, fmt.Errorf("GetChatMessages: %w", err)
	}
	result := make([]MessageRow, len(rows))
	for i, r := range rows {
		mr, err := toMessageRow(r)
		if err != nil {
			return nil, fmt.Errorf("GetChatMessages: %w", err)
		}
		result[i] = mr
	}
	return result, nil
}

// GetMessageAncestors returns the message with the given ID and all its ancestors
// via a recursive CTE, ordered by created_at ASC.
func (s *PGStore) GetMessageAncestors(ctx context.Context, messageID, chatID string) ([]MessageRow, error) {
	const sql = `
		WITH RECURSIVE message_tree AS (
			SELECT id, chat_id, parent_message_id, role, content, sources,
			       is_enhanced, enhanced_query, reasoning, feedback, feedback_comment, feedback_updated_at, feedback_reason, feedback_shared, feedback_named,
			       verification, trace_id, structured_table, conflicts, trajectory, turn_status, turn_reason, created_at
			FROM messages
			WHERE id = $1 AND chat_id = $2
			UNION ALL
			SELECT p.id, p.chat_id, p.parent_message_id, p.role, p.content, p.sources,
			       p.is_enhanced, p.enhanced_query, p.reasoning, p.feedback, p.feedback_comment, p.feedback_updated_at, p.feedback_reason, p.feedback_shared, p.feedback_named,
			       p.verification, p.trace_id, p.structured_table, p.conflicts, p.trajectory, p.turn_status, p.turn_reason, p.created_at
			FROM messages p
			INNER JOIN message_tree mt ON mt.parent_message_id = p.id
			-- The walk must never leave the chat: a parent_message_id that
			-- points into another chat would otherwise pull a foreign
			-- conversation into the answer history.
			WHERE p.chat_id = $2
		)
		SELECT * FROM message_tree ORDER BY created_at ASC`

	rows, err := pgxutil.QueryRows[messageDBRow](ctx, s.pool, sql, messageID, chatID)
	if err != nil {
		return nil, fmt.Errorf("GetMessageAncestors: %w", err)
	}
	result := make([]MessageRow, len(rows))
	for i, r := range rows {
		mr, err := toMessageRow(r)
		if err != nil {
			return nil, fmt.Errorf("GetMessageAncestors: %w", err)
		}
		result[i] = mr
	}
	return result, nil
}

// MessageInChat reports whether messageID is a message of chatID. A malformed
// id is simply not in the chat.
func (s *PGStore) MessageInChat(ctx context.Context, messageID, chatID string) (bool, error) {
	if _, err := uuid.Parse(messageID); err != nil {
		return false, nil
	}
	var ok bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM messages WHERE id = $1::uuid AND chat_id = $2::uuid)`,
		messageID, chatID).Scan(&ok); err != nil {
		return false, fmt.Errorf("MessageInChat: %w", err)
	}
	return ok, nil
}

// AddMessage inserts a new message and updates the parent chat's updated_at within
// a single transaction. Returns the created message row.
func (s *PGStore) AddMessage(ctx context.Context, p AddMessageParams) (*MessageRow, error) {
	var row *MessageRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		row, err = s.AddMessageTx(ctx, tx, p)
		return err
	})
	if err != nil {
		return nil, err
	}
	return row, nil
}

// AddMessageTx inserts a message and its attachments in the caller's transaction.
func (s *PGStore) AddMessageTx(ctx context.Context, tx pgx.Tx, p AddMessageParams) (*MessageRow, error) {
	payload, err := marshalMessagePayload(p)
	if err != nil {
		return nil, err
	}
	const insertSQL = `
		INSERT INTO messages (chat_id, role, content, sources, is_enhanced, enhanced_query, reasoning, parent_message_id, structured_table, conflicts, trajectory, answer_diagnostics)
		VALUES ($1, $2::text, $3, $4::jsonb, $5, $6, $7,
		        -- A parent outside this chat (or a missing one) is stored as
		        -- NULL: a foreign parent would let a later ancestor walk start
		        -- in another user's conversation.
		        (SELECT pm.id FROM messages pm WHERE pm.id = $8::uuid AND pm.chat_id = $1::uuid),
		        $9::jsonb, $10::jsonb, $11::jsonb,
		        CASE WHEN $2::text = 'ai' THEN COALESCE($12::jsonb, '{}'::jsonb) ||
		            jsonb_build_object('settingsVersion', (SELECT MAX(v.number)
		                FROM chats c JOIN kb_settings_versions v ON v.kb_id = c.kb_id WHERE c.id = $1))
		        END)
		RETURNING id, chat_id, parent_message_id, role, content, sources,
		          is_enhanced, enhanced_query, reasoning, feedback, feedback_comment, feedback_updated_at, feedback_reason, feedback_shared, feedback_named,
		          verification, trace_id, structured_table, conflicts, trajectory, turn_status, turn_reason, created_at`
	const updateChatSQL = `UPDATE chats SET updated_at = NOW() WHERE id = $1`

	row, err := pgxutil.QueryOne[messageDBRow](ctx, tx, insertSQL,
		p.ChatID, p.Role, p.Content, payload.sources, p.IsEnhanced, p.EnhancedQuery, p.Reasoning, p.ParentMessageID, payload.table, payload.conflicts, payload.trajectory, payload.diagnostics)
	if err != nil {
		return nil, fmt.Errorf("AddMessage insert: %w", err)
	}
	if row == nil {
		return nil, fmt.Errorf("AddMessage: no row returned")
	}
	if _, err := tx.Exec(ctx, updateChatSQL, p.ChatID); err != nil {
		return nil, fmt.Errorf("AddMessage update chat: %w", err)
	}
	if err := insertMessageAttachments(ctx, tx, row.ID, p.Role, p.AttachmentIDs); err != nil {
		return nil, err
	}
	if err := insertMessageChunkLinks(ctx, tx, row.ID, p.ChatID, p.Sources); err != nil {
		return nil, err
	}

	r, err := toMessageRow(*row)
	if err != nil {
		return nil, fmt.Errorf("AddMessage: %w", err)
	}
	return &r, nil
}

type messagePayload struct {
	sources, table, conflicts, trajectory, diagnostics []byte
}

func marshalMessagePayload(p AddMessageParams) (messagePayload, error) {
	var sourcesJSON []byte
	if p.Sources != nil {
		var err error
		sourcesJSON, err = json.Marshal(p.Sources)
		if err != nil {
			return messagePayload{}, fmt.Errorf("message marshal sources: %w", err)
		}
	}
	var structuredTableJSON []byte
	if p.StructuredTable != nil {
		var err error
		structuredTableJSON, err = json.Marshal(p.StructuredTable)
		if err != nil {
			return messagePayload{}, fmt.Errorf("message marshal structured_table: %w", err)
		}
	}

	var conflictsJSON []byte
	if len(p.Conflicts) > 0 {
		var err error
		conflictsJSON, err = json.Marshal(p.Conflicts)
		if err != nil {
			return messagePayload{}, fmt.Errorf("message marshal conflicts: %w", err)
		}
	}

	trajectoryJSON, err := marshalTrajectory(p.Trajectory)
	if err != nil {
		return messagePayload{}, fmt.Errorf("message: %w", err)
	}

	var diagnosticsJSON []byte
	if p.Diagnostics != nil {
		diagnosticsJSON, err = json.Marshal(p.Diagnostics)
		if err != nil {
			return messagePayload{}, fmt.Errorf("message marshal diagnostics: %w", err)
		}
	}

	return messagePayload{sources: sourcesJSON, table: structuredTableJSON, conflicts: conflictsJSON, trajectory: trajectoryJSON, diagnostics: diagnosticsJSON}, nil
}

func insertMessageChunkLinks(ctx context.Context, tx pgx.Tx, messageID, chatID string, sources []ChatSource) error {
	// Persist the chunk -> message links used by the online feedback loop.
	// kb_id is resolved from the chat in the same tx. ChunkID is in-memory
	// only (json:"-"), so this is the sole place the link can be recorded.
	ids, positions := chunkRefsFromSources(sources)
	if len(ids) > 0 {
		const insertLinksSQL = `
			INSERT INTO message_chunks (message_id, chunk_id, kb_id, position)
			SELECT $1::uuid, c.chunk_id::uuid,
			       (SELECT kb_id FROM chats WHERE id = $2::uuid), c.ord
			FROM unnest($3::uuid[], $4::int[]) AS c(chunk_id, ord)
			WHERE (SELECT kb_id FROM chats WHERE id = $2::uuid) IS NOT NULL
			ON CONFLICT (message_id, chunk_id) DO NOTHING`
		if _, err := tx.Exec(ctx, insertLinksSQL, messageID, chatID, ids, positions); err != nil {
			return fmt.Errorf("insert message chunk links: %w", err)
		}
	}

	return nil
}

// SettleTurnAnswer fills the placeholder and links its files and sources inside the
// runner's fenced settlement transaction.
func (s *PGStore) SettleTurnAnswer(ctx context.Context, tx pgx.Tx, id string, p AddMessageParams, traceID *string, enhancedQuery *string) error {
	payload, err := marshalMessagePayload(p)
	if err != nil {
		return err
	}
	// answer_diagnostics as AddMessageTx writes it for an AI message.
	if _, err := tx.Exec(ctx, `UPDATE messages m SET content = $2, sources = $3, reasoning = $4,
		structured_table = $5, conflicts = $6, trajectory = $7, trace_id = $8,
		answer_diagnostics = COALESCE($9::jsonb, '{}'::jsonb) ||
		    jsonb_build_object('settingsVersion', (SELECT MAX(v.number)
		        FROM chats c JOIN kb_settings_versions v ON v.kb_id = c.kb_id WHERE c.id = m.chat_id))
		WHERE m.id = $1`,
		id, p.Content, payload.sources, p.Reasoning, payload.table, payload.conflicts, payload.trajectory, traceID, payload.diagnostics); err != nil {
		return fmt.Errorf("write settled answer: %w", err)
	}
	if enhancedQuery != nil {
		if _, err := tx.Exec(ctx, `UPDATE messages SET is_enhanced = true, enhanced_query = $2 WHERE id = $1`,
			p.ParentMessageID, enhancedQuery); err != nil {
			return fmt.Errorf("write enhanced turn question: %w", err)
		}
	}
	if err := insertMessageAttachments(ctx, tx, id, "ai", p.AttachmentIDs); err != nil {
		return err
	}
	return insertMessageChunkLinks(ctx, tx, id, p.ChatID, p.Sources)
}

// InsertTurnPlaceholder writes the answer under its question in the admission transaction.
func (s *PGStore) InsertTurnPlaceholder(ctx context.Context, tx pgx.Tx, chatID, questionID string) (string, error) {
	// The question and placeholder share a transaction. Use wall time for
	// the answer so the messages sort question first even in linear history.
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO messages (chat_id, role, content, parent_message_id, turn_status, created_at)
		VALUES ($1, 'ai', '', $2, 'running', clock_timestamp()) RETURNING id::text`, chatID, questionID).Scan(&id); err != nil {
		return "", fmt.Errorf("insert turn placeholder: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE chats SET updated_at = NOW() WHERE id = $1`, chatID); err != nil {
		return "", fmt.Errorf("update chat at turn admission: %w", err)
	}
	return id, nil
}

// UpdateMessageFeedback writes a feedback event to message_feedback_events
// AND updates the denormalized columns on messages, in one transaction.
//
// feedback semantics:
//   - in.Rating "positive" / "negative": writes a rating event, optionally
//     with comment, reason (negative only) and the giver's consent to show
//     question and answer to the topic's owners (in.Shared).
//   - in.Rating nil ("cleared"): writes a "cleared" event with NULL comment,
//     sets messages.feedback to NULL, clears comment, reason and consent and
//     updates feedback_updated_at.
//
// Any change reopens the feedback for the topic's owners: the resolution
// that closed the previous feedback no longer describes this one.
//
// userID may be empty; in that case the event row stores user_id = NULL.
func (s *PGStore) UpdateMessageFeedback(ctx context.Context, messageID, chatID, userID string, in FeedbackInput) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Denormalized columns on messages.
		var feedbackArg, commentArg, reasonArg any
		shared := false
		if in.Rating != nil {
			feedbackArg = *in.Rating
			if in.Comment != nil && *in.Comment != "" {
				commentArg = *in.Comment
			}
			if in.Reason != nil && *in.Reason != "" {
				reasonArg = *in.Reason
			}
			shared = in.Shared
		}

		// Single UPDATE doubles as the auth check: WHERE id=$5 AND chat_id=$6
		// enforces "message belongs to chat" via RowsAffected, avoiding a
		// separate EXISTS round-trip and the TOCTOU window between them. The
		// FK on message_feedback_events.message_id (cascade) makes the
		// downstream INSERT redundant as an existence check; this path is the
		// sole source of truth for the (message, chat) invariant.
		ct, err := tx.Exec(ctx,
			`UPDATE messages
			 SET feedback = $1, feedback_comment = $2, feedback_reason = $3,
			     feedback_shared = $4, feedback_named = $7, feedback_resolution_id = NULL,
			     feedback_updated_at = now()
			 WHERE id = $5 AND chat_id = $6 AND role = 'ai'`,
			feedbackArg, commentArg, reasonArg, shared, messageID, chatID, in.Rating != nil && in.Named,
		)
		if err != nil {
			return fmt.Errorf("UpdateMessageFeedback update: %w", err)
		}
		if ct.RowsAffected() == 0 {
			return fmt.Errorf("message %s in chat %s: %w", messageID, chatID, store.ErrNotFound)
		}

		// Determine event rating string. NULL feedback = "cleared".
		eventRating := "cleared"
		var sharedArg any
		if in.Rating != nil {
			eventRating = *in.Rating
			sharedArg = shared
		}

		var userIDArg any
		if userID != "" {
			userIDArg = userID
		}

		if _, err := tx.Exec(ctx,
			`INSERT INTO message_feedback_events (message_id, user_id, rating, comment, reason, shared, named, technical_kind)
			 VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, NULLIF($8, ''))`,
			messageID, userIDArg, eventRating, commentArg, reasonArg, sharedArg, in.Rating != nil && in.Named, in.TechnicalKind,
		); err != nil {
			return fmt.Errorf("UpdateMessageFeedback insert event: %w", err)
		}

		return saveFeedbackCopy(ctx, tx, messageID, chatID, in)
	})
}

type metadataExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// SettleTurnMetadata writes post-response verification and trajectory in the
// transaction that saves the final answer and its replay cursor.
func (s *PGStore) SettleTurnMetadata(ctx context.Context, tx pgx.Tx, id string, verification *MessageVerification, steps []TrajectoryEvent) error {
	if err := updateMessageVerification(ctx, tx, id, verification); err != nil {
		return err
	}
	if steps != nil {
		return updateMessageTrajectory(ctx, tx, id, steps)
	}
	return nil
}

// UpdateMessageVerification sets the verification JSON on the message identified by messageID.
// If verification is nil, it returns immediately without touching the database.
func (s *PGStore) UpdateMessageVerification(ctx context.Context, messageID string, verification *MessageVerification) error {
	return updateMessageVerification(ctx, s.pool, messageID, verification)
}

func updateMessageVerification(ctx context.Context, db metadataExecer, messageID string, verification *MessageVerification) error {
	if verification == nil {
		return nil
	}
	payload, err := json.Marshal(verification)
	if err != nil {
		return fmt.Errorf("UpdateMessageVerification marshal: %w", err)
	}
	ct, err := db.Exec(ctx, `UPDATE messages SET verification = $1::jsonb WHERE id = $2`, payload, messageID)
	if err != nil {
		return fmt.Errorf("UpdateMessageVerification exec: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("message %s: %w", messageID, store.ErrNotFound)
	}
	return nil
}

// UpdateMessageContent overwrites the message body. Used by the AP-A1
// factuality refine gate: when refine produces a corrected answer, the
// original streamed text in the messages row is replaced. Caller is
// responsible for rejecting empty content before calling — refine
// fail-open should keep the original by skipping this call entirely.
func (s *PGStore) UpdateMessageContent(ctx context.Context, messageID string, content string) error {
	ct, err := s.pool.Exec(ctx, `UPDATE messages SET content = $1 WHERE id = $2`, content, messageID)
	if err != nil {
		return fmt.Errorf("UpdateMessageContent exec: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("message %s: %w", messageID, store.ErrNotFound)
	}
	return nil
}

// UpdateMessageTrajectory replaces the stored agent steps of a message
// (migration 0102). Called once per turn at most, after the post-response
// tasks, when they added steps (refine) to those AddMessage stored.
func (s *PGStore) UpdateMessageTrajectory(ctx context.Context, messageID string, steps []TrajectoryEvent) error {
	return updateMessageTrajectory(ctx, s.pool, messageID, steps)
}

func updateMessageTrajectory(ctx context.Context, db metadataExecer, messageID string, steps []TrajectoryEvent) error {
	payload, err := marshalTrajectory(steps)
	if err != nil {
		return fmt.Errorf("UpdateMessageTrajectory: %w", err)
	}
	ct, err := db.Exec(ctx, `UPDATE messages SET trajectory = $1::jsonb WHERE id = $2`, payload, messageID)
	if err != nil {
		return fmt.Errorf("UpdateMessageTrajectory exec: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("UpdateMessageTrajectory message=%s: %w", messageID, store.ErrNotFound)
	}
	return nil
}

// marshalTrajectory encodes stored agent steps; nil (SQL NULL) when empty,
// so "absent means no steps" survives the round trip.
func marshalTrajectory(steps []TrajectoryEvent) ([]byte, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(steps)
	if err != nil {
		return nil, fmt.Errorf("marshal trajectory: %w", err)
	}
	return b, nil
}

// UpdateMessageTraceID stores the OTel trace id on a saved message. Empty
// traceID is a no-op (matches the case where tracing is disabled).
func (s *PGStore) UpdateMessageTraceID(ctx context.Context, messageID string, traceID string) error {
	if traceID == "" {
		return nil
	}
	ct, err := s.pool.Exec(ctx, `UPDATE messages SET trace_id = $1 WHERE id = $2`, traceID, messageID)
	if err != nil {
		return fmt.Errorf("UpdateMessageTraceID exec: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("UpdateMessageTraceID message=%s: %w", messageID, store.ErrNotFound)
	}
	return nil
}

// GetKBSystemPrompt returns the KB part of the answer prompt in the KB's
// active role, nil when there is none or the KB does not exist — callers
// treat both as "no per-KB prompt". The one reader is
// kbbehavior.SystemPrompt, shared with kb.PGStore.GetKBSystemPrompt.
func (s *PGStore) GetKBSystemPrompt(ctx context.Context, kbID string) (*string, error) {
	return kbbehavior.SystemPrompt(ctx, s.pool, kbID, "")
}

// GetChatSystemPrompt is GetKBSystemPrompt in the role chatID was started in.
func (s *PGStore) GetChatSystemPrompt(ctx context.Context, kbID, chatID string) (*string, error) {
	return kbbehavior.SystemPrompt(ctx, s.pool, kbID, chatID)
}

// ChatRoleRequiresReasoning reports whether the role chatID answers in ("" =
// the KB's active role) requires reasoning.
func (s *PGStore) ChatRoleRequiresReasoning(ctx context.Context, kbID, chatID string) (bool, error) {
	return kbbehavior.RoleRequiresReasoning(ctx, s.pool, kbID, chatID)
}

// KBHasRole reports whether the KB can answer in roleID.
func (s *PGStore) KBHasRole(ctx context.Context, kbID, roleID string) (bool, error) {
	return kbbehavior.HasRole(ctx, s.pool, kbID, roleID)
}

// GetSiteConfigValue returns the value for a single site_configs key, or nil
// if the key does not exist.
// Served from the in-memory whole-table snapshot — see loadSiteConfigSnapshot.
func (s *PGStore) GetSiteConfigValue(ctx context.Context, key string) (*string, error) {
	snap, err := s.loadSiteConfigSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	v, ok := snap[key]
	if !ok {
		return nil, nil
	}
	return v, nil
}

// GetSiteConfigValues returns the values for the requested site_configs keys.
// Keys not present in the table are absent from the returned map (rather than
// mapped to nil) so callers can distinguish "missing" from "explicitly NULL".
// When keys is empty, returns an empty map and nil error.
// Served from the in-memory whole-table snapshot.
func (s *PGStore) GetSiteConfigValues(ctx context.Context, keys []string) (map[string]*string, error) {
	out := make(map[string]*string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	snap, err := s.loadSiteConfigSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if v, ok := snap[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

// loadSiteConfigSnapshot returns the cached whole-table snapshot when fresh,
// otherwise re-fetches every row in one round-trip and seeds the cache.
// Concurrent refreshers coalesce via singleflight so a TTL expiry under load
// triggers exactly one DB query per process.
func (s *PGStore) loadSiteConfigSnapshot(ctx context.Context) (map[string]*string, error) {
	if e := s.siteConfigCache.Load(); e != nil && time.Now().Before(e.expiresAt) {
		return e.values, nil
	}
	v, err, _ := s.siteConfigSF.Do("sitecfg", func() (any, error) {
		if e := s.siteConfigCache.Load(); e != nil && time.Now().Before(e.expiresAt) {
			return e.values, nil
		}
		m, err := s.fetchAllSiteConfigs(ctx)
		if err != nil {
			return nil, err
		}
		s.siteConfigCache.Store(&siteConfigStoreCacheEntry{
			values:    m,
			expiresAt: time.Now().Add(siteConfigStoreCacheTTL),
		})
		return m, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(map[string]*string), nil
}

// fetchAllSiteConfigs reads every row of site_configs in a single round-trip.
// site_configs has bounded cardinality (admin-configured feature flags), so
// fetching the whole table is cheaper than caching per-key entries with the
// associated bookkeeping.
func (s *PGStore) fetchAllSiteConfigs(ctx context.Context) (map[string]*string, error) {
	const sql = `SELECT key, value FROM site_configs`
	rows, err := s.pool.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("fetchAllSiteConfigs: %w", err)
	}
	defer rows.Close()

	out := make(map[string]*string, 64)
	for rows.Next() {
		var k string
		var v *string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("fetchAllSiteConfigs scan: %w", err)
		}
		out[k] = v
	}
	return out, rows.Err()
}

// StarterContext returns the KB's name and its newest ingested documents
// (newest first, at most limit): status completed or partial, and never a
// file the ingest-time prompt-injection screen flagged (injection_flag) —
// their text would otherwise be fed to the starter-question model.
// StarterRole implements StarterRoleReader through kbbehavior.StarterRole.
func (s *PGStore) StarterRole(ctx context.Context, kbID, roleID string) (kbbehavior.RoleBrief, error) {
	return kbbehavior.StarterRole(ctx, s.pool, kbID, roleID)
}

func (s *PGStore) StarterContext(ctx context.Context, kbID string, limit int) (StarterSource, error) {
	var src StarterSource
	if err := s.pool.QueryRow(ctx, `SELECT name FROM knowledge_bases WHERE id = $1`, kbID).Scan(&src.KBName); err != nil {
		return StarterSource{}, fmt.Errorf("StarterContext: kb name: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name FROM files
		 WHERE kb_id = $1
		   AND status IN ('completed', 'partial')
		   AND NOT injection_flag
		 ORDER BY created_at DESC, id
		 LIMIT $2`, kbID, limit)
	if err != nil {
		return StarterSource{}, fmt.Errorf("StarterContext: files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f StarterFile
		if err := rows.Scan(&f.ID, &f.Name); err != nil {
			return StarterSource{}, fmt.Errorf("StarterContext: scan file: %w", err)
		}
		src.Files = append(src.Files, f)
	}
	if err := rows.Err(); err != nil {
		return StarterSource{}, fmt.Errorf("StarterContext: iterate files: %w", err)
	}
	return src, nil
}
