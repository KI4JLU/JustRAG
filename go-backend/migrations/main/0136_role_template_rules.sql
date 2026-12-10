-- +goose Up
-- A role template's rules, set in „Vorlagen" (internal/kbbehavior
-- TemplateRules): which catalog rules are on and the template's own rules,
-- their texts in both languages. A KB that answers in the template role
-- answers with them. NULL is the catalog's default rules, which every
-- template answered with so far, so existing rows need no backfill.
-- Adding a nullable column without a default rewrites nothing.
ALTER TABLE role_templates ADD COLUMN IF NOT EXISTS rules jsonb;

-- +goose Down
ALTER TABLE role_templates DROP COLUMN IF EXISTS rules;
