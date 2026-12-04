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
-- files.replace_delete_old: this swap was asked to delete the older library
-- file once no topic holds it any more. It lives on the swap, not on the
-- file: a swap that is abandoned (the new copy deleted) takes the intent
-- with it, and a later replace of the same file starts from no intent.
--
-- All three are catalog-only: nullable without a default, or a constant
-- default (no table rewrite, also not on files).
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS replaces_id uuid REFERENCES user_files(id) ON DELETE SET NULL;
ALTER TABLE files
    ADD COLUMN IF NOT EXISTS pending_replace_of uuid REFERENCES files(id) ON DELETE SET NULL;
ALTER TABLE files
    ADD COLUMN IF NOT EXISTS replace_delete_old boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE files DROP COLUMN IF EXISTS replace_delete_old;
ALTER TABLE files DROP COLUMN IF EXISTS pending_replace_of;
ALTER TABLE user_files DROP COLUMN IF EXISTS replaces_id;
