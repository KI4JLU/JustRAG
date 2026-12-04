-- +goose Up
-- Prompt-injection screening once per library file (Atlas#246). Topic ingest
-- screened only a file's topic copy (files.injection_flag, migration 0072);
-- chat attachments and library chats read full text that was never
-- screened. The verdict now lives with the library file, written once when
-- the file is first parsed, and every path that reads the file reads it:
-- topic ingest of a library copy, chat attachments, library chat, the
-- publish screen. Same three states as on files:
--
--   injection_detail IS NULL           never screened
--   {"screened_at": …}                 screened, clean
--   {"rule", "position", "snippet", "screened_at"}   flagged (injection_flag)
--
-- Catalog-only: a constant default and a nullable column, no table rewrite.
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS injection_flag boolean NOT NULL DEFAULT false;
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS injection_detail jsonb;

-- +goose Down
ALTER TABLE user_files DROP COLUMN IF EXISTS injection_detail;
ALTER TABLE user_files DROP COLUMN IF EXISTS injection_flag;
