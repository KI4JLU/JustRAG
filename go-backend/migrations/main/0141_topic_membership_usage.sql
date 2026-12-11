-- +goose Up

-- Public topic membership and usage, schema half (Atlas#145); 0142 backfills
-- the history. This release needs a maintenance window: every server and
-- worker of the previous image is stopped before cmd/migrate runs, and the
-- new image starts only after cmd/migrate has finished (0142 included). No
-- previous image reads or writes kb_subscriptions beside the new one, and
-- nothing writes chats, messages or memberships while 0141 and 0142 run.
--
-- kb_subscriptions and knowledge_bases.auto_subscribe stay for 0141's Down;
-- the new image never reads them. A follow-up migration drops them together
-- with 0142's progress table.
ALTER TABLE kb_members ADD COLUMN IF NOT EXISTS joined_public boolean NOT NULL DEFAULT false;

-- A self-join is never an expert review's temporary access (0136's review_id
-- and expires_at): the two end differently (unpublishing, the review's
-- deadline), so one row is never both. Joining over a review's access turns
-- it into the self-join (0142, kbmembers.JoinPublicKB); every explicit grant
-- clears both. Every existing row has joined_public = false, and kb_members
-- is small, so the check is added valid in the transaction.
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

-- 0142's progress: the last subscription key, chat id and message id it has
-- committed (the zero uuid before the first batch), and done_at, the durable
-- completion marker. ON CONFLICT keeps the progress on a re-run of this file.
-- counted_before is the cutoff between the two counts: 0142 counts the chats
-- and messages created before it, the triggers below everything inserted
-- after them (set once they exist, see the end of this section).
CREATE TABLE IF NOT EXISTS kb_topic_join_backfill (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    subs_after_kb uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    subs_after_user uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    chats_after uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    messages_after uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
    counted_before timestamp,
    done_at timestamptz
);
INSERT INTO kb_topic_join_backfill DEFAULT VALUES ON CONFLICT (singleton) DO NOTHING;

-- The counters for activity from now on; 0142 counts the history before
-- counted_before. Counters record activity rather than retention, so deletes
-- have no trigger.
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

-- A message dated before its chat is a copy a branch carried over
-- (chat.BranchChat keeps created_at), not a new turn.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_usage_count_message() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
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

CREATE OR REPLACE TRIGGER kb_usage_count_chat_trg
AFTER INSERT ON chats FOR EACH ROW WHEN (NEW.kb_id IS NOT NULL)
EXECUTE FUNCTION kb_usage_count_chat();

CREATE OR REPLACE TRIGGER kb_usage_count_message_trg
AFTER INSERT ON messages FOR EACH ROW
EXECUTE FUNCTION kb_usage_count_message();

-- The cutoff, taken while the triggers exist and hold their lock on chats
-- and messages until this transaction commits: a row inserted later is dated
-- (now(), its transaction's start) after it and counted by its trigger only,
-- even when the new image already writes while 0142 is still to run or is
-- run again. A branch copy keeps an older date but is dated before its chat,
-- which neither count takes. Local time, as chats.created_at and
-- messages.created_at are timestamp columns filled by now().
UPDATE kb_topic_join_backfill SET counted_before = clock_timestamp()::timestamp
WHERE counted_before IS NULL;

-- +goose Down
-- A rollback runs in a maintenance window too. The previous image reads
-- access from kb_members and lists public topics through kb_subscriptions
-- (0142 removed the subscriptions it turned into memberships): a self-joined
-- viewer goes back to being a subscriber, without the view row that would
-- show the topic as shared. Someone who left has neither and stays gone.
DROP TRIGGER IF EXISTS kb_usage_count_message_trg ON messages;
DROP TRIGGER IF EXISTS kb_usage_count_chat_trg ON chats;
DROP FUNCTION IF EXISTS kb_usage_count_message();
DROP FUNCTION IF EXISTS kb_usage_count_chat();
INSERT INTO kb_subscriptions (kb_id, user_id, state)
SELECT kb_id, user_id, 'subscribed' FROM kb_members WHERE joined_public AND role = 'view'
ON CONFLICT (kb_id, user_id) DO UPDATE SET state = 'subscribed';
DELETE FROM kb_members WHERE joined_public AND role = 'view';
ALTER TABLE kb_members DROP CONSTRAINT IF EXISTS kb_members_self_join_not_review_check;
DROP TABLE IF EXISTS kb_topic_join_backfill;
DROP TABLE IF EXISTS kb_usage_daily;
ALTER TABLE kb_members DROP COLUMN IF EXISTS joined_public;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS created_by;
