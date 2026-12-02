-- +goose NO TRANSACTION
-- +goose Up
-- What a broadcast said, kept with its record: the admin's list of past
-- announcements (GET /api/admin/announcements) reads it. The per-recipient
-- rows in `notifications` carry the same type and data but are deleted after
-- 90 days; notification_broadcasts is never pruned, so the history lives here.
-- `recipients` is how many users the fan-out reached (users with delivery
-- `off` for the type get no row); NULL where it is not known.
--
-- NO TRANSACTION: `notifications` is large, so its index is built
-- CONCURRENTLY, which cannot run inside goose's wrapper; and the backfill must
-- not hold the ALTER's lock on notification_broadcasts (that would block every
-- new broadcast while it runs). Every statement is idempotent, so a run that
-- fails half way is simply re-run — except that a failed CONCURRENTLY build
-- leaves an INVALID index which IF NOT EXISTS then skips: find it with
--   SELECT c.relname FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
--   WHERE NOT i.indisvalid;
-- and DROP INDEX CONCURRENTLY it before the re-run. Run a single cmd/migrate
-- instance (see 0084 for why two deadlock on a CONCURRENTLY build).
ALTER TABLE notification_broadcasts
    ADD COLUMN IF NOT EXISTS type         text,
    ADD COLUMN IF NOT EXISTS data         jsonb,
    ADD COLUMN IF NOT EXISTS recipients   integer,
    -- The admin withdrew it: its entries are out of every feed (kept in
    -- notifications_withdrawn) until it is published again.
    ADD COLUMN IF NOT EXISTS withdrawn_at timestamptz,
    -- The admin deleted it: its entries are gone and the history hides it.
    -- The record stays so its key (a release's version) is not broadcast again.
    ADD COLUMN IF NOT EXISTS deleted_at   timestamptz;

-- A withdrawn broadcast's entries, as they were (id, read state), so
-- publishing it again puts them back unchanged. Only broadcasts land here,
-- which carry no topic, file, chat, actor or coalescing key. Pruned with the
-- same 90-day retention as `notifications`.
CREATE TABLE IF NOT EXISTS notifications_withdrawn (
    id           uuid        PRIMARY KEY,
    user_id      uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    broadcast_id uuid        NOT NULL REFERENCES notification_broadcasts(id),
    type         text        NOT NULL CHECK (type <> ''),
    data         jsonb       NOT NULL DEFAULT '{}'::jsonb,
    created_at   timestamptz NOT NULL,
    read_at      timestamptz
);
CREATE INDEX IF NOT EXISTS notifications_withdrawn_broadcast_idx
    ON notifications_withdrawn (broadcast_id);
CREATE INDEX IF NOT EXISTS notifications_withdrawn_created_idx
    ON notifications_withdrawn (created_at);

-- The history counts a broadcast's rows (read / still there) per broadcast.
CREATE INDEX CONCURRENTLY IF NOT EXISTS notifications_broadcast_idx
    ON notifications (broadcast_id) WHERE broadcast_id IS NOT NULL;

-- Broadcasts written before this migration: type and data from one of their
-- rows (they are identical). `recipients` stays NULL: users may have deleted
-- their entry, so the rows left would understate the fan-out.
UPDATE notification_broadcasts b
SET type = n.type, data = n.data
FROM notification_broadcasts b2
CROSS JOIN LATERAL (
    SELECT type, data FROM notifications
    WHERE broadcast_id = b2.id
    LIMIT 1
) n
WHERE b.id = b2.id AND b.type IS NULL;

-- Every row already pruned: the key still says the type (and a release's
-- version); an announcement's text is gone.
UPDATE notification_broadcasts
SET type = split_part(key, ':', 1),
    data = CASE WHEN key LIKE 'release:%'
                THEN jsonb_build_object('version', substr(key, length('release:') + 1))
                ELSE '{}'::jsonb END
WHERE type IS NULL AND (key LIKE 'announcement:%' OR key LIKE 'release:%');

-- The admin list reads newest first.
CREATE INDEX IF NOT EXISTS notification_broadcasts_created_idx
    ON notification_broadcasts (created_at DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS notifications_withdrawn;
DROP INDEX IF EXISTS notification_broadcasts_created_idx;
DROP INDEX CONCURRENTLY IF EXISTS notifications_broadcast_idx;
ALTER TABLE notification_broadcasts
    DROP COLUMN IF EXISTS deleted_at,
    DROP COLUMN IF EXISTS withdrawn_at,
    DROP COLUMN IF EXISTS recipients,
    DROP COLUMN IF EXISTS data,
    DROP COLUMN IF EXISTS type;
