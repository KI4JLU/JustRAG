-- +goose Up
-- Web sources: a crawl (web_crawls, 0123) and, from now on, every single
-- page a topic fetched (a web search result, an added URL) is one web
-- source, synced like an RSS feed: re-fetched on demand or on a schedule
-- inside the night window (internal/syncsched), a changed page replacing
-- its copy. kind tells a crawl's pages from one page.
--
-- web_crawls is small (one row per crawl), so plain ADD COLUMNs with
-- defaults and a plain index are fine here.
ALTER TABLE web_crawls
    ADD COLUMN IF NOT EXISTS kind varchar(8) NOT NULL DEFAULT 'crawl'
        CONSTRAINT web_crawls_kind_check CHECK (kind IN ('crawl', 'page')),
    ADD COLUMN IF NOT EXISTS sync_schedule varchar(10) NOT NULL DEFAULT 'manual'
        CONSTRAINT web_crawls_sync_schedule_check CHECK (sync_schedule IN ('manual', 'daily', 'weekly')),
    ADD COLUMN IF NOT EXISTS status varchar(10) NOT NULL DEFAULT 'active'
        CONSTRAINT web_crawls_status_check CHECK (status IN ('active', 'paused', 'syncing', 'error')),
    ADD COLUMN IF NOT EXISTS last_synced_at timestamptz,
    ADD COLUMN IF NOT EXISTS next_sync_at timestamptz,
    ADD COLUMN IF NOT EXISTS sync_started_at timestamptz;

CREATE INDEX IF NOT EXISTS web_crawls_due_idx ON web_crawls (next_sync_at) WHERE sync_schedule <> 'manual';

-- +goose Down
DROP INDEX IF EXISTS web_crawls_due_idx;
ALTER TABLE web_crawls
    DROP COLUMN IF EXISTS sync_started_at,
    DROP COLUMN IF EXISTS next_sync_at,
    DROP COLUMN IF EXISTS last_synced_at,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS sync_schedule,
    DROP COLUMN IF EXISTS kind;
