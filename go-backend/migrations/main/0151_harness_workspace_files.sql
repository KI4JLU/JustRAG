-- +goose Up
-- The agent's workspace: a small text file tree per agent chat, mounted at
-- /workspace for its file tools (internal/chat/agentchat_workspace.go). Every
-- directory has a row of its own, so an empty one lasts and the primary key
-- keeps a path from being a file and a directory at once. path is relative to
-- /workspace, without a leading or trailing slash; collation "C" sorts as Go
-- compares and lets a prefix search use the key. size is the content in UTF-8
-- bytes. The quotas (per file, chat and user) are checked by the code under a
-- per-user lock. The table is new, so its constraints check nothing.
CREATE TABLE IF NOT EXISTS harness_workspace_files (
 chat_id uuid NOT NULL REFERENCES chats ON DELETE CASCADE,
 path text COLLATE "C" NOT NULL CHECK (path <> '' AND left(path,1) <> '/' AND right(path,1) <> '/'),
 is_dir boolean NOT NULL DEFAULT false,
 content text NOT NULL DEFAULT '',
 size integer NOT NULL GENERATED ALWAYS AS (octet_length(content)) STORED,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (chat_id, path),
 CHECK (NOT is_dir OR content = '')
);

-- +goose Down
DROP TABLE IF EXISTS harness_workspace_files;
