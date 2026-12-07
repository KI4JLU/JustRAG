-- +goose Up

-- Keep kb_subscriptions and knowledge_bases.auto_subscribe usable by previous
-- images during rolling deploys. A follow-up migration drops them.
ALTER TABLE kb_members ADD COLUMN IF NOT EXISTS joined_public boolean NOT NULL DEFAULT false;

-- Publishing demotes the owner to admin, so the creator is kept on the KB
-- itself (shown on the public topic's card). Backfill: the owner, else the
-- earliest admin.
ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS created_by uuid REFERENCES users(id) ON DELETE SET NULL;
UPDATE knowledge_bases kb
SET created_by = COALESCE(kb.user_id, (
    SELECT m.user_id FROM kb_members m
    WHERE m.kb_id = kb.id AND m.role IN ('owner', 'admin')
    ORDER BY m.created_at, m.user_id
    LIMIT 1
))
WHERE kb.created_by IS NULL;

CREATE TABLE IF NOT EXISTS kb_usage_daily (
    kb_id uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    day date NOT NULL,
    chats int NOT NULL DEFAULT 0,
    user_messages int NOT NULL DEFAULT 0,
    ai_messages int NOT NULL DEFAULT 0,
    PRIMARY KEY (kb_id, day)
);

-- Take the same locks trigger installation needs before reading chat history.
-- Inserts that commit before these locks are backfilled; later ones use the triggers.
LOCK TABLE chats, messages IN SHARE ROW EXCLUSIVE MODE;

INSERT INTO kb_members (kb_id, user_id, role, joined_public)
SELECT legacy.kb_id, legacy.user_id, 'view', true
FROM (
    SELECT kb_id, user_id FROM kb_subscriptions WHERE state = 'subscribed'
    UNION
    SELECT kb_id, user_id FROM chats WHERE kb_id IS NOT NULL AND preview_role IS NULL
) legacy
JOIN knowledge_bases kb ON kb.id = legacy.kb_id AND kb.visibility = 'public'
-- System admins use public topics through their own rung; a 'view' row would
-- outrank it (kbaccess.ResolveRole) and demote them.
JOIN users u ON u.id = legacy.user_id AND u.role NOT IN ('admin', 'superadmin')
ON CONFLICT (kb_id, user_id) DO NOTHING;

-- Use the stored creation date for each record so a late message is
-- attributed to the day of the turn, even on a much older chat.
INSERT INTO kb_usage_daily (kb_id, day, chats)
SELECT kb_id, created_at::date, count(*)::int
FROM chats
WHERE kb_id IS NOT NULL
GROUP BY kb_id, created_at::date
ON CONFLICT (kb_id, day) DO UPDATE SET chats = EXCLUDED.chats;

INSERT INTO kb_usage_daily (kb_id, day, user_messages, ai_messages)
SELECT c.kb_id, m.created_at::date,
       count(*) FILTER (WHERE m.role = 'user')::int,
       count(*) FILTER (WHERE m.role <> 'user')::int
FROM messages m
JOIN chats c ON c.id = m.chat_id
WHERE c.kb_id IS NOT NULL
GROUP BY c.kb_id, m.created_at::date
ON CONFLICT (kb_id, day) DO UPDATE
SET user_messages = EXCLUDED.user_messages, ai_messages = EXCLUDED.ai_messages;

-- Counters record activity rather than retention, so deletes have no trigger.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_usage_count_chat() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO kb_usage_daily (kb_id, day, chats)
    VALUES (NEW.kb_id, NEW.created_at::date, 1)
    ON CONFLICT (kb_id, day) DO UPDATE SET chats = kb_usage_daily.chats + 1;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_usage_count_message() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO kb_usage_daily (kb_id, day, user_messages, ai_messages)
    SELECT c.kb_id, NEW.created_at::date,
           (NEW.role = 'user')::int, (NEW.role <> 'user')::int
    FROM chats c
    WHERE c.id = NEW.chat_id AND c.kb_id IS NOT NULL
    ON CONFLICT (kb_id, day) DO UPDATE
    SET user_messages = kb_usage_daily.user_messages + EXCLUDED.user_messages,
        ai_messages = kb_usage_daily.ai_messages + EXCLUDED.ai_messages;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE OR REPLACE TRIGGER kb_usage_count_chat_trg
AFTER INSERT ON chats FOR EACH ROW WHEN (NEW.kb_id IS NOT NULL)
EXECUTE FUNCTION kb_usage_count_chat();

CREATE OR REPLACE TRIGGER kb_usage_count_message_trg
AFTER INSERT ON messages FOR EACH ROW
EXECUTE FUNCTION kb_usage_count_message();

-- +goose Down
DROP TRIGGER IF EXISTS kb_usage_count_message_trg ON messages;
DROP TRIGGER IF EXISTS kb_usage_count_chat_trg ON chats;
DROP FUNCTION IF EXISTS kb_usage_count_message();
DROP FUNCTION IF EXISTS kb_usage_count_chat();
DROP TABLE IF EXISTS kb_usage_daily;
-- Memberships may have been used or promoted since migration.
ALTER TABLE kb_members DROP COLUMN IF EXISTS joined_public;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS created_by;
