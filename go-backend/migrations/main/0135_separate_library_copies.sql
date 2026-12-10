-- +goose NO TRANSACTION
-- +goose Up

-- Ordinary files share a NULL slot per owner and hash. An explicit copy uses
-- its own id, so deleting either file cannot change the identity of the other.
ALTER TABLE user_files ADD COLUMN IF NOT EXISTS separate_copy_id uuid;

-- Build without blocking uploads. The name is reused on purpose: attaching
-- the index renames it to user_files_owner_sha256_key, and the view created
-- below takes the freed name, so a re-run after the swap skips this build
-- (IF NOT EXISTS matches any relation, a view too). If the build itself is
-- interrupted, drop the INVALID index ordinary_user_file_hashes with
-- DROP INDEX CONCURRENTLY before retrying; after the swap that name is the view.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS ordinary_user_file_hashes
    ON user_files (owner_user_id, sha256, separate_copy_id) NULLS NOT DISTINCT;

-- The atomic swap preserves the name used by older servers and workers.
-- The old constraint protects ordinary inserts until its successor is ready.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'user_files'::regclass
               AND conname = 'user_files_owner_sha256_key' AND cardinality(conkey) = 2) THEN
        ALTER TABLE user_files DROP CONSTRAINT user_files_owner_sha256_key,
            ADD CONSTRAINT user_files_owner_sha256_key UNIQUE USING INDEX ordinary_user_file_hashes;
        -- Ordinary conflict resolution needs exactly one id for each hash.
        -- The view takes the build name freed by attaching the index; a
        -- replay therefore skips the concurrent build as well as the swap.
        CREATE VIEW ordinary_user_file_hashes AS
            SELECT id, owner_user_id, sha256, storage_path FROM user_files WHERE separate_copy_id IS NULL;
    END IF;
END $$;
-- +goose StatementEnd
