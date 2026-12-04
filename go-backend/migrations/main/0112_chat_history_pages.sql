-- +goose NO TRANSACTION
-- +goose Up
-- Seek within one user's plain history for each sidebar sort. The first page
-- also reads their kept chats in activity order under a separate cap.
-- Run one migrator. If a concurrent build fails, check pg_index.indisvalid
-- and DROP INDEX CONCURRENTLY the invalid index before rerunning.
CREATE INDEX CONCURRENTLY IF NOT EXISTS chats_plain_activity_idx
    ON chats (user_id, updated_at DESC, id DESC)
    WHERE pinned_at IS NULL AND section_id IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS chats_plain_created_idx
    ON chats (user_id, created_at DESC, id DESC)
    WHERE pinned_at IS NULL AND section_id IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS chats_kept_activity_idx
    ON chats (user_id, updated_at DESC, id DESC)
    WHERE pinned_at IS NOT NULL OR section_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS chats_kept_activity_idx;

DROP INDEX CONCURRENTLY IF EXISTS chats_plain_created_idx;

DROP INDEX CONCURRENTLY IF EXISTS chats_plain_activity_idx;
