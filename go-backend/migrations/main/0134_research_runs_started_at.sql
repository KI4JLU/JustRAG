-- +goose Up
-- A research run's age counts from its last start, not from its creation
-- (Atlas#314 review): a run that waited in the queue is not stale for that
-- wait. Readers treat a running run as gone once COALESCE(started_at,
-- created_at) is older than the job timeout plus a margin
-- (internal/research/runs.go, activeRunSQL).
--   started_at  when a worker last began executing the run; a run waiting
--               in the queue has none.
ALTER TABLE research_runs ADD COLUMN IF NOT EXISTS started_at timestamptz;

-- +goose Down
ALTER TABLE research_runs DROP COLUMN IF EXISTS started_at;
