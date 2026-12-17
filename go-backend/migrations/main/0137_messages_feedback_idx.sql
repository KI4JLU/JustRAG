-- +goose NO TRANSACTION
-- +goose Up
-- Two partial indexes for the group feedback of 0136 (internal/kbfeedback):
--   messages_feedback_chat_idx: the feedback view lists the rated answers of
--     a topic's chats. Without it, it reads every message of every chat of
--     the topic; rated answers are a small fraction.
--   messages_feedback_resolution_idx: deleting a kb_feedback_resolutions row
--     (a topic delete) sets messages.feedback_resolution_id NULL through the
--     foreign key; without an index each delete scans messages.
--
-- messages is large, so the build is CONCURRENTLY and the file opts out of
-- goose's transaction. Idempotent (IF NOT EXISTS), except that a failed
-- CONCURRENTLY build leaves an INVALID index that IF NOT EXISTS then skips.
-- Find and drop it before the re-run:
--   SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
--   WHERE NOT i.indisvalid;
--   DROP INDEX CONCURRENTLY messages_feedback_chat_idx;   -- or the other one
-- Run a single cmd/migrate instance for it, as for 0084 and 0085.

CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_feedback_chat_idx
    ON messages (chat_id, feedback_updated_at) WHERE feedback IS NOT NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_feedback_resolution_idx
    ON messages (feedback_resolution_id) WHERE feedback_resolution_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_feedback_resolution_idx;
DROP INDEX CONCURRENTLY IF EXISTS messages_feedback_chat_idx;
