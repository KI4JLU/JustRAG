-- +goose Up
-- "B replaces A" between two library files of one user (Atlas#242): a link,
-- not a merge — both stay immutable sets of bytes, so a diff between versions
-- stays possible and old citations keep pointing at the bytes they quoted.
-- Set by POST /api/library/files/{id}/replace (internal/files), read by the
-- library list ("newer version available") and, later, by agents looking for
-- the version before. internal/userfiles keeps both files under one owner.
-- Deleting the older file clears the link.
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS replaces_id uuid REFERENCES user_files(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE user_files DROP COLUMN IF EXISTS replaces_id;
