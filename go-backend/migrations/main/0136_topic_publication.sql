-- +goose Up
-- Publishing a private topic for everyone through a proposal, and the group
-- feedback it rests on (internal/kbpublication, internal/kbfeedback).
--
-- A topic starts with a group. Before it goes public, that group rates it
-- (kb_ratings, one rating of 1..5 per person) and its owners work through the
-- answer feedback (messages.feedback_*). An owner or KB admin then proposes the
-- topic (kb_publication_proposals); system admins accept, decline or ask
-- chosen people for an expert review (kb_publication_reviews) first.

-- How an owner or KB admin closed one or more feedback items: what they
-- changed and the note the people who gave the feedback receive.
CREATE TABLE IF NOT EXISTS kb_feedback_resolutions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kb_id       uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    resolved_by uuid REFERENCES users(id) ON DELETE SET NULL,
    action      varchar(32) NOT NULL CHECK (action IN
                  ('source_updated', 'rule_added', 'start_page_changed', 'no_change', 'other')),
    note        text,
    notified    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS kb_feedback_resolutions_kb_idx ON kb_feedback_resolutions (kb_id);

-- A person's rating of a whole topic. One per person and topic, changed in
-- place. id is what owners see: they never get the user id, so a rating can't
-- be traced back to a member. Changing a rating reopens it (resolution_id
-- NULL).
CREATE TABLE IF NOT EXISTS kb_ratings (
    id            uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
    kb_id         uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    stars         smallint NOT NULL CHECK (stars BETWEEN 1 AND 5),
    comment       text,
    resolution_id uuid REFERENCES kb_feedback_resolutions(id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kb_id, user_id)
);

CREATE INDEX IF NOT EXISTS kb_ratings_user_idx ON kb_ratings (user_id);
CREATE INDEX IF NOT EXISTS kb_ratings_resolution_idx ON kb_ratings (resolution_id)
    WHERE resolution_id IS NOT NULL;

-- Answer feedback gets a reason, the giver's consent to show question and
-- answer to the topic's owners, and the resolution that closed it. All three
-- are catalog-only ADD COLUMNs (no default or a constant one). The foreign key
-- is added NOT VALID: every existing row is NULL, and validating would scan
-- messages under a lock for nothing; new rows are checked as usual.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS feedback_reason varchar(32);
ALTER TABLE messages ADD COLUMN IF NOT EXISTS feedback_shared boolean NOT NULL DEFAULT false;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS feedback_resolution_id uuid;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'messages_feedback_resolution_fk') THEN
        ALTER TABLE messages ADD CONSTRAINT messages_feedback_resolution_fk
            FOREIGN KEY (feedback_resolution_id) REFERENCES kb_feedback_resolutions(id)
            ON DELETE SET NULL NOT VALID;
    END IF;
END $$;
-- +goose StatementEnd

ALTER TABLE message_feedback_events ADD COLUMN IF NOT EXISTS reason varchar(32);
ALTER TABLE message_feedback_events ADD COLUMN IF NOT EXISTS shared boolean;

-- When an owner last asked the members to rate the topic (once a week at most).
ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS rating_reminded_at timestamptz;

-- A proposal to publish a private topic. At most one open proposal per topic.
-- new_category is the category name the proposer typed; accepting links it
-- (creating it when no category of that name exists yet).
CREATE TABLE IF NOT EXISTS kb_publication_proposals (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kb_id          uuid NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    proposed_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    note           text,
    new_category   varchar(100),
    status         varchar(24) NOT NULL DEFAULT 'submitted' CHECK (status IN
                     ('submitted', 'in_review', 'review_requested', 'accepted', 'declined', 'withdrawn')),
    assigned_admin uuid REFERENCES users(id) ON DELETE SET NULL,
    decline_reason text,
    decided_by     uuid REFERENCES users(id) ON DELETE SET NULL,
    decided_at     timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS kb_publication_proposals_open_uniq
    ON kb_publication_proposals (kb_id)
    WHERE status IN ('submitted', 'in_review', 'review_requested');
CREATE INDEX IF NOT EXISTS kb_publication_proposals_kb_idx
    ON kb_publication_proposals (kb_id, created_at DESC);
CREATE INDEX IF NOT EXISTS kb_publication_proposals_status_idx
    ON kb_publication_proposals (status, created_at DESC);
CREATE INDEX IF NOT EXISTS kb_publication_proposals_proposed_by_idx
    ON kb_publication_proposals (proposed_by) WHERE proposed_by IS NOT NULL;

-- An expert review a system admin asked for. granted_access records that the
-- request added a view membership the reviewer did not have before (the
-- kb_members row with this review's id, below); it ends with the review
-- (submitted, deadline, decision).
CREATE TABLE IF NOT EXISTS kb_publication_reviews (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id    uuid NOT NULL REFERENCES kb_publication_proposals(id) ON DELETE CASCADE,
    reviewer_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    requested_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    note           text,
    due_at         timestamptz NOT NULL,
    granted_access boolean NOT NULL DEFAULT false,
    recommendation varchar(32) CHECK (recommendation IN
                     ('recommend', 'recommend_with_changes', 'not_recommend')),
    comment        text,
    submitted_at   timestamptz,
    reminded_at    timestamptz,
    ended_at       timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (proposal_id, reviewer_id)
);

CREATE INDEX IF NOT EXISTS kb_publication_reviews_reviewer_idx ON kb_publication_reviews (reviewer_id);
CREATE INDEX IF NOT EXISTS kb_publication_reviews_open_due_idx
    ON kb_publication_reviews (due_at) WHERE ended_at IS NULL;

-- The view membership a review request grants is temporary: review_id ties it
-- to the review that granted it, expires_at to the review's deadline.
-- kbaccess counts a row only while expires_at is NULL or in the future
-- (kbaccess.ActiveMemberSQL), so access ends at the deadline itself; the
-- hourly sweep deletes the row afterwards. Ending the review deletes only the
-- row with its review_id, and every route that grants a role permanently
-- clears both columns, so a permanent membership is never taken back. The
-- foreign key cascades: a deleted review takes its grant along. kb_members
-- is small (members x topics), so the columns, the constraints and the index
-- are added in the transaction.
ALTER TABLE kb_members ADD COLUMN IF NOT EXISTS review_id uuid;
ALTER TABLE kb_members ADD COLUMN IF NOT EXISTS expires_at timestamptz;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'kb_members_review_fk') THEN
        ALTER TABLE kb_members ADD CONSTRAINT kb_members_review_fk
            FOREIGN KEY (review_id) REFERENCES kb_publication_reviews(id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'kb_members_review_expiry_check') THEN
        ALTER TABLE kb_members ADD CONSTRAINT kb_members_review_expiry_check
            CHECK ((review_id IS NULL) = (expires_at IS NULL));
    END IF;
END $$;
-- +goose StatementEnd

CREATE INDEX IF NOT EXISTS kb_members_review_idx ON kb_members (review_id) WHERE review_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS kb_members_review_idx;
ALTER TABLE kb_members DROP CONSTRAINT IF EXISTS kb_members_review_expiry_check;
ALTER TABLE kb_members DROP CONSTRAINT IF EXISTS kb_members_review_fk;
ALTER TABLE kb_members DROP COLUMN IF EXISTS expires_at;
ALTER TABLE kb_members DROP COLUMN IF EXISTS review_id;
DROP TABLE IF EXISTS kb_publication_reviews;
DROP TABLE IF EXISTS kb_publication_proposals;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS rating_reminded_at;
ALTER TABLE message_feedback_events DROP COLUMN IF EXISTS shared;
ALTER TABLE message_feedback_events DROP COLUMN IF EXISTS reason;
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_feedback_resolution_fk;
ALTER TABLE messages DROP COLUMN IF EXISTS feedback_resolution_id;
ALTER TABLE messages DROP COLUMN IF EXISTS feedback_shared;
ALTER TABLE messages DROP COLUMN IF EXISTS feedback_reason;
DROP TABLE IF EXISTS kb_ratings;
DROP TABLE IF EXISTS kb_feedback_resolutions;
