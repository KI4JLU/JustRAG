-- +goose Up
-- Old citations after a replace (Atlas#242). A replace removes a topic's old
-- copy once the new one is indexed (migration 0110), but answers given
-- before keep citing the old copy's id. This table remembers, per removed
-- copy, which copy took its place, so such a citation still opens:
--
-- - the old version itself, while the older library file still exists
--   (the replace did not ask to delete it): its blob is the copy's blob;
-- - otherwise the copy that took its place (following later replaces), with
--   a notice that the cited version is gone.
--
-- old_file_id has no FK: the copy it names is deleted by design. Nor has
-- new_file_id: the newer copy can itself be replaced or removed. When it is
-- replaced, every record naming it is forwarded to its successor, so a
-- record always names the latest copy (internal/files recordReplacementSQL);
-- a removed one leaves the citation without a current copy.
-- old_user_file_id goes NULL once the older library file is deleted, which
-- is what ends the old version's availability. old_name / old_mime are the
-- copy's own name and type, for serving it.
CREATE TABLE IF NOT EXISTS file_replacements (
    old_file_id      uuid PRIMARY KEY,
    kb_id            uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    new_file_id      uuid NOT NULL,
    old_user_file_id uuid REFERENCES user_files(id) ON DELETE SET NULL,
    old_name         text NOT NULL,
    old_mime         text NOT NULL DEFAULT '',
    replaced_at      timestamptz NOT NULL DEFAULT now()
);

-- The KB delete paths delete by kb_id (internal/cascade); the old user
-- file's ON DELETE SET NULL needs its own index to not scan the table.
CREATE INDEX IF NOT EXISTS file_replacements_kb_id_idx ON file_replacements (kb_id);
CREATE INDEX IF NOT EXISTS file_replacements_old_user_file_idx ON file_replacements (old_user_file_id)
    WHERE old_user_file_id IS NOT NULL;

-- files.pending_replace_of (migration 0110) gets its index here: marking a
-- swap checks that no other copy is pending to take the same copy's place
-- (one successor per copy), and deleting a file sets the column NULL in
-- copies pointing at it (its ON DELETE SET NULL); without the index both
-- scan files. Partial, as almost no copy has a swap pending. Built in the
-- migration's transaction, not CONCURRENTLY: the column is new and NULL in
-- nearly every row, so the build is one pass over files under a SHARE lock
-- (writes to files wait for it), as for chats_section_id_idx (0105). The two
-- foreign keys above briefly lock knowledge_bases and user_files the same
-- way (SHARE ROW EXCLUSIVE) while they are created.
CREATE INDEX IF NOT EXISTS files_pending_replace_of_idx ON files (pending_replace_of)
    WHERE pending_replace_of IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS files_pending_replace_of_idx;
DROP TABLE IF EXISTS file_replacements;
