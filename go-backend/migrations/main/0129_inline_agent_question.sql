-- +goose Up
ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS question_message_id uuid REFERENCES messages(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS agent_runs_question_message_idx
    ON agent_runs (question_message_id) WHERE question_message_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS agent_runs_question_message_idx;
ALTER TABLE agent_runs DROP COLUMN IF EXISTS question_message_id;
