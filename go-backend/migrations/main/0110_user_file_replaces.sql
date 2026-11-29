-- +goose Up
-- Replacing a library file with a newer version (Atlas#242). Library files
-- are immutable sets of bytes, so a replace relinks topics instead of
-- overwriting: a diff between versions stays possible.
--
-- user_files.replaces_id: "this file replaces that one", a link between two
-- files of one owner (internal/userfiles keeps both under that owner). Read
-- by the library list ("newer version available"). Deleting the older file
-- clears it.
--
-- files.pending_replace_of: on a topic's new copy, the old copy it takes the
-- place of. The old copy stays searchable until the new one is indexed; the
-- worker then deletes it and clears this (internal/files SwapFinalizer). A
-- new copy whose ingest fails keeps the old one.
--
-- user_files.delete_after_replace: the user asked to delete the older file
-- once no topic uses it any more; the finalizer deletes it then.
--
-- All three are catalog-only: nullable without a default, or a constant
-- default (no table rewrite, also not on files).
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS replaces_id uuid REFERENCES user_files(id) ON DELETE SET NULL;
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS delete_after_replace boolean NOT NULL DEFAULT false;
ALTER TABLE files
    ADD COLUMN IF NOT EXISTS pending_replace_of uuid REFERENCES files(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE files DROP COLUMN IF EXISTS pending_replace_of;
ALTER TABLE user_files DROP COLUMN IF EXISTS delete_after_replace;
ALTER TABLE user_files DROP COLUMN IF EXISTS replaces_id;
