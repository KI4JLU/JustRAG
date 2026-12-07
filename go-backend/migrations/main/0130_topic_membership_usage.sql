-- +goose Up

-- Schema and triggers only. Every statement here is catalog work or touches
-- the small knowledge_bases table, so the transaction holds its locks on
-- kb_members, knowledge_bases, chats and messages for milliseconds. The
-- history scans (memberships, usage counters) run in 0131, batched per topic
-- outside a transaction.
--
-- Keep kb_subscriptions and knowledge_bases.auto_subscribe usable by previous
-- images during rolling deploys. A follow-up migration drops them together
-- with the bridge triggers and the backfill state below.
ALTER TABLE kb_members ADD COLUMN IF NOT EXISTS joined_public boolean NOT NULL DEFAULT false;

-- A self-join is never an expert review's temporary access (0127's review_id
-- and expires_at): the two end differently (unpublishing, the review's
-- deadline), so one row is never both. Joining over a review's access turns
-- it into the self-join (the bridge below, 0131, kbmembers.JoinPublicKB);
-- every explicit grant clears both. Every existing row has joined_public =
-- false, and kb_members is small, so the check is added valid in the
-- transaction.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint
                   WHERE conrelid = 'kb_members'::regclass
                     AND conname = 'kb_members_self_join_not_review_check') THEN
        ALTER TABLE kb_members ADD CONSTRAINT kb_members_self_join_not_review_check
            CHECK (NOT (joined_public AND review_id IS NOT NULL));
    END IF;
END $$;
-- +goose StatementEnd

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

-- Backfill state for 0131. usage_cutoff splits chats and messages by their
-- stored created_at: the triggers below count rows at or after it, 0131
-- counts rows before it, so no row is counted twice whatever order the two
-- run in. done_at is the durable completion marker: once set, 0131 is a
-- no-op even when it runs again. ON CONFLICT keeps the first cutoff on a
-- re-run of this file.
CREATE TABLE IF NOT EXISTS kb_topic_join_backfill (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    usage_cutoff timestamp NOT NULL,
    done_at timestamptz
);
-- Topics 0131 has finished, committed with their counters and memberships, so
-- an interrupted run resumes without counting a topic twice. No FK: a deleted
-- topic leaves a stray id, and the follow-up migration drops the table.
CREATE TABLE IF NOT EXISTS kb_topic_join_backfill_kbs (
    kb_id uuid PRIMARY KEY
);

-- Counters record activity rather than retention, so deletes have no trigger.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_usage_count_chat() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.created_at < (SELECT usage_cutoff FROM kb_topic_join_backfill) THEN
        RETURN NULL;
    END IF;
    INSERT INTO kb_usage_daily (kb_id, day, chats)
    VALUES (NEW.kb_id, NEW.created_at::date, 1)
    ON CONFLICT (kb_id, day) DO UPDATE SET chats = kb_usage_daily.chats + 1;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- A message dated before its chat is a copy a branch carried over
-- (chat.BranchChat keeps created_at), not a new turn.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_usage_count_message() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.created_at < (SELECT usage_cutoff FROM kb_topic_join_backfill) THEN
        RETURN NULL;
    END IF;
    INSERT INTO kb_usage_daily (kb_id, day, user_messages, ai_messages)
    SELECT c.kb_id, NEW.created_at::date,
           (NEW.role = 'user')::int, (NEW.role <> 'user')::int
    FROM chats c
    WHERE c.id = NEW.chat_id AND c.kb_id IS NOT NULL AND NEW.created_at >= c.created_at
    ON CONFLICT (kb_id, day) DO UPDATE
    SET user_messages = kb_usage_daily.user_messages + EXCLUDED.user_messages,
        ai_messages = kb_usage_daily.ai_messages + EXCLUDED.ai_messages;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- A topic leaving public visibility revokes self-joined viewers in the
-- database, so the rule also holds for a previous image's unpublish, which
-- only knows kb_subscriptions. Explicit grants (joined_public = false) and
-- higher roles stay. kbvisibility.Unpublish deletes the same rows.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_revoke_self_joins() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM kb_members
    WHERE kb_id = NEW.id AND joined_public AND role = 'view';
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- Bridge for previous images, which still subscribe and opt out through
-- kb_subscriptions: a subscription becomes a self-joined view membership
-- (published public topics only, never for system admins, whose rung a
-- 'view' row would outrank; an expert review's temporary access becomes the
-- self-join, any other row stays), an opt-out removes only such a membership.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_subscription_bridge() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state = 'subscribed' THEN
        INSERT INTO kb_members (kb_id, user_id, role, joined_public)
        SELECT kb.id, u.id, 'view', true
        FROM knowledge_bases kb, users u
        WHERE kb.id = NEW.kb_id AND kb.visibility = 'public' AND kb.is_published
          AND u.id = NEW.user_id AND u.role NOT IN ('admin', 'superadmin')
        ON CONFLICT (kb_id, user_id) DO UPDATE
            SET role = 'view', joined_public = true, review_id = NULL, expires_at = NULL, created_by = NULL
            WHERE kb_members.review_id IS NOT NULL;
    ELSE
        DELETE FROM kb_members
        WHERE kb_id = NEW.kb_id AND user_id = NEW.user_id AND joined_public AND role = 'view';
    END IF;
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

CREATE OR REPLACE TRIGGER kb_revoke_self_joins_trg
AFTER UPDATE OF visibility ON knowledge_bases FOR EACH ROW
WHEN (OLD.visibility = 'public' AND NEW.visibility <> 'public')
EXECUTE FUNCTION kb_revoke_self_joins();

CREATE OR REPLACE TRIGGER kb_subscription_bridge_trg
AFTER INSERT OR UPDATE OF state ON kb_subscriptions FOR EACH ROW
EXECUTE FUNCTION kb_subscription_bridge();

-- The cutoff is taken after CREATE TRIGGER has waited out every transaction
-- that was writing chats or messages, so rows those wrote are dated before it.
INSERT INTO kb_topic_join_backfill (usage_cutoff)
VALUES (clock_timestamp()::timestamp)
ON CONFLICT (singleton) DO NOTHING;

-- +goose Down
DROP TRIGGER IF EXISTS kb_subscription_bridge_trg ON kb_subscriptions;
DROP TRIGGER IF EXISTS kb_revoke_self_joins_trg ON knowledge_bases;
DROP TRIGGER IF EXISTS kb_usage_count_message_trg ON messages;
DROP TRIGGER IF EXISTS kb_usage_count_chat_trg ON chats;
DROP FUNCTION IF EXISTS kb_subscription_bridge();
DROP FUNCTION IF EXISTS kb_revoke_self_joins();
DROP FUNCTION IF EXISTS kb_usage_count_message();
DROP FUNCTION IF EXISTS kb_usage_count_chat();
-- The previous image reads access from kb_members and lists public topics
-- through kb_subscriptions: a self-joined viewer goes back to being a
-- subscriber, without the view row that would show the topic as shared.
INSERT INTO kb_subscriptions (kb_id, user_id, state)
SELECT kb_id, user_id, 'subscribed' FROM kb_members WHERE joined_public AND role = 'view'
ON CONFLICT (kb_id, user_id) DO UPDATE SET state = 'subscribed';
DELETE FROM kb_members WHERE joined_public AND role = 'view';
ALTER TABLE kb_members DROP CONSTRAINT IF EXISTS kb_members_self_join_not_review_check;
DROP TABLE IF EXISTS kb_topic_join_backfill_kbs;
DROP TABLE IF EXISTS kb_topic_join_backfill;
DROP TABLE IF EXISTS kb_usage_daily;
ALTER TABLE kb_members DROP COLUMN IF EXISTS joined_public;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS created_by;
