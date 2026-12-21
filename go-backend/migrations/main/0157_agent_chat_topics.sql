-- +goose Up
-- The topics of an agent chat (Atlas#357): a set the user and the agent add
-- to, instead of the one topic chats.kb_id tied a chat to. stopped_at marks a
-- topic the user stopped using: it stays listed with the chat, and the agent
-- no longer prefers it. added_by is 'user' (picked in the composer) or 'agent'
-- (searched by the agent). Access is checked per topic at every search, so a
-- topic's state never hides the chat.
CREATE TABLE IF NOT EXISTS agent_chat_topics (
 chat_id uuid NOT NULL REFERENCES chats ON DELETE CASCADE,
 kb_id uuid NOT NULL REFERENCES knowledge_bases ON DELETE CASCADE,
 added_by text NOT NULL CHECK (added_by IN ('user', 'agent')),
 added_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 stopped_at timestamptz,
 PRIMARY KEY (chat_id, kb_id)
);
CREATE INDEX IF NOT EXISTS agent_chat_topics_kb_idx ON agent_chat_topics(kb_id);

-- Agent chats tied to a topic keep it as their first topic, and lose the tie.
INSERT INTO agent_chat_topics (chat_id, kb_id, added_by, added_at)
SELECT id, kb_id, 'user', created_at FROM chats
WHERE harness_agent_id IS NOT NULL AND kb_id IS NOT NULL
ON CONFLICT DO NOTHING;
-- Their stored sources name that topic (kbId), so its citation rights still
-- apply to the old answers once the tie is gone.
UPDATE messages m SET sources = (
  SELECT jsonb_agg(CASE WHEN jsonb_typeof(e.s) = 'object' AND NOT e.s ? 'kbId'
                        THEN e.s || jsonb_build_object('kbId', c.kb_id::text) ELSE e.s END ORDER BY e.n)
  FROM jsonb_array_elements(m.sources) WITH ORDINALITY AS e(s, n))
FROM chats c
WHERE m.chat_id = c.id AND c.harness_agent_id IS NOT NULL AND c.kb_id IS NOT NULL
  AND jsonb_typeof(m.sources) = 'array' AND jsonb_array_length(m.sources) > 0;
-- So do the sources a paused answer resumes with (chat_turns.agent_code_resume).
UPDATE chat_turns t SET agent_code_resume = jsonb_set(t.agent_code_resume, '{Sources}', (
  SELECT jsonb_agg(CASE WHEN jsonb_typeof(e.s) = 'object' AND COALESCE(e.s->>'kbId', '') = ''
                        THEN e.s || jsonb_build_object('kbId', c.kb_id::text) ELSE e.s END ORDER BY e.n)
  FROM jsonb_array_elements(t.agent_code_resume->'Sources') WITH ORDINALITY AS e(s, n)))
FROM chats c
WHERE t.chat_id = c.id AND c.harness_agent_id IS NOT NULL AND c.kb_id IS NOT NULL
  AND jsonb_typeof(t.agent_code_resume->'Sources') = 'array' AND jsonb_array_length(t.agent_code_resume->'Sources') > 0;
-- A paused run resumes with the chat's (now empty) topic, so it loses the tie too.
UPDATE agent_runs r SET kb_id = NULL
FROM chats c
WHERE r.thread_id = c.id::text AND c.harness_agent_id IS NOT NULL AND c.kb_id IS NOT NULL
  AND r.kb_id IS NOT NULL;
UPDATE chats SET kb_id = NULL WHERE harness_agent_id IS NOT NULL AND kb_id IS NOT NULL;
