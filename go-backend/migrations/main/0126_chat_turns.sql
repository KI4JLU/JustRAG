-- +goose Up
-- Keep the result on the message as well so a copied branch preserves its
-- prompt-history eligibility even if the original chat is deleted.
ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS turn_status text CHECK (turn_status IN ('running', 'finished', 'stopped', 'failed')),
    ADD COLUMN IF NOT EXISTS turn_reason text CHECK (turn_reason IN ('error', 'timeout', 'interrupted'));

CREATE TABLE IF NOT EXISTS chat_turns (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    chat_id uuid NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    question_message_id uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    answer_message_id uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    client_request_id text NOT NULL CHECK (length(client_request_id) BETWEEN 1 AND 128),
    kind text NOT NULL CHECK (kind IN ('rag', 'agent')),
    status text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'finished', 'stopped', 'failed')),
    -- A running turn over the user's concurrency limit waits here; its owner
    -- starts it in admission order. started_at stays the admission time (the
    -- prompt-history cutoff); dequeued_at is the start the deadlines count from.
    queued boolean NOT NULL DEFAULT false,
    dequeued_at timestamptz,
    reason text CHECK (reason IN ('error', 'timeout', 'interrupted')),
    owner_token uuid NOT NULL,
    started_at timestamptz NOT NULL,
    deadline_at timestamptz NOT NULL,
    lease_until timestamptz NOT NULL,
    cancel_requested_at timestamptz,
    finished_at timestamptz,
    post_response_until timestamptz,
    checkpoint_projected_content text,
    checkpoint_cursor bigint NOT NULL DEFAULT 0 CHECK (checkpoint_cursor >= 0),
    completion_revision bigint NOT NULL DEFAULT 0,
    UNIQUE (user_id, client_request_id),
    CHECK ((status = 'failed') = (reason IS NOT NULL)),
    CHECK (status = 'running' OR NOT queued),
    CHECK ((status = 'running' AND finished_at IS NULL AND completion_revision = 0)
        OR (status <> 'running' AND finished_at IS NOT NULL AND completion_revision > 0))
);

CREATE UNIQUE INDEX IF NOT EXISTS chat_turns_running_chat_idx ON chat_turns (chat_id) WHERE status = 'running';
CREATE INDEX IF NOT EXISTS chat_turns_running_user_idx ON chat_turns (user_id) WHERE status = 'running';
CREATE INDEX IF NOT EXISTS chat_turns_queue_idx ON chat_turns (user_id, started_at, id) WHERE status = 'running' AND queued;
CREATE INDEX IF NOT EXISTS chat_turns_expired_idx ON chat_turns (lease_until, id) WHERE status = 'running';
CREATE INDEX IF NOT EXISTS chat_turns_chat_history_idx ON chat_turns (chat_id, started_at DESC, id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS chat_turns_completion_idx ON chat_turns (chat_id, completion_revision) WHERE completion_revision > 0;
CREATE INDEX IF NOT EXISTS chat_turns_question_idx ON chat_turns (question_message_id);
CREATE UNIQUE INDEX IF NOT EXISTS chat_turns_answer_idx ON chat_turns (answer_message_id);

INSERT INTO site_configs (key, value) VALUES
    ('chat_async_turns_enabled', 'false'),
    ('chat_turn_max_concurrent_per_user', '5'),
    ('chat_turn_max_runtime_seconds', '300'),
    ('chat_turn_max_runtime_agent_seconds', '1200')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS chat_turns;

ALTER TABLE messages
    DROP COLUMN IF EXISTS turn_status,
    DROP COLUMN IF EXISTS turn_reason;

DELETE FROM site_configs WHERE key IN (
    'chat_async_turns_enabled',
    'chat_turn_max_concurrent_per_user',
    'chat_turn_max_runtime_seconds',
    'chat_turn_max_runtime_agent_seconds'
);
