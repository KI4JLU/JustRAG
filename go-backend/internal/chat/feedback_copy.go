package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/notifications"
	"github.com/justrag/go-backend/internal/pgxutil"
)

type answerDiagnostics struct {
	Model      string `json:"model,omitempty"`
	DurationMS int64  `json:"durationMs"`
	ErrorCode  string `json:"errorCode,omitempty"`
}

type feedbackCopy struct {
	Messages        []copiedMessage `json:"messages"`
	CreatedAt       time.Time       `json:"createdAt"`
	Questions       int             `json:"questions"`
	Answers         int             `json:"answers"`
	Sources         int             `json:"sources"`
	SettingsVersion *int            `json:"settingsVersion,omitempty"`
}

type copiedMessage struct {
	Role            string           `json:"role"`
	Content         string           `json:"content"`
	CreatedAt       time.Time        `json:"createdAt"`
	Sources         []ChatSource     `json:"sources"`
	StructuredTable *StructuredTable `json:"structured_table,omitempty"`
}

func saveFeedbackCopy(ctx context.Context, tx pgx.Tx, messageID, chatID string, in FeedbackInput) error {
	technical := in.TechnicalKind != ""
	if !in.CopyChat || technical {
		if _, err := tx.Exec(ctx, `DELETE FROM kb_feedback_snapshots WHERE message_id = $1 AND NOT technical`, messageID); err != nil {
			return fmt.Errorf("remove topic copy: %w", err)
		}
	}
	if !in.CopyChat {
		return nil
	}

	// The message update serializes submissions for this message. A technical
	// report already received remains in the admin queue. A retry or edit can
	// remove the name without replacing its transcript or sending another receipt.
	if technical {
		res, err := tx.Exec(ctx, `UPDATE kb_feedback_snapshots SET named = $2
			WHERE message_id = $1 AND technical`, messageID, in.Named)
		if err != nil {
			return fmt.Errorf("update report consent: %w", err)
		}
		if res.RowsAffected() > 0 {
			return nil
		}
	}

	copy, err := captureFeedbackCopy(ctx, tx, messageID, chatID, in.RedactCitations)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(copy)
	if err != nil {
		return fmt.Errorf("encode feedback copy: %w", err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO kb_feedback_snapshots (message_id, technical, kb_id, user_id, named, preview_role, reason, comment, role_id, created_at, payload)
		SELECT m.id, $2, c.kb_id, c.user_id, m.feedback_named, c.preview_role, m.feedback_reason,
		       m.feedback_comment, c.role_id, m.feedback_updated_at, $3::jsonb
		FROM messages m JOIN chats c ON c.id = m.chat_id WHERE m.id = $1
		ON CONFLICT (message_id, technical) DO UPDATE SET named = EXCLUDED.named,
		    reason = EXCLUDED.reason, comment = EXCLUDED.comment, created_at = EXCLUDED.created_at,
		    payload = EXCLUDED.payload, resolution_id = NULL`, messageID, technical, raw)
	if err != nil {
		return fmt.Errorf("insert feedback copy: %w", err)
	}
	if technical {
		return saveTechnicalReport(ctx, tx, messageID, in)
	}
	return nil
}

// transcriptRow is one message of a frozen copy as the queries read it.
type transcriptRow struct {
	Role            string          `db:"role"`
	Content         string          `db:"content"`
	CreatedAt       time.Time       `db:"created_at"`
	Sources         json.RawMessage `db:"sources"`
	StructuredTable json.RawMessage `db:"structured_table"`
}

// feedbackAncestry is the rated message and its ancestors, root first: the
// branch the conversation view shows for it (getPathToRoot in
// web/src/utils/messageTree.ts follows the same parent pointers). Siblings —
// other versions of a turn — are never on it.
const feedbackAncestry = `
	WITH RECURSIVE path AS (
		SELECT id, parent_message_id, role, content, created_at, sources, structured_table, 0 AS depth
		FROM messages WHERE id = $1 AND chat_id = $2
		UNION ALL
		SELECT m.id, m.parent_message_id, m.role, m.content, m.created_at, m.sources, m.structured_table, p.depth + 1
		FROM messages m JOIN path p ON m.id = p.parent_message_id WHERE m.chat_id = $2
	)
	SELECT role, content, created_at, sources, structured_table FROM path
	WHERE role IN ('user', 'ai') ORDER BY depth DESC`

// legacyTranscript reads an unthreaded chat up to the rated message, oldest
// first, when the whole chat has no parent pointer at all; otherwise it
// returns no rows.
const legacyTranscript = `
	SELECT m.role, m.content, m.created_at, m.sources, m.structured_table
	FROM messages m, (SELECT created_at, id FROM messages WHERE id = $1 AND chat_id = $2) rated
	WHERE m.chat_id = $2 AND (m.created_at, m.id) <= (rated.created_at, rated.id)
	  AND NOT EXISTS (SELECT 1 FROM messages t WHERE t.chat_id = $2 AND t.parent_message_id IS NOT NULL)
	ORDER BY m.created_at, m.id`

// feedbackTranscript returns the messages a frozen copy of messageID holds.
//
// The rule is the conversation view's: the rated message and its ancestors
// (feedbackAncestry). An answer without a parent is a root, and its copy is
// the answer alone — anything earlier in the chat may belong to another
// branch the person never saw next to it.
//
// The one exception is a positively identified legacy chat: no message of
// the chat has a parent pointer (written before branching or by a client
// that sends none), and the messages up to the rated one alternate question
// and answer, beginning with a question and ending with the rated answer.
// Such a transcript is unambiguous: there are no versions, so the
// chronological prefix is the conversation. Any other shape — one parent
// pointer anywhere, two questions or answers in a row, another role —
// keeps the answer alone.
func feedbackTranscript(ctx context.Context, tx pgx.Tx, messageID, chatID string) ([]transcriptRow, error) {
	path, err := pgxutil.QueryRows[transcriptRow](ctx, tx, feedbackAncestry, messageID, chatID)
	if err != nil {
		return nil, fmt.Errorf("load feedback transcript: %w", err)
	}
	if len(path) != 1 {
		return path, nil
	}
	legacy, err := pgxutil.QueryRows[transcriptRow](ctx, tx, legacyTranscript, messageID, chatID)
	if err != nil {
		return nil, fmt.Errorf("load legacy feedback transcript: %w", err)
	}
	if unambiguousLegacy(legacy) {
		return legacy, nil
	}
	return path, nil
}

// unambiguousLegacy reports whether rows (oldest first, ending with the rated
// answer) alternate user and ai strictly, starting with user.
func unambiguousLegacy(rows []transcriptRow) bool {
	if len(rows) < 2 || len(rows)%2 != 0 {
		return false
	}
	for i, r := range rows {
		want := "user"
		if i%2 == 1 {
			want = "ai"
		}
		if r.Role != want {
			return false
		}
	}
	return true
}

func captureFeedbackCopy(ctx context.Context, tx pgx.Tx, messageID, chatID string, redact bool) (feedbackCopy, error) {
	rows, err := feedbackTranscript(ctx, tx, messageID, chatID)
	if err != nil {
		return feedbackCopy{}, err
	}
	messages := make([]MessageRow, 0, len(rows))
	for _, row := range rows {
		message, err := toMessageRow(messageDBRow{
			Role: row.Role, Content: row.Content, CreatedAt: row.CreatedAt,
			Sources: row.Sources, StructuredTable: row.StructuredTable,
		})
		if err != nil {
			return feedbackCopy{}, fmt.Errorf("read feedback transcript: %w", err)
		}
		messages = append(messages, message)
	}
	if redact {
		RedactMessagesForReader(messages)
	}
	var out feedbackCopy
	err = tx.QueryRow(ctx, `SELECT m.created_at,
		COALESCE((m.answer_diagnostics->>'settingsVersion')::int,
		 (SELECT MAX(number) FROM kb_settings_versions WHERE kb_id = c.kb_id AND created_at <= m.created_at::timestamptz))
		FROM messages m JOIN chats c ON c.id = m.chat_id WHERE m.id = $1`, messageID).
		Scan(&out.CreatedAt, &out.SettingsVersion)
	if err != nil {
		return feedbackCopy{}, fmt.Errorf("load copied answer version: %w", err)
	}
	out.Messages = make([]copiedMessage, 0, len(messages))
	for _, m := range messages {
		var sources []ChatSource
		if len(m.Sources) > 0 {
			if err := json.Unmarshal(m.Sources, &sources); err != nil {
				return feedbackCopy{}, fmt.Errorf("decode copied sources: %w", err)
			}
		}
		out.Messages = append(out.Messages, copiedMessage{
			Role: m.Role, Content: m.Content, CreatedAt: m.CreatedAt, Sources: sources, StructuredTable: m.StructuredTable,
		})
		if m.Role == "user" {
			out.Questions++
		} else {
			out.Answers++
			out.Sources += len(sources)
		}
	}
	return out, nil
}

func saveTechnicalReport(ctx context.Context, tx pgx.Tx, messageID string, in FeedbackInput) error {
	var model, errorCode, reporter string
	var duration *int64
	err := tx.QueryRow(ctx, `SELECT COALESCE(m.answer_diagnostics->>'model', ''),
		COALESCE(m.answer_diagnostics->>'errorCode', ''), (m.answer_diagnostics->>'durationMs')::bigint,
		c.user_id::text FROM messages m JOIN chats c ON c.id = m.chat_id WHERE m.id = $1`, messageID).
		Scan(&model, &errorCode, &duration, &reporter)
	if err != nil {
		return fmt.Errorf("load technical report diagnostics: %w", err)
	}

	// Serialize group creation by the complete matching key, even when
	// there is no group row to lock yet.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(
		jsonb_build_array($1::text, $2::text, $3::text)::text, 130))`, in.TechnicalKind, model, errorCode); err != nil {
		return fmt.Errorf("lock technical report group: %w", err)
	}
	var groupID string
	err = tx.QueryRow(ctx, `SELECT id FROM tech_report_groups
		WHERE kind = $1 AND model = $2 AND error_code = $3
		  AND created_at >= now() - interval '24 hours'
		ORDER BY created_at DESC LIMIT 1 FOR UPDATE`, in.TechnicalKind, model, errorCode).Scan(&groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO tech_report_groups (kind, model, error_code)
			VALUES ($1, $2, $3) RETURNING id`, in.TechnicalKind, model, errorCode).Scan(&groupID)
	}
	if err != nil {
		return fmt.Errorf("find technical report group: %w", err)
	}
	// A new occurrence within the same window puts a previously fixed
	// problem back into the open queue.
	if _, err := tx.Exec(ctx, `UPDATE tech_report_groups SET status = 'new' WHERE id = $1 AND status = 'resolved'`, groupID); err != nil {
		return fmt.Errorf("reopen technical report group: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tech_reports (message_id, group_id, duration_ms)
		VALUES ($1, $2, $3)`, messageID, groupID, duration); err != nil {
		return fmt.Errorf("insert technical report: %w", err)
	}
	receipt, err := notifications.CreateInTx(ctx, tx, notifications.Event{Type: notifications.TypeTechReportReceived}, []string{reporter})
	if err != nil {
		return fmt.Errorf("create technical report receipt: %w", err)
	}
	if in.Receipt != nil {
		*in.Receipt = receipt
	}
	return nil
}

func (h *Handler) completionDiagnostics(ctx context.Context, kbID string, started time.Time) *answerDiagnostics {
	d := &answerDiagnostics{DurationMS: time.Since(started).Milliseconds()}
	if h.aiResolver != nil {
		if cfg, err := h.aiResolver.Resolve(ctx, kbID); err == nil {
			d.Model = cfg.ChatModel
		}
	}
	return d
}
