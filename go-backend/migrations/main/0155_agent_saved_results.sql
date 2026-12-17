-- +goose Up
-- The full text of agent tool results that were shortened for the model
-- (internal/agentresults). The text is a file in the object storage under
-- storage_key; only this small row is in the database. name is the file's name
-- under /results in its chat; a branch copies the rows and shares the files.
-- chat_id NULL marks a row whose file is to be deleted: the chat is gone, the
-- result expired or a limit was reached. ON DELETE SET NULL is therefore on
-- purpose, so that no way of deleting a chat can leave a file behind.
-- stored is false until the file is written. revision is the plugin commit of a
-- plugin sub-agent: another revision may have other tools. The table is new, so its
-- constraints check nothing.
CREATE TABLE IF NOT EXISTS harness_saved_results (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 chat_id uuid REFERENCES chats ON DELETE SET NULL,
 name text NOT NULL,
 storage_key text NOT NULL,
 actor text NOT NULL,
 revision text NOT NULL DEFAULT '',
 tool text NOT NULL,
 kb_id uuid,
 url text NOT NULL DEFAULT '',
 title text NOT NULL DEFAULT '',
 size integer NOT NULL,
 original_size bigint NOT NULL,
 stored boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS harness_saved_results_chat_idx ON harness_saved_results(chat_id, created_at);
CREATE INDEX IF NOT EXISTS harness_saved_results_key_idx ON harness_saved_results(storage_key);
CREATE INDEX IF NOT EXISTS harness_saved_results_purge_idx ON harness_saved_results(id) WHERE chat_id IS NULL;

-- +goose Down
DROP TABLE IF EXISTS harness_saved_results;
