package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/jobs"
)

// Run statuses (research_runs.status, migration 0133).
const (
	RunRunning   = "running"
	RunComplete  = "complete"
	RunCancelled = "cancelled"
	RunFailed    = "failed"
)

// runStaleAfter is when a run still marked running counts as gone: its
// worker died without finishing it. Measured from the run's last start
// (started_at), or from its creation while it waits in the queue: the job's
// own timeout plus a margin.
var runStaleAfter = jobs.TimeoutFor(jobs.TypeResearchExecution) + 30*time.Minute

// activeRunSQL is the one definition of a run still working, shared by the
// admission count, the running list and (in Go) Get. $1 is runStaleAfter in
// seconds.
const activeRunSQL = `status = 'running' AND COALESCE(started_at, created_at) > now() - make_interval(secs => $1)`

// Run is one research run (a research_runs row).
type Run struct {
	ID       string `json:"id"`
	UserID   string `json:"-"`
	KBID     string `json:"kbId,omitempty"`
	Goal     string `json:"goal"`
	Mode     string `json:"mode"`
	Language string `json:"language"`
	MaxSteps int    `json:"-"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	// Progress is the latest progress event the worker published (a
	// ProgressEvent), for a client that subscribes after the run started.
	Progress json.RawMessage `json:"progress,omitempty"`
	// UserFileID is the report's library file, set once the run completed.
	UserFileID string `json:"userFileId,omitempty"`
	// ReplacesUserFileID is the earlier report this run is a new version of.
	ReplacesUserFileID string     `json:"replacesFileId,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	StartedAt          *time.Time `json:"startedAt,omitempty"`
	FinishedAt         *time.Time `json:"finishedAt,omitempty"`
}

// NewRun is the insert payload of a run.
type NewRun struct {
	UserID, KBID, Goal, Mode, Language string
	MaxSteps                           int
	ReplacesUserFileID                 string // "" for a first run
	// MaxRunning caps the user's runs still working, this one included;
	// 0 = no cap. Create returns ErrBusy at the cap.
	MaxRunning int
}

// ErrBusy is Create's answer when the user runs MaxRunning runs already.
var ErrBusy = errors.New("research: too many runs at a time")

// ErrNotRunning is Complete's answer when the run is no longer running (it
// ended meanwhile, or is gone).
var ErrNotRunning = errors.New("research: run is not running")

// RunStore keeps research runs (research_runs).
type RunStore struct{ pool *pgxpool.Pool }

// NewRunStore creates a RunStore over the main pool.
func NewRunStore(pool *pgxpool.Pool) *RunStore { return &RunStore{pool: pool} }

const runCols = `id::text, user_id::text, COALESCE(kb_id::text, ''), goal, mode, language, max_steps,
	status, COALESCE(error, ''), progress, COALESCE(user_file_id::text, ''),
	COALESCE(replaces_user_file_id::text, ''), created_at, started_at, finished_at`

func scanRun(row pgx.Row) (*Run, error) {
	var r Run
	var progress []byte
	if err := row.Scan(&r.ID, &r.UserID, &r.KBID, &r.Goal, &r.Mode, &r.Language, &r.MaxSteps,
		&r.Status, &r.Error, &progress, &r.UserFileID, &r.ReplacesUserFileID, &r.CreatedAt, &r.StartedAt, &r.FinishedAt); err != nil {
		return nil, err
	}
	if len(progress) > 0 {
		r.Progress = progress
	}
	return &r, nil
}

// Create inserts a running run. With n.MaxRunning the count and the insert
// are one transaction under a per-user advisory lock, so two requests at
// once cannot both pass the cap.
func (s *RunStore) Create(ctx context.Context, n NewRun) (*Run, error) {
	var replaces *string
	if n.ReplacesUserFileID != "" {
		replaces = &n.ReplacesUserFileID
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("create research run: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if n.MaxRunning > 0 {
		// Two statements: the count's snapshot must be taken after the lock
		// is held (one statement's snapshot predates its own lock wait).
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('research_runs:' || $1, 0))`, n.UserID); err != nil {
			return nil, fmt.Errorf("create research run: lock: %w", err)
		}
		var running int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM research_runs
			WHERE `+activeRunSQL+` AND user_id = $2::uuid`,
			runStaleAfter.Seconds(), n.UserID).Scan(&running); err != nil {
			return nil, fmt.Errorf("create research run: count: %w", err)
		}
		if running >= n.MaxRunning {
			return nil, ErrBusy
		}
	}
	r, err := scanRun(tx.QueryRow(ctx, `
		INSERT INTO research_runs (user_id, kb_id, goal, mode, language, max_steps, replaces_user_file_id)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::uuid)
		RETURNING `+runCols,
		n.UserID, n.KBID, n.Goal, n.Mode, n.Language, n.MaxSteps, replaces))
	if err != nil {
		return nil, fmt.Errorf("create research run: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("create research run: commit: %w", err)
	}
	return r, nil
}

// Get returns run id, or nil when there is none (a malformed id included).
// A running run whose last start is older than runStaleAfter is reported as
// failed (activeRunSQL).
func (s *RunStore) Get(ctx context.Context, id string) (*Run, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, nil
	}
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runCols+` FROM research_runs WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get research run: %w", err)
	}
	if r.Status == RunRunning && time.Since(r.lastStart()) > runStaleAfter {
		r.Status = RunFailed
	}
	return r, nil
}

// ListRunning returns userID's runs still working in kbID, oldest first.
func (s *RunStore) ListRunning(ctx context.Context, userID, kbID string) ([]Run, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+runCols+` FROM research_runs
		WHERE `+activeRunSQL+` AND user_id = $2::uuid AND kb_id = $3::uuid
		ORDER BY created_at, id`, runStaleAfter.Seconds(), userID, kbID)
	if err != nil {
		return nil, fmt.Errorf("list research runs: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		r, err := scanRun(row)
		if err != nil {
			return Run{}, err
		}
		return *r, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list research runs: %w", err)
	}
	return out, nil
}

// lastStart is when the run last began: its start, or its creation while it
// waits in the queue (activeRunSQL's COALESCE).
func (r *Run) lastStart() time.Time {
	if r.StartedAt != nil {
		return *r.StartedAt
	}
	return r.CreatedAt
}

// Start records that a worker begins executing run id (each attempt), so
// its age counts from now. False: the run ended meanwhile (cancelled while
// it waited in the queue).
func (s *RunStore) Start(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`UPDATE research_runs SET started_at = now() WHERE id = $1::uuid AND status = 'running'`, id)
	if err != nil {
		return false, fmt.Errorf("start research run: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// storingType is the progress type of a run whose report is being stored.
const storingType = "storing"

// MarkStoring marks run id as storing its report: from then on it can no
// longer be cancelled, and a retry does not run it again. False: the run
// ended first (the cancel button won); store nothing then. Cancel and
// MarkStoring are both one conditional update of the row, so exactly one
// of them wins.
func (s *RunStore) MarkStoring(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE research_runs SET progress = jsonb_build_object('type', $2::text)
		WHERE id = $1::uuid AND status = 'running'`, id, storingType)
	if err != nil {
		return false, fmt.Errorf("mark research run storing: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Cancel ends run id as cancelled unless its report is being stored
// already (MarkStoring won). False: nothing was cancelled; the run is
// storing or has ended.
func (s *RunStore) Cancel(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE research_runs SET status = 'cancelled', error = NULL, finished_at = now()
		WHERE id = $1::uuid AND status = 'running' AND progress->>'type' IS DISTINCT FROM $2`, id, storingType)
	if err != nil {
		return false, fmt.Errorf("cancel research run: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Storing reports whether run's latest progress says its report is being
// stored (MarkStoring).
func Storing(run *Run) bool {
	var ev struct {
		Type string `json:"type"`
	}
	return run != nil && len(run.Progress) > 0 && json.Unmarshal(run.Progress, &ev) == nil && ev.Type == storingType
}

// SetProgress stores the latest progress event of a running run.
func (s *RunStore) SetProgress(ctx context.Context, id string, event []byte) error {
	if _, err := s.pool.Exec(ctx,
		`UPDATE research_runs SET progress = $2::jsonb WHERE id = $1::uuid AND status = 'running'`, id, event); err != nil {
		return fmt.Errorf("set research progress: %w", err)
	}
	return nil
}

// Complete marks a running run complete with the library file it wrote and
// the addresses its report cites; ErrNotRunning when it is not running.
func (s *RunStore) Complete(ctx context.Context, id, userFileID string, urls []string) error {
	if urls == nil {
		urls = []string{}
	}
	raw, err := json.Marshal(urls)
	if err != nil {
		return fmt.Errorf("complete research run: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE research_runs
		SET status = 'complete', user_file_id = $2::uuid, source_urls = $3::jsonb, finished_at = now(), error = NULL
		WHERE id = $1::uuid AND status = 'running'`, id, userFileID, raw)
	if err != nil {
		return fmt.Errorf("complete research run: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotRunning
	}
	return nil
}

// End marks a running run cancelled or failed; msg is the reason ("" for
// none). A run that ended already keeps its status. False: it had ended
// (the cancel button won), so nobody is to be told it failed.
func (s *RunStore) End(ctx context.Context, id, status, msg string) (bool, error) {
	if status != RunCancelled && status != RunFailed {
		return false, fmt.Errorf("end research run: status %q", status)
	}
	var reason *string
	if msg != "" {
		reason = &msg
	}
	tag, err := s.pool.Exec(ctx, `UPDATE research_runs
		SET status = $2, error = $3, finished_at = now()
		WHERE id = $1::uuid AND status = 'running'`, id, status, reason)
	if err != nil {
		return false, fmt.Errorf("end research run: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
