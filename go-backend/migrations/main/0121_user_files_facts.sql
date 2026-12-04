-- +goose Up
-- Cheap facts per library file (Atlas#244), recorded when the file is
-- parsed, so a listing can say how large a file is without parsing it again:
-- token_count (cl100k estimate of the parsed text), page_count (paginated
-- formats only) and summary (a short fast-tier summary, written in the
-- background after a topic ingest parsed the file). NULL = not known yet;
-- the next parse fills what is missing, there is no bulk backfill.
--
-- Catalog-only: three nullable columns without a default.
ALTER TABLE user_files ADD COLUMN IF NOT EXISTS token_count integer;
ALTER TABLE user_files ADD COLUMN IF NOT EXISTS page_count integer;
ALTER TABLE user_files ADD COLUMN IF NOT EXISTS summary text;

-- +goose Down
ALTER TABLE user_files DROP COLUMN IF EXISTS summary;
ALTER TABLE user_files DROP COLUMN IF EXISTS page_count;
ALTER TABLE user_files DROP COLUMN IF EXISTS token_count;
