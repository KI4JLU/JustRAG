package migrate

import (
	"context"
	"database/sql"
	"fmt"
)

// JLUDictionaryGlossaryID is the id migration 0115 gives the JLU dictionary.
const JLUDictionaryGlossaryID = "b7c1f5a2-3d4e-4f60-9a1b-2c3d4e5f6a70"

// queryer is the part of *sql.DB and *sql.Tx the step needs.
type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// The oldest active superadmin: whoever the owner step picks. The same one for every concurrent
// run. A disabled account is passed over: it could neither manage the glossary nor hand it on.
const oldestSuperadminSQL = `SELECT id FROM users WHERE role = 'superadmin' AND disabled_at IS NULL ORDER BY created_at, id LIMIT 1`

// promoteMemberSQL makes the oldest superadmin the owner when they already are a member (a viewer
// or editor the glossary was shared with) and the glossary has no owner.
const promoteMemberSQL = `
UPDATE glossary_members SET role = 'owner'
WHERE glossary_id = $1::uuid
  AND user_id = (` + oldestSuperadminSQL + `)
  AND NOT EXISTS (SELECT 1 FROM glossary_members o WHERE o.glossary_id = $1::uuid AND o.role = 'owner')`

// insertOwnerSQL adds the oldest superadmin as the owner while the glossary has none. A
// concurrent run that got there first makes this a no-op, whichever unique index it hits: the
// membership's primary key or the one-owner index.
const insertOwnerSQL = `
INSERT INTO glossary_members (glossary_id, user_id, role)
SELECT g.id, u.id, 'owner'
FROM glossaries g
CROSS JOIN LATERAL (` + oldestSuperadminSQL + `) u
WHERE g.id = $1::uuid
  AND NOT EXISTS (SELECT 1 FROM glossary_members m WHERE m.glossary_id = g.id AND m.role = 'owner')
ON CONFLICT DO NOTHING`

// ensureGlossaryOwner makes the oldest superadmin the owner of the glossary id while it has no
// owner: a glossary a migration seeded has no creator, and without an owner nobody could edit,
// share or delete it. A glossary with an owner is left alone, so a transfer sticks; with no
// superadmin yet (a fresh install before the first sign-in) nothing happens, and the next run
// tries again. The migration cannot do this: it runs before the seed creates the admin account.
// A database that has not reached migration 0114 (`--seed-only` on an old schema) has no
// glossaries and nothing to do.
func ensureGlossaryOwner(ctx context.Context, q queryer, id string) error {
	var ready bool
	if err := q.QueryRowContext(ctx,
		`SELECT to_regclass('glossaries') IS NOT NULL AND to_regclass('glossary_members') IS NOT NULL`).Scan(&ready); err != nil {
		return fmt.Errorf("check the glossary tables: %w", err)
	}
	if !ready {
		return nil
	}
	for _, stmt := range []string{promoteMemberSQL, insertOwnerSQL} {
		if _, err := q.ExecContext(ctx, stmt, id); err != nil {
			return fmt.Errorf("ensure the owner of glossary %s: %w", id, err)
		}
	}
	return nil
}
