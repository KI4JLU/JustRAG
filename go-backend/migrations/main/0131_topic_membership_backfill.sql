-- +goose NO TRANSACTION
-- +goose Up

-- History backfill for 0130, one topic per transaction. NO TRANSACTION lets
-- the DO block COMMIT after each topic, so no lock outlives one topic's
-- scan, and a run cut short (cmd/migrate's deadline, a crash) keeps every
-- finished topic: the next run skips the ids in kb_topic_join_backfill_kbs
-- and continues. kb_topic_join_backfill.done_at marks the whole backfill
-- done; a later run returns at once, so it cannot re-add a member who left
-- or add the history to the counters again.
--
-- Per topic, in one transaction:
--   * memberships for explicit subscribers and authors of ordinary chats
--     (no preview chats), only on a published public topic — a subscriber or
--     reviewer of a staged topic never had access through it — never for
--     system admins (a 'view' row would outrank their rung), and never over
--     an existing row (its role and origin stay) — except an expert review's
--     temporary access, which becomes the self-join, as a join would make it
--     (kbmembers.JoinPublicKB);
--   * usage counters for chats and messages dated before usage_cutoff, added
--     to what the triggers counted since 0130. A message dated before its
--     chat is a copy a branch carried over and is not counted, as in the
--     trigger.
--
-- The topic list is materialised into an array first: PG allows COMMIT in a
-- DO block only while no cursor is open (see vector/0009_mrl_backfill.sql).

-- +goose StatementBegin
SET statement_timeout = 0;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    kb_ids uuid[];
    k      uuid;
    cutoff timestamp;
BEGIN
    SELECT usage_cutoff INTO cutoff FROM kb_topic_join_backfill WHERE done_at IS NULL;
    IF NOT FOUND THEN
        RETURN;
    END IF;

    SELECT array_agg(kb.id ORDER BY kb.id) INTO kb_ids
    FROM knowledge_bases kb
    WHERE NOT EXISTS (SELECT 1 FROM kb_topic_join_backfill_kbs d WHERE d.kb_id = kb.id);

    FOREACH k IN ARRAY COALESCE(kb_ids, ARRAY[]::uuid[]) LOOP
        INSERT INTO kb_members (kb_id, user_id, role, joined_public)
        SELECT k, legacy.user_id, 'view', true
        FROM (
            SELECT user_id FROM kb_subscriptions WHERE kb_id = k AND state = 'subscribed'
            UNION
            SELECT user_id FROM chats WHERE kb_id = k AND preview_role IS NULL
        ) legacy
        JOIN knowledge_bases kb ON kb.id = k AND kb.visibility = 'public' AND kb.is_published
        JOIN users u ON u.id = legacy.user_id AND u.role NOT IN ('admin', 'superadmin')
        ON CONFLICT (kb_id, user_id) DO UPDATE
            SET role = 'view', joined_public = true, review_id = NULL, expires_at = NULL, created_by = NULL
            WHERE kb_members.review_id IS NOT NULL;

        INSERT INTO kb_usage_daily (kb_id, day, chats)
        SELECT k, created_at::date, count(*)::int
        FROM chats
        WHERE kb_id = k AND created_at < cutoff
        GROUP BY created_at::date
        ON CONFLICT (kb_id, day) DO UPDATE SET chats = kb_usage_daily.chats + EXCLUDED.chats;

        INSERT INTO kb_usage_daily (kb_id, day, user_messages, ai_messages)
        SELECT k, m.created_at::date,
               count(*) FILTER (WHERE m.role = 'user')::int,
               count(*) FILTER (WHERE m.role <> 'user')::int
        FROM messages m
        JOIN chats c ON c.id = m.chat_id
        WHERE c.kb_id = k AND m.created_at < cutoff AND m.created_at >= c.created_at
        GROUP BY m.created_at::date
        ON CONFLICT (kb_id, day) DO UPDATE
        SET user_messages = kb_usage_daily.user_messages + EXCLUDED.user_messages,
            ai_messages = kb_usage_daily.ai_messages + EXCLUDED.ai_messages;

        INSERT INTO kb_topic_join_backfill_kbs (kb_id) VALUES (k);
        COMMIT;
    END LOOP;

    UPDATE kb_topic_join_backfill SET done_at = now();
END$$;
-- +goose StatementEnd

-- +goose Down
-- Nothing to undo on its own: the memberships and counters are data 0130's
-- Down removes or converts, and the completion marker keeps a repeated Up
-- from counting the history twice.
