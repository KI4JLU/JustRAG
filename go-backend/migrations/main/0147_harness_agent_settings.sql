-- +goose Up
CREATE TABLE IF NOT EXISTS harness_agent_settings (
    agent_id text PRIMARY KEY,
    display_name text NOT NULL CHECK (char_length(btrim(display_name)) BETWEEN 1 AND 100),
    description text NOT NULL CHECK (char_length(description) <= 1000),
    max_steps integer CHECK (max_steps BETWEEN 1 AND 1000),
    availability text NOT NULL CHECK (availability IN ('all', 'admins', 'off'))
);

-- +goose Down
DROP TABLE IF EXISTS harness_agent_settings;
