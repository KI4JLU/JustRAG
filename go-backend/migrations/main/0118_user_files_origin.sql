-- +goose NO TRANSACTION
-- +goose Up
-- Where a library file came from: 'upload' (an upload, a chat attachment, an
-- Open WebUI file), 'text' (a pasted text source), 'url' or 'crawl' (a
-- fetched or crawled web page). Set once when the row is created; a later
-- dedup hit keeps the first origin. The library's „Web" filter reads it: a
-- fetched page is stored as Markdown, so its name and type cannot tell it
-- from an uploaded .md, and its topic copies (files.origin) may all be gone.
--
-- No transaction: the ALTER (catalog-only with a constant default; its
-- CHECK reads user_files, small next to files) commits before the backfill,
-- so the backfill's read of files holds only row locks on user_files.
ALTER TABLE user_files ADD COLUMN IF NOT EXISTS origin varchar(10) NOT NULL DEFAULT 'upload'
    CONSTRAINT user_files_origin_check CHECK (origin IN ('upload', 'text', 'url', 'crawl'));

-- Backfill from the topic copies: the oldest copy names the file's origin
-- when a text, url or crawl import made it. A file whose oldest copy is an
-- upload, or without copies (a page no topic holds any more), stays
-- 'upload'. Idempotent.
UPDATE user_files uf
SET origin = c.origin
FROM (
    SELECT DISTINCT ON (user_file_id) user_file_id, origin
    FROM files
    WHERE user_file_id IS NOT NULL
    ORDER BY user_file_id, created_at, id
) c
WHERE uf.id = c.user_file_id AND uf.origin = 'upload' AND c.origin IN ('text', 'url', 'crawl');

-- +goose Down
ALTER TABLE user_files DROP COLUMN IF EXISTS origin;
