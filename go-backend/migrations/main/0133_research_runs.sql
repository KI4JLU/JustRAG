-- +goose Up
-- Web research ends as a library source, not a chat (Atlas#314).
--
-- A library file can now come from a research run: origin 'research'. The
-- CHECK is swapped in one transaction; user_files is small next to files, so
-- the re-check of its rows under the ALTER's lock is short.
ALTER TABLE user_files DROP CONSTRAINT IF EXISTS user_files_origin_check;
ALTER TABLE user_files ADD CONSTRAINT user_files_origin_check
    CHECK (origin IN ('upload', 'text', 'url', 'crawl', 'research'));

-- One row per research run. It is the run's identity while it works (the
-- progress stream, the cancel button and the Sources panel after a reload
-- find it by id) and, once done, the metadata of the library file it wrote:
-- goal, mode, language, date and the addresses it cited.
--
--   status       running → complete | cancelled | failed. A run whose worker
--                died stays 'running'; readers treat one older than the job
--                timeout as gone (internal/research/runs.go).
--   user_file_id the report's library file, set when the run completed. It
--                goes with the file (ON DELETE CASCADE): the row is that
--                file's metadata and means nothing without it.
--   replaces_user_file_id
--                the earlier report this run is the new version of ("run
--                again"); SET NULL when that file goes first.
--   kb_id        the topic it was started from. SET NULL with the topic: the
--                library file outlives it, and so does its metadata.
--   legacy_chat_id
--                the research chat the backfill turned into this run's file
--                (internal/research/backfill.go); unique, so a
--                backfill that stopped halfway resumes without duplicates.
--   progress     the latest progress event, for a client that subscribes
--                after the run started.
CREATE TABLE IF NOT EXISTS research_runs (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id               uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kb_id                 uuid REFERENCES knowledge_bases(id) ON DELETE SET NULL,
    goal                  text NOT NULL,
    mode                  varchar(8) NOT NULL DEFAULT 'web'
        CONSTRAINT research_runs_mode_check CHECK (mode IN ('web', 'kb')),
    language              varchar(16) NOT NULL DEFAULT 'en',
    max_steps             int NOT NULL DEFAULT 10,
    status                varchar(10) NOT NULL DEFAULT 'running'
        CONSTRAINT research_runs_status_check CHECK (status IN ('running', 'complete', 'cancelled', 'failed')),
    error                 text,
    progress              jsonb,
    source_urls           jsonb NOT NULL DEFAULT '[]'::jsonb,
    user_file_id          uuid REFERENCES user_files(id) ON DELETE CASCADE,
    replaces_user_file_id uuid REFERENCES user_files(id) ON DELETE SET NULL,
    legacy_chat_id        uuid,
    created_at            timestamptz NOT NULL DEFAULT now(),
    finished_at           timestamptz
);

-- The Sources panel lists the caller's running runs of one topic.
CREATE INDEX IF NOT EXISTS research_runs_running_idx
    ON research_runs (user_id, kb_id) WHERE status = 'running';
-- The library reads a research file's metadata by file id.
CREATE INDEX IF NOT EXISTS research_runs_user_file_idx
    ON research_runs (user_file_id) WHERE user_file_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS research_runs_replaces_idx
    ON research_runs (replaces_user_file_id) WHERE replaces_user_file_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS research_runs_legacy_chat_key
    ON research_runs (legacy_chat_id) WHERE legacy_chat_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS research_runs_kb_idx
    ON research_runs (kb_id) WHERE kb_id IS NOT NULL;

-- +goose Down
-- The reports stay as plain text files: their research metadata (goal,
-- mode, cited addresses, versions run again) goes with research_runs.
DROP TABLE IF EXISTS research_runs;
ALTER TABLE user_files DROP CONSTRAINT IF EXISTS user_files_origin_check;
UPDATE user_files SET origin = 'text' WHERE origin = 'research';
ALTER TABLE user_files ADD CONSTRAINT user_files_origin_check
    CHECK (origin IN ('upload', 'text', 'url', 'crawl'));
