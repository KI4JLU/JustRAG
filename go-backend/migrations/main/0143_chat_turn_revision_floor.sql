-- +goose Up
-- Retrying a failed answer removes its turn. The chat keeps that turn's
-- completion revision here, so that the next one is still higher: open tabs and
-- the read state compare revisions. Catalog-only.
ALTER TABLE chats ADD COLUMN IF NOT EXISTS turn_revision_floor bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE chats DROP COLUMN IF EXISTS turn_revision_floor;
