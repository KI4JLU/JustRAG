package chatturn

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// HistoryTurn is the latest turn summary in the chat history and live stream.
type HistoryTurn struct {
	ID       string  `json:"id"`
	Status   Status  `json:"status"`
	Reason   *Reason `json:"reason"`
	Revision int64   `json:"revision"`
	// ApprovalPending: the agent paused this finished turn for the owner's
	// answer, and the question has not expired. Reading the chat keeps it.
	ApprovalPending bool `json:"approvalPending,omitempty"`
}

// HistoryState is the turn and unread state of one chat.
type HistoryState struct {
	Turn                 *HistoryTurn `json:"turn"`
	Unread               bool         `json:"unread"`
	ManualUnread         bool         `json:"manualUnread"`
	ManualUnreadRevision int64        `json:"manualUnreadRevision"`
	Seq                  int64        `json:"seq"`
}

// HistoryEvent carries a chat history change on the user's notification stream.
type HistoryEvent struct {
	ChatID string  `json:"chatId"`
	KBID   *string `json:"kbId"`
	HistoryState
}

// The partial completion index supports this backwards seek, including for
// a chat with a newer running turn or no completed turns.
const completionOrder = ` FROM chat_turns t
	WHERE t.chat_id = c.id AND t.completion_revision > 0
	ORDER BY t.completion_revision DESC LIMIT 1`

const completedRevision = `COALESCE(last_completion.revision, 0)`

// reachedRevision is the highest revision the chat ever completed, also when a
// retry has removed that turn (RemoveFailedTx): order must not go backwards.
const reachedRevision = `GREATEST(` + completedRevision + `, c.turn_revision_floor)`

// HistoryManualUnreadSQL is the owner's explicit unread flag.
const HistoryManualUnreadSQL = `COALESCE(read_state.manual_unread, false)`

// HistoryManualUnreadRevisionSQL is the revision of the owner's manual flag.
const HistoryManualUnreadRevisionSQL = `COALESCE(read_state.manual_unread_revision, 0)`

// HistoryUnreadSQL includes manual unread and completions the owner has yet to acknowledge.
const HistoryUnreadSQL = `(` + HistoryManualUnreadSQL + ` OR ` + completedRevision + ` > ` + readRevision + `)`

const readRevision = `COALESCE(read_state.read_revision, 0)`

// HistorySeqSQL orders admissions, completions and changes to either read field.
// A chat admits one turn at a time: admission increments the phase, and
// settlement increments the completion revision and clears the phase.
const HistorySeqSQL = `(2 * ` + reachedRevision + ` + ` + readRevision + `
	+ ` + HistoryManualUnreadRevisionSQL + `
	+ CASE WHEN running_turn.turn IS NULL THEN 0 ELSE 1 END)`

// HistoryTurnSQL selects the running turn when present, then the last
// completion. Both lookups use partial indexes and follow commit order.
const HistoryTurnSQL = `COALESCE(running_turn.turn, last_completion.turn)`

// approvalPendingSQL mirrors the snapshot's open-approval test (snapshotColumns).
const approvalPendingSQL = `EXISTS (SELECT 1 FROM agent_runs a WHERE a.chat_turn_id = t.id
		AND a.status = 'interrupted' AND a.expires_at > statement_timestamp())`

// HistoryJoins adds read state and the latest turn to the chat aliased as c,
// a row of chats or a selection that has its turn_revision_floor.
const HistoryJoins = ` LEFT JOIN chat_read_state read_state
	ON read_state.chat_id = c.id AND read_state.user_id = c.user_id
	LEFT JOIN LATERAL (
		SELECT t.completion_revision AS revision,
			jsonb_build_object('id', t.id, 'status', t.status, 'reason', t.reason, 'revision', t.completion_revision,
				'approvalPending', ` + approvalPendingSQL + `) AS turn
		` + completionOrder + `
	) last_completion ON true
	LEFT JOIN LATERAL (
		SELECT jsonb_build_object('id', t.id, 'status', t.status, 'reason', t.reason, 'revision', ` + reachedRevision + `) AS turn
		FROM chat_turns t WHERE t.chat_id = c.id AND t.status = 'running'
	) running_turn ON true `

// ReadHistoryEvent resolves the latest committed history state for an owned
// chat. A notification from an earlier transition may arrive after a newer one.
func ReadHistoryEvent(ctx context.Context, db turnQueries, userID, chatID string) (HistoryEvent, error) {
	event := HistoryEvent{ChatID: chatID}
	const sql = `WITH ` + kbaccess.UserVisibleKBsCTE + ` SELECT c.kb_id::text, ` + HistoryTurnSQL + `, ` + HistoryUnreadSQL + `,
		` + HistoryManualUnreadSQL + `, ` + HistoryManualUnreadRevisionSQL + `, ` + HistorySeqSQL + `
		FROM chats c ` + HistoryJoins + ` WHERE c.id = $2 AND c.user_id = $1
		AND (c.harness_agent_id IS NULL OR c.kb_id IS NULL OR EXISTS (
			SELECT 1 FROM visible_kbs v WHERE v.id = c.kb_id AND v.role IS NOT NULL))`
	err := db.QueryRow(ctx, sql, userID, chatID).
		Scan(&event.KBID, &event.Turn, &event.Unread, &event.ManualUnread, &event.ManualUnreadRevision, &event.Seq)
	if err != nil {
		return HistoryEvent{}, scopedError("load chat history event", err)
	}
	return event, nil
}

func (s *Store) setUnread(ctx context.Context, userID, chatID string, revision int64, unread bool, observedManualRevision *int64) (int64, error) {
	// Clamp to completed work so a client cannot acknowledge future turns.
	// The upsert compares against the locked read-state row, including when a
	// concurrent device has already stored a higher revision.
	const sql = `INSERT INTO chat_read_state (chat_id, user_id, read_revision, manual_unread, manual_unread_revision)
		SELECT c.id, c.user_id,
			CASE WHEN $4::boolean THEN 0 ELSE LEAST($3::bigint, COALESCE((SELECT t.completion_revision` + completionOrder + `), 0)) END,
			$4, $4::integer
		FROM chats c WHERE c.id = $1 AND c.user_id = $2 FOR KEY SHARE OF c
		ON CONFLICT (chat_id, user_id) DO UPDATE
		SET read_revision = GREATEST(chat_read_state.read_revision, EXCLUDED.read_revision),
			(manual_unread, manual_unread_revision) = (
				SELECT next.unread, chat_read_state.manual_unread_revision
					+ (chat_read_state.manual_unread IS DISTINCT FROM next.unread)::integer
				FROM (SELECT CASE WHEN $5::bigint IS NULL OR chat_read_state.manual_unread_revision = $5
					THEN EXCLUDED.manual_unread ELSE chat_read_state.manual_unread END AS unread) next
			)
		RETURNING manual_unread_revision`
	var manualRevision int64
	err := s.pool.QueryRow(ctx, sql, chatID, userID, revision, unread, observedManualRevision).Scan(&manualRevision)
	if err != nil {
		return 0, scopedError("set chat unread state", err)
	}
	s.notify(ctx, StateChange{UserID: userID, ChatID: chatID})
	return manualRevision, nil
}

// MarkRead acknowledges the displayed completion revision of an owned chat.
func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) {
	scope, ok := parseScope(w, r, false)
	if !ok {
		return
	}
	var body struct {
		Revision             *int64          `json:"revision"`
		ManualUnreadRevision json.RawMessage `json:"manual_unread_revision"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&body); err != nil || body.Revision == nil || *body.Revision < 0 ||
		!errors.Is(decoder.Decode(new(json.RawMessage)), io.EOF) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "revision must be a non-negative integer")
		return
	}
	var observedManualRevision *int64
	if body.ManualUnreadRevision != nil {
		if err := json.Unmarshal(body.ManualUnreadRevision, &observedManualRevision); err != nil ||
			observedManualRevision == nil || *observedManualRevision < 0 {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "manual_unread_revision must be a non-negative integer")
			return
		}
	}
	h.setUnread(w, r, scope, *body.Revision, false, observedManualRevision)
}

// MarkUnread marks an owned chat unread, including chats without turns.
func (h *Handler) MarkUnread(w http.ResponseWriter, r *http.Request) {
	scope, ok := parseScope(w, r, false)
	if ok {
		h.setUnread(w, r, scope, 0, true, nil)
	}
}

func (h *Handler) setUnread(w http.ResponseWriter, r *http.Request, scope streamScope, revision int64, unread bool, observedManualRevision *int64) {
	ctx, cancel := context.WithTimeout(r.Context(), databaseTimeout)
	defer cancel()
	manualRevision, err := h.store.setUnread(ctx, scope.user.ID, scope.chatID, revision, unread, observedManualRevision)
	if err != nil {
		writeTurnError(ctx, w, err)
		return
	}
	w.Header().Set("X-Chat-Manual-Unread-Revision", strconv.FormatInt(manualRevision, 10))
	w.WriteHeader(http.StatusNoContent)
}
