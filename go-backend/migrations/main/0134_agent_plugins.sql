-- +goose Up
CREATE TABLE IF NOT EXISTS harness_plugins (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text NOT NULL,
 repository_url text NOT NULL, branch text NOT NULL, enabled boolean NOT NULL DEFAULT false,
 available_to text NOT NULL DEFAULT 'all' CHECK (available_to IN ('all','admins')),
 newest_commit text, live_commit text, UNIQUE(repository_url,branch)
);
CREATE TABLE IF NOT EXISTS harness_plugin_snapshots (
 plugin_id uuid NOT NULL REFERENCES harness_plugins ON DELETE CASCADE,
 commit text NOT NULL, content jsonb NOT NULL, fetched_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(plugin_id,commit)
);
CREATE TABLE IF NOT EXISTS harness_plugin_connectors (
 plugin_id uuid NOT NULL REFERENCES harness_plugins ON DELETE CASCADE,
 name text NOT NULL, url text NOT NULL, enabled boolean NOT NULL DEFAULT false,
 policy text NOT NULL DEFAULT 'always_ask' CHECK(policy IN ('always_ask','always_allow')),
 definition_id uuid NOT NULL DEFAULT gen_random_uuid(),
 secret text NOT NULL DEFAULT '' CHECK(secret='' OR secret LIKE 'enc:%'),
 PRIMARY KEY(plugin_id,name,url)
);
CREATE TABLE IF NOT EXISTS harness_plugin_preferences (
 user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
 plugin_id uuid NOT NULL REFERENCES harness_plugins ON DELETE CASCADE, enabled boolean NOT NULL,
 PRIMARY KEY(user_id,plugin_id)
);
CREATE TABLE IF NOT EXISTS harness_plugin_steps (
 chat_id uuid NOT NULL REFERENCES chats ON DELETE CASCADE, actor text NOT NULL, steps integer NOT NULL,
 PRIMARY KEY(chat_id,actor)
);
CREATE TABLE IF NOT EXISTS harness_plugin_events (
 chat_id uuid NOT NULL REFERENCES chats ON DELETE CASCADE, id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 ts timestamptz NOT NULL DEFAULT clock_timestamp(), actor text NOT NULL, kind text NOT NULL, details jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS harness_plugin_events_chat_idx ON harness_plugin_events(chat_id,ts,id);
INSERT INTO site_configs(key,value) VALUES ('agent_plugin_allowed_sources','[]') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM site_configs WHERE key='agent_plugin_allowed_sources';
DROP TABLE IF EXISTS harness_plugin_events,harness_plugin_steps,harness_plugin_preferences,harness_plugin_connectors,harness_plugin_snapshots,harness_plugins;
