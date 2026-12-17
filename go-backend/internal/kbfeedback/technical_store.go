package kbfeedback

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

type techGroup struct {
	ID         string    `json:"id" db:"id"`
	Kind       string    `json:"kind" db:"kind"`
	Model      string    `json:"model" db:"model"`
	ErrorCode  string    `json:"errorCode,omitempty" db:"error_code"`
	Status     string    `json:"status" db:"status"`
	Note       *string   `json:"note,omitempty" db:"note"`
	IssueURL   *string   `json:"issueUrl,omitempty" db:"issue_url"`
	Comment    *string   `json:"comment,omitempty" db:"comment"`
	KBTitle    *string   `json:"kbTitle,omitempty" db:"kb_title"`
	KBID       *string   `json:"kbId,omitempty" db:"kb_id"`
	ReportedAt time.Time `json:"reportedAt" db:"reported_at"`
	Count      int       `json:"count" db:"count"`
	// ReadAt is when a system admin last marked the group read (shared by
	// all admins); nil while unread. A new report in the group unsets it.
	ReadAt *time.Time `json:"readAt,omitempty" db:"read_at"`
}

type techReport struct {
	ID           string    `json:"id" db:"id"`
	Comment      *string   `json:"comment,omitempty" db:"comment"`
	KBTitle      *string   `json:"kbTitle,omitempty" db:"kb_title"`
	KBID         *string   `json:"kbId,omitempty" db:"kb_id"`
	RoleID       *string   `json:"roleId,omitempty" db:"role_id"`
	ReporterName *string   `json:"reporterName,omitempty" db:"reporter_name"`
	DurationMS   *int64    `json:"durationMs,omitempty" db:"duration_ms"`
	ReportedAt   time.Time `json:"reportedAt" db:"reported_at"`
}

type techQuery struct {
	Status, Kind, Model string
	Since               time.Time
	Offset              int
}

const techPageSize = 50

type techPage struct {
	Groups []techGroup `json:"groups"`
	Models []string    `json:"models"`
	More   bool        `json:"more"`
}

type techPatch struct {
	Status   string `json:"status"`
	Note     string `json:"note"`
	IssueURL string `json:"issueUrl"`
}

const techGroupSelect = `
	SELECT g.id, g.kind, g.model, g.error_code, g.status, g.note, g.issue_url, g.read_at,
	       latest.comment, kb.name AS kb_title, latest.kb_id, latest.reported_at, counts.count
	FROM tech_report_groups g
	JOIN LATERAL (
		SELECT s.comment, s.kb_id, s.created_at AS reported_at
		FROM tech_reports r
		JOIN kb_feedback_snapshots s ON s.message_id = r.message_id AND s.technical
		WHERE r.group_id = g.id
		ORDER BY s.created_at DESC, s.message_id DESC LIMIT 1
	) latest ON true
	LEFT JOIN knowledge_bases kb ON kb.id = latest.kb_id
	JOIN LATERAL (
		SELECT count(*)::int AS count FROM tech_reports r WHERE r.group_id = g.id
	) counts ON true`

func (s *PGStore) listTechGroups(ctx context.Context, q techQuery) (techPage, error) {
	groups, err := pgxutil.QueryRows[techGroup](ctx, s.pool, techGroupSelect+`
		WHERE g.created_at >= $1::timestamptz - interval '24 hours' AND latest.reported_at >= $1
		  AND ($2 = 'all' OR (g.status = 'resolved') = ($2 = 'resolved'))
		  AND ($3 = '' OR g.kind = $3) AND ($4 = '' OR g.model = $4)
		ORDER BY g.created_at DESC, g.id DESC OFFSET $5 LIMIT $6`, q.Since, q.Status, q.Kind, q.Model, q.Offset, techPageSize+1)
	if err != nil {
		return techPage{}, fmt.Errorf("list technical report groups: %w", err)
	}
	out := techPage{Groups: groups, More: len(groups) > techPageSize}
	if out.More {
		out.Groups = out.Groups[:techPageSize]
	}
	err = s.pool.QueryRow(ctx, `SELECT ARRAY(SELECT DISTINCT g.model FROM tech_report_groups g
		WHERE g.model <> '' AND EXISTS (SELECT 1 FROM tech_reports r WHERE r.group_id = g.id)
		ORDER BY g.model)`).Scan(&out.Models)
	if err != nil {
		return techPage{}, fmt.Errorf("list technical report models: %w", err)
	}
	return out, nil
}

func (s *PGStore) techOpenCount(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*)::int FROM tech_report_groups g
		WHERE status <> 'resolved' AND EXISTS (SELECT 1 FROM tech_reports r WHERE r.group_id = g.id)`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count open technical report groups: %w", err)
	}
	return n, nil
}

// techReportPage is how many reports of a group one detail request returns.
const techReportPage = 50

// getTechGroup loads a group and one page of its reports, newest first:
// those older than before when it is set. next is the cursor of the
// following page, nil on the last one. A group can collect any number of
// reports, so the detail never loads them all at once.
func (s *PGStore) getTechGroup(ctx context.Context, id string, before *notifications.Cursor) (*techGroup, []techReport, *notifications.Cursor, error) {
	group, err := pgxutil.QueryOne[techGroup](ctx, s.pool, techGroupSelect+` WHERE g.id = $1`, id)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get technical report group: %w", err)
	}
	if group == nil {
		return nil, nil, nil, ErrNotFound
	}
	var at, after any
	if before != nil {
		at, after = before.CreatedAt, before.ID
	}
	reports, err := pgxutil.QueryRows[techReport](ctx, s.pool, `
		SELECT r.message_id AS id, s.comment, s.kb_id, kb.name AS kb_title, s.role_id, r.duration_ms,
		       s.created_at AS reported_at, `+reporterName+` AS reporter_name
		FROM tech_reports r
		JOIN kb_feedback_snapshots s ON s.message_id = r.message_id AND s.technical
		LEFT JOIN knowledge_bases kb ON kb.id = s.kb_id
		LEFT JOIN users u ON u.id = s.user_id AND s.named
		WHERE r.group_id = $1
		  AND ($2::timestamptz IS NULL OR (s.created_at, r.message_id) < ($2::timestamptz, $3::uuid))
		ORDER BY s.created_at DESC, r.message_id DESC
		LIMIT $4`, id, at, after, techReportPage+1)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get technical reports: %w", err)
	}
	if reports == nil {
		reports = []techReport{}
	}
	var next *notifications.Cursor
	if len(reports) > techReportPage {
		reports = reports[:techReportPage]
		last := reports[techReportPage-1]
		next = &notifications.Cursor{CreatedAt: last.ReportedAt, ID: last.ID}
	}
	return group, reports, next, nil
}

func (s *PGStore) patchTechGroup(ctx context.Context, id string, in techPatch) ([]notifications.Created, error) {
	var created []notifications.Created
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT g.status FROM tech_report_groups g
			WHERE g.id = $1 AND EXISTS (SELECT 1 FROM tech_reports r WHERE r.group_id = g.id)
			FOR UPDATE`, id).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tech_report_groups
			SET status = $2, note = NULLIF($3, ''), issue_url = NULLIF($4, '') WHERE id = $1`,
			id, in.Status, in.Note, in.IssueURL); err != nil {
			return err
		}
		// The reporters hear when their report is taken up and when it is
		// resolved; going back to „Neu" tells nobody.
		typ := map[string]notifications.Type{"reviewing": notifications.TypeTechReportReviewing, "resolved": notifications.TypeTechReportResolved}[in.Status]
		if typ == "" || status == in.Status {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT s.user_id::text FROM tech_reports r
			JOIN kb_feedback_snapshots s ON s.message_id = r.message_id AND s.technical
			WHERE r.group_id = $1 AND s.user_id IS NOT NULL`, id)
		if err != nil {
			return err
		}
		recipients, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		created, err = notifications.CreateInTx(ctx, tx, notifications.Event{Type: typ}, recipients)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("update technical report group: %w", err)
	}
	return created, nil
}

// markTechRead marks a group read or unread for every system admin.
func (s *PGStore) markTechRead(ctx context.Context, id string, read bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE tech_report_groups g
		SET read_at = CASE WHEN $2 THEN now() END
		WHERE g.id = $1 AND EXISTS (SELECT 1 FROM tech_reports r WHERE r.group_id = g.id)`, id, read)
	if err != nil {
		return fmt.Errorf("mark technical report group read: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) techSnapshot(ctx context.Context, groupID, messageID string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := s.pool.QueryRow(ctx, `SELECT s.payload
		FROM tech_reports r JOIN kb_feedback_snapshots s ON s.message_id = r.message_id AND s.technical
		WHERE r.group_id = $1 AND r.message_id = $2`, groupID, messageID).Scan(&raw)
	return readSnapshot(raw, err)
}

func (s *PGStore) topicSnapshot(ctx context.Context, kbID, itemID string) (json.RawMessage, error) {
	kind, id, ok := splitItemID(itemID)
	if !ok || kind != "a" {
		return nil, ErrNotFound
	}
	var raw json.RawMessage
	err := s.pool.QueryRow(ctx, `
		SELECT s.payload FROM kb_feedback_snapshots s
		JOIN kb_answer_feedback m ON m.id = s.message_id AND m.kb_id = s.kb_id
		WHERE s.kb_id = $1 AND s.message_id = $2 AND NOT s.technical AND `+countedChat("m"), kbID, id).Scan(&raw)
	return readSnapshot(raw, err)
}

func readSnapshot(raw json.RawMessage, err error) (json.RawMessage, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load feedback snapshot: %w", err)
	}
	return raw, nil
}
