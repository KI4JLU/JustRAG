-- +goose NO TRANSACTION
-- +goose Up
-- files.pending_replace_of (migration 0117) gets an index: a replace checks
-- that no other copy is pending to take the same copy's place (one
-- successor per copy, internal/files HasPendingReplace and
-- MarkPendingReplace), and deleting a file sets the column NULL in copies
-- pointing at it (its ON DELETE SET NULL); without the index both scan
-- files. Partial, as almost no copy has a swap pending.
--
-- files is large (migrations/README.md), so the build is CONCURRENTLY and
-- the file opts out of goose's transaction. Idempotent (IF NOT EXISTS),
-- except that a failed CONCURRENTLY build leaves an INVALID index that
-- IF NOT EXISTS then skips. Find and drop it before the re-run:
--   SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
--   WHERE NOT i.indisvalid;
--   DROP INDEX CONCURRENTLY files_pending_replace_of_idx;
-- Run a single cmd/migrate instance for it, as for 0084 and 0085: a
-- CONCURRENTLY build waits for a second instance blocked on the migrate
-- lock, and the deadlock detector then aborts that second run.

CREATE INDEX CONCURRENTLY IF NOT EXISTS files_pending_replace_of_idx
    ON files (pending_replace_of) WHERE pending_replace_of IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS files_pending_replace_of_idx;
