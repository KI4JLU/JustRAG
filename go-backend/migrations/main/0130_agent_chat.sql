-- +goose Up
-- agent_id is the UUID foreign key of the legacy agent editor (0061).
-- Harness definitions have independent, stable text identifiers.
ALTER TABLE chats ADD COLUMN IF NOT EXISTS harness_agent_id text;

INSERT INTO site_configs (key, value) VALUES ('agent_chat_enabled', 'false')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM site_configs WHERE key = 'agent_chat_enabled';
ALTER TABLE chats DROP COLUMN IF EXISTS harness_agent_id;
