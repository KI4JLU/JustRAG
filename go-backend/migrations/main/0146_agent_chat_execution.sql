-- +goose Up
ALTER TABLE chats
    ADD COLUMN IF NOT EXISTS harness_allowed_tools text[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS harness_steps bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS harness_paused_limit integer;

-- Private continuation data, never included in the client replay state.
ALTER TABLE chat_turns ADD COLUMN IF NOT EXISTS agent_code_resume jsonb,
    ADD COLUMN IF NOT EXISTS agent_step_limit integer;

-- Expiry releases the checkpoint when it marks the run abandoned. Using
-- the committed status keeps files safe if a valid claim spans expires_at.
-- Claiming completes the parent and starts the child in one transaction.
CREATE INDEX IF NOT EXISTS agent_runs_live_code_owner_idx ON agent_runs (user_id)
    WHERE status='interrupted' OR (status='running' AND parent_run_id IS NOT NULL);

CREATE OR REPLACE VIEW agent_pending_code_outputs AS
SELECT live.user_id, output.id AS user_file_id
FROM (
    SELECT user_id, id AS checkpoint_run FROM agent_runs
    WHERE status='interrupted'
    UNION ALL
    SELECT user_id, parent_run_id FROM agent_runs
    WHERE status='running' AND parent_run_id IS NOT NULL
) live
JOIN agent_runs checkpoint ON checkpoint.id=live.checkpoint_run
JOIN chat_turns t ON t.id=checkpoint.chat_turn_id
CROSS JOIN LATERAL jsonb_to_recordset(NULLIF(t.agent_code_resume->'Outputs','null'::jsonb)) AS output(id uuid);

INSERT INTO site_configs (key, value) VALUES ('agent_chat_allow_chat_approval', 'true')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DROP VIEW IF EXISTS agent_pending_code_outputs;
DROP INDEX IF EXISTS agent_runs_live_code_owner_idx;
DELETE FROM site_configs WHERE key = 'agent_chat_allow_chat_approval';
ALTER TABLE chat_turns DROP COLUMN IF EXISTS agent_code_resume, DROP COLUMN IF EXISTS agent_step_limit;
ALTER TABLE chats DROP COLUMN IF EXISTS harness_paused_limit,
    DROP COLUMN IF EXISTS harness_steps, DROP COLUMN IF EXISTS harness_allowed_tools;
