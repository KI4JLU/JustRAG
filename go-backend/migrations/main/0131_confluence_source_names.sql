-- +goose Up
-- A Confluence source used to show its space key ("VERW002") whenever it
-- covered a whole space. Keep the space's real name next to it, refreshed by
-- every sync, and let the user give the source a name of their own:
--   title = display_name > root_page_title > space_name > space_key
ALTER TABLE confluence_sources ADD COLUMN IF NOT EXISTS space_name text;
ALTER TABLE confluence_sources ADD COLUMN IF NOT EXISTS display_name text;

-- +goose Down
ALTER TABLE confluence_sources DROP COLUMN IF EXISTS display_name;
ALTER TABLE confluence_sources DROP COLUMN IF EXISTS space_name;
