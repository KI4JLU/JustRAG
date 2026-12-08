//go:build integration

// Runs the real HandleRun — row states and advisory locks — against a live
// main Postgres. Skipped when DB_* env is unset.

package admineval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/eval"
	"github.com/justrag/go-backend/internal/jobs"
)

func workerTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("requires DB_* env (main Postgres)")
	}
	pool, err := pgxpool.New(context.Background(), fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name))
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// queuedRun inserts a KB with one queued run and returns the run's task.
func queuedRun(t *testing.T, pool *pgxpool.Pool, store *eval.Store) (kbID, runID uuid.UUID, task *asynq.Task) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO knowledge_bases (name) VALUES ($1) RETURNING id`, "eval-worker-"+uuid.NewString()).Scan(&kbID); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM eval_runs WHERE kb_id = $1`, kbID)
		_, _ = pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1`, kbID)
	})
	runID, err := store.Insert(ctx, eval.Run{KBID: kbID, FixtureHash: "h", ConfigSnapshot: json.RawMessage(`{}`), TopK: 10})
	if err != nil {
		t.Fatalf("insert run: %v", err)
	}
	payload, err := json.Marshal(RunPayload{RunID: runID})
	if err != nil {
		t.Fatal(err)
	}
	return kbID, runID, asynq.NewTask(jobs.TypeEvalRun, payload)
}

func wantRun(t *testing.T, store *eval.Store, id uuid.UUID, status string) *eval.Run {
	t.Helper()
	run, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != status {
		t.Fatalf("status = %q, want %q", run.Status, status)
	}
	return run
}

func TestHandleRun_Completed(t *testing.T) {
	pool := workerTestPool(t)
	store := eval.NewStore(pool)
	_, id, task := queuedRun(t, pool, store)

	w := NewWorker(pool, store, func(_ context.Context, r eval.Run) (json.RawMessage, error) {
		if r.ID != id {
			t.Errorf("run id = %s, want %s", r.ID, id)
		}
		wantRun(t, store, id, "running")
		return json.RawMessage(`{"k":10}`), nil
	})
	if err := w.HandleRun(context.Background(), task); err != nil {
		t.Fatalf("HandleRun: %v", err)
	}
	run := wantRun(t, store, id, "completed")
	var report struct{ K int }
	if err := json.Unmarshal(run.Report, &report); err != nil || report.K != 10 {
		t.Errorf("report = %s (%v), want the runner's", run.Report, err)
	}
}

// A failed run is recorded and not retried. The outcome is written even when
// the task's own context has ended by then.
func TestHandleRun_RunErrorIsRecordedNotRetried(t *testing.T) {
	pool := workerTestPool(t)
	store := eval.NewStore(pool)
	_, id, task := queuedRun(t, pool, store)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := NewWorker(pool, store, func(context.Context, eval.Run) (json.RawMessage, error) {
		cancel()
		return nil, errors.New("embedding service unreachable")
	})
	if err := w.HandleRun(ctx, task); err != nil {
		t.Fatalf("a failed run must not be retried: %v", err)
	}
	if run := wantRun(t, store, id, "failed"); run.ErrorMessage != "embedding service unreachable" {
		t.Errorf("error message = %q", run.ErrorMessage)
	}
}

// While the KB's lock or every global slot is taken the task is retried and
// the run stays queued; once free it runs, so HandleRun left no lock behind.
func TestHandleRun_WaitsForLocks(t *testing.T) {
	pool := workerTestPool(t)
	store := eval.NewStore(pool)
	kbID, id, task := queuedRun(t, pool, store)
	ctx := context.Background()

	ran := 0
	w := NewWorker(pool, store, func(context.Context, eval.Run) (json.RawMessage, error) {
		ran++
		return json.RawMessage(`{}`), nil
	})
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	defer func() { _, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock_all()`) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`SELECT pg_advisory_lock(hashtextextended($1, 0))`, "eval:"+kbID.String())
	if err := w.HandleRun(ctx, task); err == nil || !strings.Contains(err.Error(), "this KB") {
		t.Fatalf("KB lock held: err = %v, want a retry", err)
	}
	wantRun(t, store, id, "queued")

	exec(`SELECT pg_advisory_unlock_all()`)
	for i := range int64(evalGlobalSlots) {
		exec(`SELECT pg_advisory_lock($1)`, evalSlotKeyBase+i)
	}
	if err := w.HandleRun(ctx, task); err == nil || !strings.Contains(err.Error(), "concurrency cap") {
		t.Fatalf("all slots held: err = %v, want a retry", err)
	}
	wantRun(t, store, id, "queued")
	if ran != 0 {
		t.Fatalf("the eval ran %d times without its locks", ran)
	}

	exec(`SELECT pg_advisory_unlock_all()`)
	if err := w.HandleRun(ctx, task); err != nil {
		t.Fatalf("locks free: %v", err)
	}
	wantRun(t, store, id, "completed")
}
