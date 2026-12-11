package notifications

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// DefaultUpdateIntervalMonths is the interval of a shared or public topic
// whose owners never chose one.
const DefaultUpdateIntervalMonths = 6

// UsedBySharedSQL is true, over a knowledge_bases row aliased kb, when
// somebody besides the owner uses the topic: an active kb_members row other
// than the owner's that is no expert reviewer's temporary access (review_id).
// Unlike kbaccess.SharedSQL — the access ladder's flag, which a review grant
// does set — a review does not make the topic need an update interval.
var UsedBySharedSQL = `EXISTS (SELECT 1 FROM kb_members um WHERE um.kb_id = kb.id AND um.role <> 'owner'
	AND um.review_id IS NULL AND ` + kbaccess.ActiveMemberSQL("um") + `)`

// UpdateIntervalRequiredSQL is true, over a knowledge_bases row aliased kb,
// when the topic must have an update interval: it is public, or shared
// (UsedBySharedSQL).
var UpdateIntervalRequiredSQL = `(kb.visibility = 'public' OR ` + UsedBySharedSQL + `)`

// UpdateIntervalSQL is a topic's effective update interval over a
// knowledge_bases row aliased kb: the stored one, else the default (the 6 is
// DefaultUpdateIntervalMonths) once the interval is required. NULL means no
// reminder and no due date, which only a private, unshared topic may have.
var UpdateIntervalSQL = `COALESCE(kb.update_interval_months,
	CASE WHEN ` + UpdateIntervalRequiredSQL + ` THEN 6 END)`

type dueTopic struct {
	ID     string `db:"id"`
	Title  string `db:"title"`
	Public bool   `db:"public"`
	Months int    `db:"months"`
}

// updateDueBatch caps the topics one sweep claims, stalest first: one run
// stays one short transaction and the rest follow on the next runs.
const updateDueBatch = 50

// SweepUpdateDue records at most one freshness reminder for the most recent
// successful ingestion. Claim and recipient rows commit together, so another
// worker cannot send a duplicate and a failed insert can be retried.
func (p *Producers) SweepUpdateDue(ctx context.Context) {
	if p == nil || p.svc == nil {
		return
	}
	created, err := p.recordUpdateDue(ctx)
	if err != nil {
		logctx.From(ctx).Warn("notifications.update_due_failed", "error", err)
		return
	}
	p.PublishCreated(ctx, created)
}

func (p *Producers) recordUpdateDue(ctx context.Context) ([]Created, error) {
	var created []Created
	err := pgxutil.WithTx(ctx, p.pool, func(tx pgx.Tx) error {
		// Match the topic card's lastIngestedAt: latest successful or partial
		// ingestion heartbeat. A new ingestion supersedes the old reminder.
		due, err := pgxutil.QueryRows[dueTopic](ctx, tx, `
			WITH due AS (
				SELECT kb.id, last.ingested_at,
				       GREATEST(eff.months,
				           (extract(year FROM age(now(), last.ingested_at)) * 12 +
				            extract(month FROM age(now(), last.ingested_at)))::int) AS months
				FROM knowledge_bases kb
				JOIN LATERAL (
					SELECT max(COALESCE(f.progress_updated_at, f.created_at))::timestamptz AS ingested_at
					FROM files f WHERE f.kb_id = kb.id AND f.status IN ('completed', 'partial')
				) last ON true
				CROSS JOIN LATERAL (SELECT `+UpdateIntervalSQL+` AS months) eff
				WHERE last.ingested_at + make_interval(months => eff.months) < now()
				  AND (kb.update_reminded_at IS NULL OR kb.update_reminded_at < last.ingested_at)
				ORDER BY last.ingested_at, kb.id
				LIMIT `+fmt.Sprint(updateDueBatch)+`
				FOR UPDATE OF kb SKIP LOCKED
			)
			UPDATE knowledge_bases kb SET update_reminded_at = due.ingested_at
			FROM due WHERE kb.id = due.id
			RETURNING kb.id, kb.name AS title, kb.visibility = 'public' AS public, due.months`)
		if err != nil {
			return fmt.Errorf("claim freshness reminders: %w", err)
		}
		for _, topic := range due {
			rows, err := tx.Query(ctx, `
				SELECT user_id::text FROM kb_members WHERE kb_id = $1 AND role IN ('owner', 'admin')
				UNION SELECT id::text FROM users WHERE $2 AND role IN ('admin', 'superadmin') AND disabled_at IS NULL`,
				topic.ID, topic.Public)
			if err != nil {
				return fmt.Errorf("load freshness recipients: %w", err)
			}
			recipients, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return fmt.Errorf("read freshness recipients: %w", err)
			}
			batch, err := CreateInTx(ctx, tx, Event{
				Type: TypeKBUpdateDue, KBID: topic.ID,
				Data: map[string]any{"kbTitle": topic.Title, "months": topic.Months},
			}, recipients)
			if err != nil {
				return fmt.Errorf("write freshness notification: %w", err)
			}
			created = append(created, batch...)
		}
		return nil
	})
	return created, err
}
