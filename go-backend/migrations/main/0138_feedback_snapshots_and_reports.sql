-- +goose NO TRANSACTION
-- +goose Up
-- Frozen chat copies and technical reports (internal/chat feedback_copy.go,
-- internal/kbfeedback) and the topic update interval.
--
-- NO TRANSACTION: every statement commits on its own, so no lock outlives its
-- statement. The ALTER on messages takes an ACCESS EXCLUSIVE lock; its two
-- columns are catalog-only (no default, or a constant one), and the lock ends
-- with the statement instead of being held through the rest of the file. The
-- CHECK on knowledge_bases is added NOT VALID (a brief ACCESS EXCLUSIVE lock,
-- no scan) and validated by the next statement, in its own transaction, under
-- a SHARE UPDATE EXCLUSIVE lock that blocks neither reads nor writes. The
-- split stays in this file because 0139 is taken by a branch stacked on this
-- one.
--
-- Every statement is idempotent. Without goose's transaction an interrupted
-- run leaves the statements before the failure applied and the version
-- unrecorded; re-running cmd/migrate repeats the file and completes it.

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS feedback_named boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS answer_diagnostics jsonb;

ALTER TABLE message_feedback_events
    ADD COLUMN IF NOT EXISTS named boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS technical_kind text;

ALTER TABLE knowledge_bases
    ADD COLUMN IF NOT EXISTS update_interval_months integer NOT NULL DEFAULT 6,
    ADD COLUMN IF NOT EXISTS update_reminded_at timestamptz;

-- The name is the one an inline column CHECK gets, so a database that ran
-- the earlier shape of this file (the CHECK inline, already valid) keeps it.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint
                   WHERE conname = 'knowledge_bases_update_interval_months_check') THEN
        ALTER TABLE knowledge_bases ADD CONSTRAINT knowledge_bases_update_interval_months_check
            CHECK (update_interval_months BETWEEN 1 AND 36) NOT VALID;
    END IF;
END $$;
-- +goose StatementEnd

ALTER TABLE knowledge_bases VALIDATE CONSTRAINT knowledge_bases_update_interval_months_check;

-- A public topic already past its update interval counts as reminded for its
-- last ingestion (the value notifications.SweepUpdateDue claims with), so the
-- first sweep after the upgrade does not send every system admin one
-- kb_update_due per stale public topic at once. Its next ingestion starts the
-- reminders again. Private topics keep theirs: they go to their own owners
-- and KB admins only. Idempotent: only rows still without a reminder.
UPDATE knowledge_bases kb SET update_reminded_at = last.ingested_at
FROM (
    SELECT f.kb_id, max(COALESCE(f.progress_updated_at, f.created_at))::timestamptz AS ingested_at
    FROM files f WHERE f.status IN ('completed', 'partial')
    GROUP BY f.kb_id
) last
WHERE last.kb_id = kb.id AND kb.visibility = 'public' AND kb.update_reminded_at IS NULL
  AND last.ingested_at + make_interval(months => kb.update_interval_months) < now();

-- Neither message_id nor any part of the transcript references the live
-- conversation. The two audiences can never select each other's copies.
CREATE TABLE IF NOT EXISTS kb_feedback_snapshots (
    message_id uuid NOT NULL,
    technical boolean NOT NULL DEFAULT false,
    kb_id uuid REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    named boolean NOT NULL DEFAULT false,
    preview_role varchar(10),
    reason text,
    comment text,
    role_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    payload jsonb NOT NULL,
    resolution_id uuid REFERENCES kb_feedback_resolutions(id) ON DELETE SET NULL,
    PRIMARY KEY (message_id, technical)
);
CREATE INDEX IF NOT EXISTS kb_feedback_snapshots_kb_idx ON kb_feedback_snapshots (kb_id, created_at DESC);
CREATE INDEX IF NOT EXISTS kb_feedback_snapshots_user_idx ON kb_feedback_snapshots (user_id);
CREATE INDEX IF NOT EXISTS kb_feedback_snapshots_resolution_idx
    ON kb_feedback_snapshots (resolution_id) WHERE resolution_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS tech_report_groups (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL CHECK (kind IN ('truncated', 'formatting', 'language', 'source_link', 'other')),
    model text NOT NULL DEFAULT '',
    error_code text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'reviewing', 'resolved')),
    note text,
    issue_url text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS tech_report_groups_match_idx
    ON tech_report_groups (kind, model, error_code, created_at DESC);
CREATE INDEX IF NOT EXISTS tech_report_groups_recency_idx ON tech_report_groups (created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS tech_reports (
    message_id uuid PRIMARY KEY,
    technical boolean GENERATED ALWAYS AS (true) STORED,
    group_id uuid NOT NULL REFERENCES tech_report_groups (id) ON DELETE CASCADE,
    duration_ms bigint,
    FOREIGN KEY (message_id, technical)
        REFERENCES kb_feedback_snapshots (message_id, technical) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS tech_reports_group_idx ON tech_reports (group_id);

-- The frozen copy supplies the feedback row when present. Older feedback and
-- feedback without copy consent keep using the normal message row.
CREATE OR REPLACE VIEW kb_answer_feedback AS
    SELECT m.id, c.kb_id, c.user_id, c.preview_role, c.role_id, m.feedback::text,
           m.feedback_reason::text, m.feedback_comment, m.feedback_named, m.feedback_shared,
           m.feedback_resolution_id, COALESCE(m.feedback_updated_at, m.created_at)::timestamptz AS created_at,
           m.content AS answer, p.content AS question, m.sources
    FROM chats c JOIN messages m ON m.chat_id = c.id
    LEFT JOIN messages p ON p.id = m.parent_message_id AND p.chat_id = c.id
    WHERE m.feedback IS NOT NULL AND m.feedback_reason IS DISTINCT FROM 'technical'
      AND NOT EXISTS (SELECT 1 FROM kb_feedback_snapshots s WHERE s.message_id = m.id AND NOT s.technical)
    UNION ALL
    SELECT s.message_id, s.kb_id, s.user_id, s.preview_role, s.role_id, 'negative',
           s.reason, s.comment, s.named, true, s.resolution_id, s.created_at,
           s.payload->'messages'->(-1)->>'content', s.payload->'messages'->(-2)->>'content',
           s.payload->'messages'->(-1)->'sources'
    FROM kb_feedback_snapshots s WHERE NOT s.technical;

-- +goose Down
DROP VIEW IF EXISTS kb_answer_feedback;
DROP TABLE IF EXISTS tech_reports;
DROP TABLE IF EXISTS tech_report_groups;
DROP TABLE IF EXISTS kb_feedback_snapshots;
ALTER TABLE knowledge_bases DROP CONSTRAINT IF EXISTS knowledge_bases_update_interval_months_check;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS update_interval_months, DROP COLUMN IF EXISTS update_reminded_at;
ALTER TABLE message_feedback_events DROP COLUMN IF EXISTS named, DROP COLUMN IF EXISTS technical_kind;
ALTER TABLE messages DROP COLUMN IF EXISTS feedback_named, DROP COLUMN IF EXISTS answer_diagnostics;
