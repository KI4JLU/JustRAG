-- +goose Up
-- A topic's update interval becomes optional (Atlas#162): NULL is no
-- reminder and no due date, a private, unshared topic's default. A shared or
-- public topic without one counts as 6 months (notifications.UpdateIntervalSQL),
-- so 0138's default of 6 is cleared: it was never chosen, and dropping it
-- changes nothing for a shared or public topic. Catalog-only changes plus a
-- row update of the small knowledge_bases table.
ALTER TABLE knowledge_bases
    ALTER COLUMN update_interval_months DROP NOT NULL,
    ALTER COLUMN update_interval_months DROP DEFAULT;
UPDATE knowledge_bases SET update_interval_months = NULL WHERE update_interval_months = 6;

-- +goose Down
UPDATE knowledge_bases SET update_interval_months = 6 WHERE update_interval_months IS NULL;
ALTER TABLE knowledge_bases
    ALTER COLUMN update_interval_months SET DEFAULT 6,
    ALTER COLUMN update_interval_months SET NOT NULL;
