package adkbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RunStatus is the lifecycle state of an agent_runs row.
type RunStatus string

const (
	RunRunning     RunStatus = "running"
	RunInterrupted RunStatus = "interrupted"
	RunCompleted   RunStatus = "completed"
	RunFailed      RunStatus = "failed"
	RunCancelled   RunStatus = "cancelled"
	RunAbandoned   RunStatus = "abandoned"
)

// OpenInterrupt is one pending interrupt of a paused run.
type OpenInterrupt struct {
	ScriptPath string `json:"scriptPath,omitempty"`
	GrantKey   string `json:"grantKey,omitempty"`
	Tool       string `json:"tool,omitempty"`
	ID         string `json:"id"`
	Reason     string `json:"reason"`
	ToolCallID string `json:"toolCallId,omitempty"`
	// Questions are what a user_question interrupt asked, as the server
	// normalized them: its answer is checked against these.
	Questions json.RawMessage `json:"questions,omitempty"`
}

// Run is one agent_runs row.
type Run struct {
	ID, ThreadID, AppName, UserID, KBID string
	Status                              RunStatus
	Interrupts                          []OpenInterrupt
	ExpiresAt                           *time.Time
}

var (
	ErrNoOpenInterrupt   = errors.New("adkbridge: no open interrupt on this thread")
	ErrInterruptExpired  = errors.New("adkbridge: interrupt expired")
	ErrInterruptMismatch = errors.New("adkbridge: resume must answer exactly the open interrupts")
	// ErrThreadHasOpenInterrupt: the thread already has an unexpired paused run.
	ErrThreadHasOpenInterrupt = errors.New("adkbridge: thread already has an open interrupt")
	// ErrRunNotRunning: the run does not exist or is not in the running state.
	ErrRunNotRunning = errors.New("adkbridge: run is not running")
)

// RunStore persists run bookkeeping for pause/resume.
type RunStore struct {
	pool *pgxpool.Pool
	ttl  time.Duration
}

// NewRunStore returns a store whose interrupts expire after ttl (plan: 24h).
func NewRunStore(pool *pgxpool.Pool, ttl time.Duration) *RunStore {
	return &RunStore{pool: pool, ttl: ttl}
}

// TTL is how long an interrupt stays resumable after the run pauses.
func (s *RunStore) TTL() time.Duration { return s.ttl }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Start records a new running run.
func (s *RunStore) Start(ctx context.Context, r Run) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO agent_runs (id, thread_id, app_name, user_id, kb_id, status)
		VALUES ($1,$2,$3,$4,$5,'running')`, r.ID, r.ThreadID, r.AppName, r.UserID, nullable(r.KBID))
	if err != nil {
		return fmt.Errorf("agent_runs start: %w", err)
	}
	return nil
}

// Interrupt moves a running run to interrupted on in, expiring after the
// store's ttl. An expired, unswept paused run of the same (app, user, thread)
// is abandoned first so it cannot block the new pause; a live one yields
// ErrThreadHasOpenInterrupt.
func (s *RunStore) Interrupt(ctx context.Context, runID string, in []OpenInterrupt) error {
	if len(in) == 0 {
		return errors.New("adkbridge: interrupt requires at least one open interrupt")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.interruptTx(ctx, tx, runID, body)
	})
}

func (s *RunStore) interruptTx(ctx context.Context, tx pgx.Tx, runID string, body []byte) error {
	err := func() error {
		var app, user, thread string
		err := tx.QueryRow(ctx, `SELECT app_name, user_id::text, thread_id FROM agent_runs
			WHERE id=$1 AND status='running' FOR UPDATE`, runID).Scan(&app, &user, &thread)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunNotRunning
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE agent_runs SET status='abandoned', updated_at=now()
			WHERE app_name=$1 AND user_id=$2 AND thread_id=$3 AND status='interrupted' AND expires_at <= now()`,
			app, user, thread); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE agent_runs SET status='interrupted', open_interrupts=$2,
			expires_at = now() + make_interval(secs => $3), updated_at=now() WHERE id=$1`,
			runID, body, s.ttl.Seconds())
		return err
	}()

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "agent_runs_one_open_per_thread" {
		return ErrThreadHasOpenInterrupt
	}
	if err != nil {
		if errors.Is(err, ErrRunNotRunning) {
			return err
		}
		return fmt.Errorf("agent_runs interrupt: %w", err)
	}
	return nil
}

// Finish records a terminal status (completed, failed or cancelled) on a
// run that is still running.
func (s *RunStore) Finish(ctx context.Context, runID string, status RunStatus, errMsg string) error {
	return finishRun(ctx, s.pool, runID, status, errMsg)
}

type runExecer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func finishRun(ctx context.Context, db runExecer, runID string, status RunStatus, errMsg string) error {
	switch status {
	case RunCompleted, RunFailed, RunCancelled:
	default:
		return fmt.Errorf("adkbridge: finish status %q is not terminal", status)
	}
	tag, err := db.Exec(ctx, `UPDATE agent_runs SET status=$2, error=$3, updated_at=now()
		WHERE id=$1 AND status='running'`, runID, string(status), nullable(errMsg))
	if err != nil {
		return fmt.Errorf("agent_runs finish: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrRunNotRunning
	}
	return nil
}

// ClaimResume atomically takes the thread's paused run for userID in kbID
// (empty = a KB-less run) if its open interrupt ids equal interruptIDs and
// it has not expired. A pause recorded in another KB is not found
// (ErrNoOpenInterrupt) and stays claimable there: an approval given in one
// KB can never execute in another. The row moves to completed (the resumed
// run is a new run row), so a second claim finds nothing: exactly-once. An
// expired run is marked abandoned.
func (s *RunStore) ClaimResume(ctx context.Context, appName, userID, threadID, kbID string, interruptIDs []string) (Run, error) {
	var out Run
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		out, err = s.ClaimResumeTx(ctx, tx, appName, userID, threadID, kbID, interruptIDs)
		return err
	})
	if errors.Is(err, ErrInterruptExpired) {
		if expireErr := s.ExpireThreadPause(ctx, appName, userID, threadID, kbID); expireErr != nil {
			return Run{}, expireErr
		}
	}
	return out, err
}

// ClaimResumeTx claims a pause in the same transaction as admission.
func (s *RunStore) ClaimResumeTx(ctx context.Context, tx pgx.Tx, appName, userID, threadID, kbID string, interruptIDs []string) (Run, error) {
	var out Run
	err := func() error {
		var (
			raw     []byte
			expires *time.Time
			expired bool
			kb      *string
		)
		// SKIP LOCKED: a concurrent claimer sees no row instead of waiting,
		// so exactly one of N simultaneous resumes wins. The database clock
		// decides the expiry, as in ExpireThreadPause and HasOpen.
		err := tx.QueryRow(ctx, `SELECT id, open_interrupts, expires_at, COALESCE(expires_at <= now(), false), kb_id::text FROM agent_runs
			WHERE app_name=$1 AND thread_id=$2 AND user_id=$3 AND kb_id IS NOT DISTINCT FROM $4::uuid
			AND status='interrupted' FOR UPDATE SKIP LOCKED`,
			appName, threadID, userID, nullable(kbID)).Scan(&out.ID, &raw, &expires, &expired, &kb)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoOpenInterrupt
		}
		if err != nil {
			return err
		}
		if expired {
			return ErrInterruptExpired
		}
		if err := json.Unmarshal(raw, &out.Interrupts); err != nil {
			return err
		}
		have := make([]string, 0, len(out.Interrupts))
		for _, i := range out.Interrupts {
			have = append(have, i.ID)
		}
		want := slices.Clone(interruptIDs)
		slices.Sort(have)
		slices.Sort(want)
		if !slices.Equal(have, want) {
			return ErrInterruptMismatch
		}
		if _, err := tx.Exec(ctx, `UPDATE agent_runs SET status='completed', updated_at=now() WHERE id=$1`, out.ID); err != nil {
			return err
		}
		out.ThreadID, out.AppName, out.UserID, out.Status, out.ExpiresAt = threadID, appName, userID, RunCompleted, expires
		if kb != nil {
			out.KBID = *kb
		}
		return nil
	}()
	if err != nil {
		return Run{}, err
	}
	return out, nil
}

// ExpireThreadPause closes an expired pause in this scope after a refused claim.
func (s *RunStore) ExpireThreadPause(ctx context.Context, appName, userID, threadID, kbID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE agent_runs SET status='abandoned', updated_at=now()
		WHERE app_name=$1 AND user_id=$2 AND thread_id=$3 AND kb_id IS NOT DISTINCT FROM $4::uuid
		AND status='interrupted' AND expires_at <= now()`, appName, userID, threadID, nullable(kbID))
	if err != nil {
		return fmt.Errorf("expire thread pause: %w", err)
	}
	return nil
}

// ThreadKB returns the KB the thread is bound to: the kb_id of userID's
// first run on it ("" for a KB-less thread). found is false when userID has
// no run on the thread. The first run, not the latest, defines the binding:
// a refused resume from another KB still writes a (failed) run row.
func (s *RunStore) ThreadKB(ctx context.Context, appName, userID, threadID string) (kbID string, found bool, err error) {
	var kb *string
	err = s.pool.QueryRow(ctx, `SELECT kb_id::text FROM agent_runs WHERE app_name=$1 AND user_id=$2
		AND thread_id=$3 ORDER BY created_at ASC, id ASC LIMIT 1`, appName, userID, threadID).Scan(&kb)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("agent_runs thread kb: %w", err)
	}
	if kb != nil {
		kbID = *kb
	}
	return kbID, true, nil
}

// HasOpen reports whether the thread has an unexpired paused run for userID.
func (s *RunStore) HasOpen(ctx context.Context, appName, userID, threadID string) (bool, error) {
	return hasOpenRun(ctx, s.pool, appName, userID, threadID)
}

func hasOpenRun(ctx context.Context, db querier, appName, userID, threadID string) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agent_runs WHERE app_name=$1 AND user_id=$2
		AND thread_id=$3 AND status='interrupted' AND expires_at > now())`, appName, userID, threadID).Scan(&ok)
	return ok, err
}

// ExpireStale abandons every interrupted run past its expiry.
func (s *RunStore) ExpireStale(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE agent_runs SET status='abandoned', updated_at=now()
		WHERE status='interrupted' AND expires_at < now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
