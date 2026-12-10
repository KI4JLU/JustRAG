-- +goose Up
-- A KB has no model of its own. The three per-KB model keys left the override
-- registry, so a stored row would no longer be read; remove them. The
-- knowledge_bases.*_model and ai_config_id columns are no longer read or
-- written either; they are dropped in a later migration, once no running
-- server selects them any more.
DELETE FROM kb_site_configs
WHERE key IN ('chat_corpus_table_model', 'tabular_profile_model', 'chat_tabular_router_model');

-- +goose Down
-- The deleted overrides are not restored.
