-- +goose Up
-- Skills that ship with Atlas (internal/agentplugin/platform) are plugins of
-- the server: platform_key names the one a row belongs to, and the server
-- writes its content at startup. Such a row has no repository, as an uploaded
-- plugin has none.
ALTER TABLE harness_plugins ADD COLUMN IF NOT EXISTS platform_key text;
ALTER TABLE harness_plugins DROP CONSTRAINT IF EXISTS harness_plugins_platform_check;
ALTER TABLE harness_plugins ADD CONSTRAINT harness_plugins_platform_check CHECK (platform_key IS NULL OR repository_url IS NULL);
CREATE UNIQUE INDEX IF NOT EXISTS harness_plugins_platform_key_idx ON harness_plugins(platform_key);

-- +goose Down
DELETE FROM harness_plugins WHERE platform_key IS NOT NULL;
ALTER TABLE harness_plugins DROP CONSTRAINT IF EXISTS harness_plugins_platform_check;
ALTER TABLE harness_plugins DROP COLUMN IF EXISTS platform_key;
