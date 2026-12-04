-- +goose Up
-- Synced sources in the library (RSS feeds, Confluence spaces, git
-- repositories, crawls): each is one library entry a user can put in a folder.
--
-- One row per crawl a topic ran (POST /api/kb/{id}/add-sources with
-- "crawl": {"startUrl"}), and the crawl each page copy came from. The
-- library lists a crawl like the sources list shows a feed: one entry that
-- holds its pages. Pages crawled before this migration have no crawl.
--
-- A new table and a nullable column without a default (as 0117 added
-- files.pending_replace_of); its index is 0124, built concurrently.
CREATE TABLE IF NOT EXISTS web_crawls (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kb_id uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    start_url text NOT NULL,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS web_crawls_kb_id_idx ON web_crawls (kb_id);

ALTER TABLE files ADD COLUMN IF NOT EXISTS web_crawl_id uuid REFERENCES web_crawls(id) ON DELETE SET NULL;

-- The folder a user put a synced source in (an RSS feed, a Confluence space,
-- a git repository, a crawl). Those live in their topics, not in
-- user_files, so the library keeps only where each one sits, per user:
-- source_key names it (internal/userfiles/sources.go). No row = the top
-- level. Deleting a folder moves its sources up (DeleteFolder); the cascade
-- is the backstop.
CREATE TABLE IF NOT EXISTS user_source_folders (
    owner_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind varchar(16) NOT NULL CONSTRAINT user_source_folders_kind_check CHECK (kind IN ('rss', 'confluence', 'git', 'crawl')),
    source_key text NOT NULL,
    folder_id uuid NOT NULL REFERENCES user_file_folders(id) ON DELETE CASCADE,
    PRIMARY KEY (owner_user_id, kind, source_key)
);
CREATE INDEX IF NOT EXISTS user_source_folders_folder_idx ON user_source_folders (folder_id);

-- +goose Down
DROP TABLE IF EXISTS user_source_folders;
ALTER TABLE files DROP COLUMN IF EXISTS web_crawl_id;
DROP TABLE IF EXISTS web_crawls;
