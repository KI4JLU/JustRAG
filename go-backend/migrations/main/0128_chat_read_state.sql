-- +goose Up
-- The highest completed turn revision the chat owner has seen on any device.
CREATE TABLE IF NOT EXISTS chat_read_state (
    chat_id uuid NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    read_revision bigint NOT NULL CHECK (read_revision >= 0),
    PRIMARY KEY (chat_id, user_id)
);
-- Count manual flag changes so both setting and clearing it advance history ordering.
ALTER TABLE chat_read_state
    ADD COLUMN IF NOT EXISTS manual_unread boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS manual_unread_revision bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS chat_read_state_user_idx ON chat_read_state (user_id);

-- +goose Down
DROP INDEX IF EXISTS chat_read_state_user_idx;
DROP TABLE IF EXISTS chat_read_state;
