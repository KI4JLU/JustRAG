-- +goose Up
-- How the owner left a chat on screen (its side panel and details card), so
-- going back to the chat shows it as it was. A small JSON object written by
-- PUT /api/chats/{id}/view-state and validated there; NULL is a chat never
-- arranged, shown closed. Adding a nullable column without a default is a
-- metadata-only change, so no rewrite of chats.
ALTER TABLE chats ADD COLUMN IF NOT EXISTS view_state jsonb;
