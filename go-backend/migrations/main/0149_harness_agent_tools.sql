-- +goose Up
-- Per-tool permission levels and web tool options of a built-in agent.
-- tool_levels maps a tool name to allow | ask_chat | ask | block; a tool
-- without an entry keeps its code default. web_options holds the caps,
-- domain lists and location of web_search and web_fetch; missing keys keep
-- their code defaults. The server validates both on save.
ALTER TABLE harness_agent_settings
    ADD COLUMN IF NOT EXISTS tool_levels jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS web_options jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
ALTER TABLE harness_agent_settings DROP COLUMN IF EXISTS web_options, DROP COLUMN IF EXISTS tool_levels;
