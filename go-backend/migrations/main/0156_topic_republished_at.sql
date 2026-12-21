-- +goose Up
-- When a public topic that was taken offline was released again. The chats on
-- it then say that new answers can differ from earlier ones, until the next
-- message (republishedAt on the KB payload, internal/kb).
-- unpublished_at is when the topic last stopped being live (public and
-- published); republished_at is when it was live again after that. A first
-- publication sets neither. Both are set by the trigger, because three code
-- paths change the state: the publish switch (internal/kb), publishing and
-- unpublishing (internal/kbvisibility).
-- timestamp without time zone like messages.created_at, which the notice
-- compares it with.
ALTER TABLE knowledge_bases
 ADD COLUMN IF NOT EXISTS unpublished_at timestamp,
 ADD COLUMN IF NOT EXISTS republished_at timestamp;

-- A topic offline right now was live before if somebody joined it (joining
-- takes a published topic) or a publication proposal of it was accepted.
-- One without either leaves no trace of having been live: its next release
-- counts as a first publication and shows no "updated" notice.
UPDATE knowledge_bases kb SET unpublished_at = now()
WHERE kb.unpublished_at IS NULL AND kb.visibility = 'public' AND NOT kb.is_published
 AND (EXISTS (SELECT 1 FROM kb_members m WHERE m.kb_id = kb.id AND m.joined_public)
  OR EXISTS (SELECT 1 FROM kb_publication_proposals p WHERE p.kb_id = kb.id AND p.status = 'accepted' AND p.decided_by IS NOT NULL));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION kb_track_republish() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    was_live boolean := OLD.visibility = 'public' AND OLD.is_published;
    is_live  boolean := NEW.visibility = 'public' AND NEW.is_published;
BEGIN
    IF was_live AND NOT is_live THEN
        NEW.unpublished_at := now();
    ELSIF is_live AND NOT was_live AND NEW.unpublished_at IS NOT NULL THEN
        NEW.republished_at := now();
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE OR REPLACE TRIGGER kb_track_republish_trg
BEFORE UPDATE OF visibility, is_published ON knowledge_bases FOR EACH ROW
EXECUTE FUNCTION kb_track_republish();

-- +goose Down
DROP TRIGGER IF EXISTS kb_track_republish_trg ON knowledge_bases;
DROP FUNCTION IF EXISTS kb_track_republish();
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS republished_at, DROP COLUMN IF EXISTS unpublished_at;
