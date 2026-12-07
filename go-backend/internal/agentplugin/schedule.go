package agentplugin

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/syncwindow"
)

// ScheduleStore adapts plugin nightly settings to the worker’s daily slots.
type ScheduleStore struct{ Pool *pgxpool.Pool }

func (ScheduleStore) Kind() string { return "agent_plugin" }
func (s ScheduleStore) list(ctx context.Context, condition string, args ...any) ([]syncwindow.DueSource, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id::text FROM harness_plugins WHERE sync_schedule='nightly' AND EXISTS(SELECT 1 FROM site_configs WHERE key='agent_chat_enabled' AND lower(btrim(value)) IN ('true','1')) AND `+condition, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (syncwindow.DueSource, error) {
		var src syncwindow.DueSource
		err := row.Scan(&src.ID)
		src.Schedule = syncwindow.ScheduleDaily
		return src, err
	})
}
func (s ScheduleStore) ListUnscheduled(ctx context.Context) ([]syncwindow.DueSource, error) {
	return s.list(ctx, "next_sync_at IS NULL")
}
func (s ScheduleStore) ListDue(ctx context.Context, now time.Time) ([]syncwindow.DueSource, error) {
	return s.list(ctx, "next_sync_at <= $1", now)
}
func (s ScheduleStore) MarkScheduled(ctx context.Context, id string, next time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE harness_plugins SET next_sync_at=$2 WHERE id=$1 AND sync_schedule='nightly'`, id, next)
	return err
}
