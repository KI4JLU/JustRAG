-- +goose Up
-- Folders of the user file library (the Dateien view). A folder belongs to
-- one user and may sit in another folder of the same user; a library file
-- sits in at most one folder (user_files.folder_id, NULL = the top level).
-- Folders only organise the library: KB copies, quota and dedup ignore them.
--
-- internal/userfiles keeps a folder and its parent, and a file and its
-- folder, under the same owner, and refuses a move that would make a folder
-- its own ancestor. Deleting a folder there moves its files and subfolders
-- to its parent first; the FK actions below only matter for a deleted user
-- (cascade.DeleteUser deletes the folders explicitly too).
CREATE TABLE IF NOT EXISTS user_file_folders (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id     uuid REFERENCES user_file_folders(id) ON DELETE CASCADE,
    name          varchar(255) NOT NULL CHECK (btrim(name) <> ''),
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- One name per level and owner, case-insensitively; the top level has no
-- parent, so it is keyed on the nil uuid.
CREATE UNIQUE INDEX IF NOT EXISTS user_file_folders_owner_parent_name_key
    ON user_file_folders (owner_user_id, COALESCE(parent_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name));

-- ADD COLUMN without a default is a catalog-only change. user_files is not
-- one of the large tables (one row per distinct file of a user), and the
-- partial index holds no row until folders are used.
ALTER TABLE user_files
    ADD COLUMN IF NOT EXISTS folder_id uuid REFERENCES user_file_folders(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS user_files_folder_id_idx ON user_files (folder_id) WHERE folder_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS user_files_folder_id_idx;
ALTER TABLE user_files DROP COLUMN IF EXISTS folder_id;
DROP TABLE IF EXISTS user_file_folders;
