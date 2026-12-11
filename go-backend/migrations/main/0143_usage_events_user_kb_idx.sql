-- +goose NO TRANSACTION
-- +goose Up
-- usage_events gets an index by caller and topic: the KB list reads each
-- topic's last use by the caller (KBRow.MyLastActivityAt, the card's
-- „Genutzt" line) as MAX(created_at) for (user_id, kb_id). With only
-- (kb_id, created_at) that walks every event of the topic until the caller's
-- newest, and all of them for a topic the caller never used — per card.
--
-- usage_events grows with every answered turn, so the build is CONCURRENTLY
-- and the file opts out of goose's transaction. Idempotent (IF NOT EXISTS),
-- except that a failed CONCURRENTLY build leaves an INVALID index that
-- IF NOT EXISTS then skips. Find and drop it before the re-run:
--   SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
--   WHERE NOT i.indisvalid;
--   DROP INDEX CONCURRENTLY usage_events_user_kb_created_idx;
-- Run a single cmd/migrate instance for it, as for 0084 and 0085: a
-- CONCURRENTLY build waits for a second instance blocked on the migrate
-- lock, and the deadlock detector then aborts that second run.

CREATE INDEX CONCURRENTLY IF NOT EXISTS usage_events_user_kb_created_idx
    ON usage_events (user_id, kb_id, created_at DESC);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS usage_events_user_kb_created_idx;
