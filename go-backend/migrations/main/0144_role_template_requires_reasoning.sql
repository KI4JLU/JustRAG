-- +goose Up
-- A role template can require reasoning (internal/kbbehavior
-- RequiresReasoning): every answer in it thinks, whatever the turn's
-- reasoning toggle says. For a role whose prompt is a procedure the model
-- must work through before it writes the requested sections. Every existing
-- template keeps answering as before (false). A constant default on a small
-- table rewrites nothing (PostgreSQL 11+). The KBs' own roles carry the same
-- setting in knowledge_bases.behavior and need no column.
ALTER TABLE role_templates ADD COLUMN IF NOT EXISTS requires_reasoning boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE role_templates DROP COLUMN IF EXISTS requires_reasoning;
