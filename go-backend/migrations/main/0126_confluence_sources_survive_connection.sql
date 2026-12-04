-- +goose Up
-- A Confluence source must outlive its connection. Until now
-- confluence_sources.connection_id was NOT NULL ... ON DELETE CASCADE, so
-- removing the owner's Confluence connection (profile -> "Remove
-- connection"), or deleting the user, deleted every source of that connection
-- and, through files.confluence_source_id, every page file in every KB.
--
-- Now the connection is only the credential a source syncs with:
--   * connection_id becomes nullable and the FK ON DELETE SET NULL; a source
--     without a connection keeps its files and reports a problem instead
--     (internal/confluence: sources list `issue`, sync error class).
--   * owner_user_id remembers whose credential the source belongs to, so a
--     new connection of that user re-attaches the orphaned sources
--     (ReattachOrphanedConfluenceSources). SET NULL on user deletion: the
--     sources stay, nobody can re-attach them.
--
-- confluence_sources is small (hundreds of rows); plain statements are fine.
ALTER TABLE confluence_sources
    ADD COLUMN IF NOT EXISTS owner_user_id uuid;

UPDATE confluence_sources s
   SET owner_user_id = c.user_id
  FROM confluence_connections c
 WHERE c.id = s.connection_id
   AND s.owner_user_id IS NULL;

ALTER TABLE confluence_sources
    ALTER COLUMN connection_id DROP NOT NULL;

ALTER TABLE confluence_sources
    DROP CONSTRAINT IF EXISTS confluence_sources_connection_id_confluence_connections_id_fk;
ALTER TABLE confluence_sources
    ADD CONSTRAINT confluence_sources_connection_id_confluence_connections_id_fk
        FOREIGN KEY (connection_id) REFERENCES confluence_connections (id) ON DELETE SET NULL;

ALTER TABLE confluence_sources
    DROP CONSTRAINT IF EXISTS confluence_sources_owner_user_id_users_id_fk;
ALTER TABLE confluence_sources
    ADD CONSTRAINT confluence_sources_owner_user_id_users_id_fk
        FOREIGN KEY (owner_user_id) REFERENCES users (id) ON DELETE SET NULL;

-- Orphans of one user, looked up when that user creates a connection.
CREATE INDEX IF NOT EXISTS confluence_sources_orphans_idx
    ON confluence_sources (owner_user_id)
 WHERE connection_id IS NULL;

-- +goose Down
DROP INDEX IF EXISTS confluence_sources_orphans_idx;
ALTER TABLE confluence_sources
    DROP CONSTRAINT IF EXISTS confluence_sources_owner_user_id_users_id_fk;
-- Not restored: the NOT NULL + ON DELETE CASCADE of connection_id. Sources
-- that lost their connection after this migration have no row to point at, so
-- the old constraints cannot be put back without deleting them.
ALTER TABLE confluence_sources
    DROP COLUMN IF EXISTS owner_user_id;
