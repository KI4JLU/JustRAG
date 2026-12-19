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
UPDATE chats SET kb_id = NULL WHERE harness_agent_id IS NOT NULL AND kb_id IS NOT NULL;
