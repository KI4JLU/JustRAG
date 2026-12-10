-- +goose Up
ALTER TABLE chat_turns ADD COLUMN IF NOT EXISTS agent_state jsonb;
ALTER TABLE agent_runs
    ADD COLUMN IF NOT EXISTS chat_turn_id uuid REFERENCES chat_turns(id) ON DELETE CASCADE,
    ADD COLUMN IF NOT EXISTS parent_run_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS agent_runs_chat_turn_idx ON agent_runs (chat_turn_id) WHERE chat_turn_id IS NOT NULL;

-- Failures, cancellation and lease recovery all transition the linked run
-- with the turn. Successful completes and pauses are written by the adapter.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION settle_async_agent_run() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE agent_runs
       SET status = CASE WHEN NEW.status = 'stopped' THEN 'cancelled' ELSE 'failed' END,
           error = NEW.reason, updated_at = clock_timestamp()
     WHERE chat_turn_id = NEW.id AND status = 'running';
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS settle_async_agent_run ON chat_turns;
CREATE TRIGGER settle_async_agent_run AFTER UPDATE OF status ON chat_turns
FOR EACH ROW WHEN (OLD.status = 'running' AND NEW.status IN ('stopped', 'failed'))
EXECUTE FUNCTION settle_async_agent_run();

-- +goose Down
DROP TRIGGER IF EXISTS settle_async_agent_run ON chat_turns;
DROP FUNCTION IF EXISTS settle_async_agent_run();
DROP INDEX IF EXISTS agent_runs_chat_turn_idx;
ALTER TABLE agent_runs DROP COLUMN IF EXISTS parent_run_id, DROP COLUMN IF EXISTS chat_turn_id;
ALTER TABLE chat_turns DROP COLUMN IF EXISTS agent_state;
