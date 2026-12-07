-- +goose Up
ALTER TABLE chats
    ADD COLUMN IF NOT EXISTS harness_allowed_tools text[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS harness_steps bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS harness_paused_limit integer;

-- Private continuation data, never included in the client replay state.
ALTER TABLE chat_turns ADD COLUMN IF NOT EXISTS agent_code_resume jsonb,
    ADD COLUMN IF NOT EXISTS agent_step_limit integer;

INSERT INTO site_configs (key, value) VALUES ('agent_chat_allow_chat_approval', 'true')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM site_configs WHERE key = 'agent_chat_allow_chat_approval';
ALTER TABLE chat_turns DROP COLUMN IF EXISTS agent_code_resume, DROP COLUMN IF EXISTS agent_step_limit;
ALTER TABLE chats DROP COLUMN IF EXISTS harness_paused_limit,
    DROP COLUMN IF EXISTS harness_steps, DROP COLUMN IF EXISTS harness_allowed_tools;
