-- +goose Up
-- The maximum runtime of an agent turn is only a safety net now: a silent
-- model, a hung tool and an agent going round in circles end much earlier
-- (internal/adkbridge/deadline.go, internal/chat/agentchat_progress.go). Long
-- research gets an hour. A value an admin set stays.
UPDATE site_configs SET value = '3600' WHERE key = 'chat_turn_max_runtime_agent_seconds' AND value = '1200';

-- +goose Down
UPDATE site_configs SET value = '1200' WHERE key = 'chat_turn_max_runtime_agent_seconds' AND value = '3600';
