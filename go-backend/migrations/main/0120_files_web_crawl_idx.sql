-- +goose NO TRANSACTION
-- +goose Up
-- files.web_crawl_id (migration 0119) gets an index: the library lists a
-- crawl's pages by it, and deleting a crawl (with its topic) sets it NULL in
-- the copies that point at it. Partial, as only crawled copies carry one.
--
-- files is large (migrations/README.md), so the build is CONCURRENTLY and
-- the file opts out of goose's transaction. Idempotent (IF NOT EXISTS),
-- except that a failed CONCURRENTLY build leaves an INVALID index that
-- IF NOT EXISTS then skips. Find and drop it before the re-run:
--   SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
--   WHERE NOT i.indisvalid;
--   DROP INDEX CONCURRENTLY files_web_crawl_id_idx;
-- Run a single cmd/migrate instance for it, as for 0112.

CREATE INDEX CONCURRENTLY IF NOT EXISTS files_web_crawl_id_idx
    ON files (web_crawl_id) WHERE web_crawl_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS files_web_crawl_id_idx;
