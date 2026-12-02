-- +goose Up
-- In-app notifications (`internal/notifications`). One row per recipient:
-- the bell, the popover and the /notifications page read these rows, and the
-- read state lives here so it is the same on every device. The server stores
-- structured data (type + data); the web app renders the text. The worker's
-- maintenance loop deletes rows older than 90 days.
--
-- Broadcasts (announcements mirrored from the system notice, release notes)
-- are fanned out to one row per user at write time; notification_broadcasts
-- records each broadcast once, so two replicas that see the same event fan it
-- out only once (INSERT … ON CONFLICT (key) DO NOTHING RETURNING id).
CREATE TABLE IF NOT EXISTS notification_broadcasts (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    key        text        NOT NULL UNIQUE CHECK (key <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS notifications (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The type list lives in Go (notifications.Type); no CHECK, so a new type
    -- needs no migration.
    type         text        NOT NULL CHECK (type <> ''),
    kb_id        uuid        REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    -- No FK on file_id / chat_id: the entry outlives a deleted file or chat
    -- (an ingest failure stays readable after the file is removed).
    file_id      uuid,
    chat_id      uuid,
    actor_id     uuid        REFERENCES users(id) ON DELETE SET NULL,
    broadcast_id uuid        REFERENCES notification_broadcasts(id),
    data         jsonb       NOT NULL DEFAULT '{}'::jsonb,
    -- Coalescing key: while an entry with this key is unread, a new event
    -- updates it (count grows, created_at moves) instead of adding a row.
    coalesce_key text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    read_at      timestamptz
);

-- The list (newest first, keyset paging on (created_at, id)).
CREATE INDEX IF NOT EXISTS notifications_user_created_idx
    ON notifications (user_id, created_at DESC, id DESC);
-- The unread count the badge polls and the stream sends.
CREATE INDEX IF NOT EXISTS notifications_user_unread_idx
    ON notifications (user_id, type) WHERE read_at IS NULL;
-- At most one unread entry per coalescing key; the producers upsert on it.
CREATE UNIQUE INDEX IF NOT EXISTS notifications_coalesce_unread_uidx
    ON notifications (user_id, coalesce_key)
    WHERE coalesce_key IS NOT NULL AND read_at IS NULL;
-- The 90-day retention sweep.
CREATE INDEX IF NOT EXISTS notifications_created_idx
    ON notifications (created_at);

-- Per-user delivery per notification type: 'in_app', 'email' (in-app and an
-- e-mail) or 'off'. A missing row means the default, 'in_app'. Read by the
-- producers when they create entries, so it is not part of the client-only UI
-- preference store.
CREATE TABLE IF NOT EXISTS notification_preferences (
    user_id    uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    type       text        NOT NULL CHECK (type <> ''),
    delivery   text        NOT NULL CHECK (delivery IN ('in_app', 'email', 'off')),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, type)
);

-- The confirmation link for a local account's change of e-mail address:
-- `email` is the new address the link was sent to, and users.email becomes
-- that address once the link is opened. Notification mail itself goes to
-- users.email directly, with no confirmation (an address set by an admin or
-- the identity provider receives mail at once). token_hash is the SHA-256
-- of the link's token (the token itself is never stored); it is cleared
-- once used, and sent_at keeps the resend cooldown.
CREATE TABLE IF NOT EXISTS notification_email_verifications (
    user_id     uuid        PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email       text        NOT NULL CHECK (email <> ''),
    token_hash  text,
    sent_at     timestamptz NOT NULL DEFAULT now(),
    verified_at timestamptz
);

-- +goose Down
DROP TABLE IF EXISTS notification_email_verifications;
DROP TABLE IF EXISTS notification_preferences;
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS notification_broadcasts;
