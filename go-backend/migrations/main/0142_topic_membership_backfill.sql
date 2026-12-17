-- +goose NO TRANSACTION
-- +goose Up

-- History backfill for 0141, in the same maintenance window (0141's header):
-- nothing else writes while it runs, so it locks no topic against a
-- concurrent unpublish. It reads only the chats and messages created before
-- 0141's cutoff (kb_topic_join_backfill.counted_before): whatever came after
-- is the triggers' to count, so a run after the new image has started (a
-- first run cut short, then retried) counts nothing twice and re-joins no
-- one who left a topic in between.
--
-- No statement_timeout handling here: cmd/migrate connects with
-- statement_timeout=0 (internal/migrate.openSQL). A SET in this file would
-- not help: goose runs a NO TRANSACTION file's statements through the pool,
-- so a SET may land on another connection than the DO block.
--
-- One DO block that COMMITs after every batch of at most 1000 rows (NO
-- TRANSACTION lets it), whatever the size of a single topic, and records its
-- progress in kb_topic_join_backfill with the batch. A run cut short
-- (cmd/migrate's deadline, a crash) keeps every committed batch; the next run
-- continues after the recorded key. done_at marks the whole backfill done: a
-- later run returns at once, so it cannot re-add a member who left or count
-- the history twice.
--
--   1. Subscriptions, keyed by (kb_id, user_id): an explicit subscriber of a
--      published public topic becomes a self-joined view member and the
--      subscription row goes (0141's Down rebuilds it from the membership).
--      A subscriber of a staged topic never had access through it: they keep
--      their row and get no membership. System admins and superadmins join
--      like everyone else; their rung still outranks a 'view' row.
--   2. Chats, keyed by id: the author of an ordinary chat (no preview chat)
--      on a published public topic becomes a self-joined view member,
--      unless they had opted out of the topic (an opted_out subscription
--      row, which step 1 keeps); the chat goes into the day counters.
--   3. Messages, keyed by id, on a cursor of their own: a batch is at most
--      1000 messages however long the chats, so one long chat cannot hold a
--      batch past cmd/migrate's deadline. A message of a KB chat goes into
--      the day counters; one dated before its chat is a copy a branch carried
--      over and is not counted, as in 0141's trigger.
--
-- A membership never replaces an existing row (its role and origin stay),
-- except an expert review's temporary access, which becomes the self-join,
-- as a join would make it (kbmembers.JoinPublicKB).
--
-- Every batch is found by a range scan of a primary key from the recorded
-- key, so its cost does not grow with the rows already done. PG allows COMMIT
-- in a DO block only while no cursor is open, hence no FOR ... IN SELECT
-- loop (see vector/0009_mrl_backfill.sql).

-- +goose StatementBegin
DO $$
DECLARE
    -- 1000 rows per batch; tests set the setting to force several batches
    -- inside one topic.
    batch_size CONSTANT int := COALESCE(
        NULLIF(current_setting('jlurag.topic_join_batch_size', true), '')::int, 1000);
    lo_kb   uuid;
    lo_user uuid;
    hi_kb   uuid;
    hi_user uuid;
    lo_chat uuid;
    hi_chat uuid;
    lo_msg  uuid;
    hi_msg  uuid;
    cutoff  timestamp;
BEGIN
    SELECT subs_after_kb, subs_after_user, chats_after, messages_after, counted_before
    INTO lo_kb, lo_user, lo_chat, lo_msg, cutoff
    FROM kb_topic_join_backfill WHERE done_at IS NULL;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    IF cutoff IS NULL THEN
        RAISE EXCEPTION 'kb_topic_join_backfill.counted_before is not set (0141 incomplete)';
    END IF;

    LOOP
        SELECT b.kb_id, b.user_id INTO hi_kb, hi_user
        FROM (
            SELECT kb_id, user_id FROM kb_subscriptions
            WHERE (kb_id, user_id) > (lo_kb, lo_user)
            ORDER BY kb_id, user_id
            LIMIT batch_size
        ) b
        ORDER BY b.kb_id DESC, b.user_id DESC
        LIMIT 1;
        EXIT WHEN NOT FOUND;

        INSERT INTO kb_members (kb_id, user_id, role, joined_public)
        SELECT s.kb_id, s.user_id, 'view', true
        FROM kb_subscriptions s
        JOIN knowledge_bases kb ON kb.id = s.kb_id AND kb.visibility = 'public' AND kb.is_published
        WHERE (s.kb_id, s.user_id) > (lo_kb, lo_user) AND (s.kb_id, s.user_id) <= (hi_kb, hi_user)
          AND s.state = 'subscribed'
        ON CONFLICT (kb_id, user_id) DO UPDATE
            SET role = 'view', joined_public = true, review_id = NULL, expires_at = NULL, created_by = NULL
            WHERE kb_members.review_id IS NOT NULL;

        DELETE FROM kb_subscriptions s
        USING knowledge_bases kb
        WHERE (s.kb_id, s.user_id) > (lo_kb, lo_user) AND (s.kb_id, s.user_id) <= (hi_kb, hi_user)
          AND s.state = 'subscribed'
          AND kb.id = s.kb_id AND kb.visibility = 'public' AND kb.is_published;

        UPDATE kb_topic_join_backfill SET subs_after_kb = hi_kb, subs_after_user = hi_user;
        COMMIT;
        lo_kb := hi_kb;
        lo_user := hi_user;
    END LOOP;

    LOOP
        SELECT b.id INTO hi_chat
        FROM (SELECT id FROM chats WHERE id > lo_chat ORDER BY id LIMIT batch_size) b
        ORDER BY b.id DESC
        LIMIT 1;
        EXIT WHEN NOT FOUND;

        INSERT INTO kb_members (kb_id, user_id, role, joined_public)
        SELECT DISTINCT c.kb_id, c.user_id, 'view', true
        FROM chats c
        JOIN knowledge_bases kb ON kb.id = c.kb_id AND kb.visibility = 'public' AND kb.is_published
        WHERE c.id > lo_chat AND c.id <= hi_chat AND c.preview_role IS NULL
          AND c.created_at < cutoff
          AND NOT EXISTS (SELECT 1 FROM kb_subscriptions o
                          WHERE o.kb_id = c.kb_id AND o.user_id = c.user_id AND o.state = 'opted_out')
        ON CONFLICT (kb_id, user_id) DO UPDATE
            SET role = 'view', joined_public = true, review_id = NULL, expires_at = NULL, created_by = NULL
            WHERE kb_members.review_id IS NOT NULL;

        INSERT INTO kb_usage_daily (kb_id, day, chats)
        SELECT kb_id, created_at::date, count(*)::int
        FROM chats
        WHERE id > lo_chat AND id <= hi_chat AND kb_id IS NOT NULL AND created_at < cutoff
        GROUP BY kb_id, created_at::date
        ON CONFLICT (kb_id, day) DO UPDATE SET chats = kb_usage_daily.chats + EXCLUDED.chats;

        UPDATE kb_topic_join_backfill SET chats_after = hi_chat;
        COMMIT;
        lo_chat := hi_chat;
    END LOOP;

    LOOP
        SELECT b.id INTO hi_msg
        FROM (SELECT id FROM messages WHERE id > lo_msg ORDER BY id LIMIT batch_size) b
        ORDER BY b.id DESC
        LIMIT 1;
        EXIT WHEN NOT FOUND;

        INSERT INTO kb_usage_daily (kb_id, day, user_messages, ai_messages)
        SELECT c.kb_id, m.created_at::date,
               count(*) FILTER (WHERE m.role = 'user')::int,
               count(*) FILTER (WHERE m.role <> 'user')::int
        FROM messages m
        JOIN chats c ON c.id = m.chat_id
        WHERE m.id > lo_msg AND m.id <= hi_msg AND c.kb_id IS NOT NULL
          AND m.created_at >= c.created_at AND m.created_at < cutoff
        GROUP BY c.kb_id, m.created_at::date
        ON CONFLICT (kb_id, day) DO UPDATE
        SET user_messages = kb_usage_daily.user_messages + EXCLUDED.user_messages,
            ai_messages = kb_usage_daily.ai_messages + EXCLUDED.ai_messages;

        UPDATE kb_topic_join_backfill SET messages_after = hi_msg;
        COMMIT;
        lo_msg := hi_msg;
    END LOOP;

    UPDATE kb_topic_join_backfill SET done_at = now();
END$$;
-- +goose StatementEnd

-- +goose Down
-- Nothing to undo on its own: the memberships and counters are data 0141's
-- Down converts or removes, and it drops the progress table.
