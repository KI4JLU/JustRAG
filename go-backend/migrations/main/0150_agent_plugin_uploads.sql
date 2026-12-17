-- +goose Up
-- An admin can upload a skill or plugin as a zip instead of naming a Git
-- repository. Such a plugin has no source: repository_url and branch stay NULL
-- (UNIQUE(repository_url,branch) ignores NULLs), its revisions are keyed by the
-- SHA-256 of their content, and the Git-only settings (credential, webhook,
-- nightly sync, auto-activation) keep their defaults. internal/chat reads a
-- NULL repository_url as "uploaded" and skips the source allowlist for it.
ALTER TABLE harness_plugins ALTER COLUMN repository_url DROP NOT NULL, ALTER COLUMN branch DROP NOT NULL;
ALTER TABLE harness_plugins DROP CONSTRAINT IF EXISTS harness_plugins_upload_check;
ALTER TABLE harness_plugins ADD CONSTRAINT harness_plugins_upload_check CHECK (
 (repository_url IS NULL) = (branch IS NULL)
 AND (repository_url IS NOT NULL OR (credential='' AND webhook_secret='' AND sync_schedule='manual' AND NOT auto_activate)));

-- +goose Down
DELETE FROM harness_plugins WHERE repository_url IS NULL;
ALTER TABLE harness_plugins DROP CONSTRAINT IF EXISTS harness_plugins_upload_check;
ALTER TABLE harness_plugins ALTER COLUMN repository_url SET NOT NULL, ALTER COLUMN branch SET NOT NULL;
