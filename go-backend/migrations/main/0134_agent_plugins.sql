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

ALTER TABLE harness_plugins
 ADD COLUMN IF NOT EXISTS credential text NOT NULL DEFAULT '' CHECK(credential='' OR credential LIKE 'enc:%'),
 ADD COLUMN IF NOT EXISTS webhook_secret text NOT NULL DEFAULT '' CHECK(webhook_secret='' OR webhook_secret LIKE 'enc:%'),
 ADD COLUMN IF NOT EXISTS webhook_version uuid NOT NULL DEFAULT gen_random_uuid(),
 ADD COLUMN IF NOT EXISTS sync_schedule text NOT NULL DEFAULT 'manual' CHECK(sync_schedule IN ('manual','nightly')),
 ADD COLUMN IF NOT EXISTS next_sync_at timestamptz,
 ADD COLUMN IF NOT EXISTS auto_activate boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS last_sync_at timestamptz,
 ADD COLUMN IF NOT EXISTS last_sync_trigger text,
 ADD COLUMN IF NOT EXISTS last_sync_status text,
 ADD COLUMN IF NOT EXISTS last_sync_error text;
CREATE INDEX IF NOT EXISTS harness_plugins_nightly_idx ON harness_plugins(next_sync_at) WHERE sync_schedule='nightly';
ALTER TABLE harness_plugin_snapshots ADD COLUMN IF NOT EXISTS repository_url text,
 ADD COLUMN IF NOT EXISTS validation_error text;
UPDATE harness_plugin_snapshots s SET repository_url=p.repository_url FROM harness_plugins p
 WHERE p.id=s.plugin_id AND s.repository_url IS NULL;

-- +goose Down
DELETE FROM site_configs WHERE key='agent_plugin_allowed_sources';
DROP TABLE IF EXISTS harness_plugin_events,harness_plugin_steps,harness_plugin_preferences,harness_plugin_connectors,harness_plugin_snapshots,harness_plugins;
