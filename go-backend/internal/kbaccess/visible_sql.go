package kbaccess

import "github.com/justrag/go-backend/internal/auth"

// VisibleKBsCTE is the SQL mirror of EffectiveRole: one CTE, named
// visible_kbs, that answers "which knowledge bases can this caller open, and
// with which role" for every KB at once, so a query can filter rows per KB
// without calling EffectiveRole once per row. internal/globalsearch is its
// consumer.
//
// KEEP IN SYNC WITH EffectiveRole (middleware.go). It mirrors the ladder rule
// for rule and in the same order — the order is load-bearing, exactly as it
// is there (a system admin's rung is not demoted by a lower row, and an
// explicit membership beats the implicit view a public KB grants, otherwise
// an editor on a public KB would be demoted to view):
//
//  1. system role superadmin            -> owner
//  2. public or shared, and system role  -> owner with an owner row,
//     admin                                 admin otherwise (the higher of
//     the rung and the row)
//  3. a kb_members row with a valid role -> that role
//     (only while it has not expired: ActiveMemberSQL)
//  4. public and published               -> view
//  5. otherwise                          -> NULL (invisible)
//
// A change to EffectiveRole must be made here in the same commit. The parity
// test is TestVisibilityAgreesWithEffectiveRole in
// internal/globalsearch/store_pg_integration_test.go: it runs this CTE (through
// the search queries) and the real EffectiveRole, fed by PGStore.GetKBByID and
// GetKBRole exactly as RequireKBRole feeds it, over a fixture matrix that
// covers every rung, and requires them to agree on visibility and role for
// every (caller, KB) pair. It lives in that package because
// internal/globalsearch is in CI's integration package list.
//
// Columns: id, name, description, header_text, visibility, role, the raw
// flags viewer_see_sources and editor_see_sources (read by SeeSourcesSQL
// below — the CTE itself never filters on them), and the raw facts
// StagedReadOnly decides on: is_published and joined_public (the caller's
// row's kb_members.joined_public, false without a row). The rule itself stays
// in Go — a consumer calls StagedReadOnly with them.
//
// Parameters: $1 caller user id, $2 caller system role (from the auth claims,
// as RequireKBRole passes it), $3 scoping kb id or NULL for all KBs. A
// consumer's own parameters start at $4.
//
// Details that keep the mirror exact:
//   - "public" is visibility = 'public', the same expression
//     PGStore.GetKBByID aliases to IsGlobal; "shared" is SharedSQL, the same
//     expression GetKBByID selects for Shared (its kb_members alias sm does
//     not clash with the m joined here). It is tested only for a system
//     admin, so the subquery costs the other callers nothing.
//   - Rule 2 tests the role against the four KB roles rather than IS NOT
//     NULL, because EffectiveRole tests Valid(memberRole). The kb_members
//     CHECK constraint makes the two equivalent today; the IN list keeps them
//     equivalent if the constraint ever widens.
//   - kb_members' primary key (kb_id, user_id) guarantees the LEFT JOIN adds
//     at most one row per KB, so the CTE never duplicates a KB.
//   - Every role and system-role literal is spliced in from the Go
//     constants, so a renamed role is a compile-time change here too, not a
//     silent drift.
//
// The CTE deliberately does NOT filter on role: consumers add
// `WHERE v.role IS NOT NULL`. That way a scoped lookup can tell "no such KB"
// (no row) from "KB exists but is invisible" (a row with a NULL role).
//
// Superadmins and system admins see a lot through this predicate (every KB,
// and every public or shared KB, respectively). That is correct — it is what
// EffectiveRole grants them on every route — and must not be "fixed" here in
// isolation. The caller's own lists (home, shared-with-me, sidebar) are not
// built on it: they select by membership (internal/kb memberKBPredicate).
// The global search is, so it finds those topics for them.
const VisibleKBsCTE = visibleKBsSelect + `
		CROSS JOIN (SELECT $2::text AS role) caller
		WHERE ($3::uuid IS NULL OR kb.id = $3::uuid)
	)`

// UserVisibleKBsCTE resolves the same roles using the user's current system
// role in Postgres. $1 is the user ID. Consumers join or filter by KB ID.
const UserVisibleKBsCTE = visibleKBsSelect + `
		JOIN users caller ON caller.id = $1::uuid
	)`

const visibleKBsSelect = `
	visible_kbs AS (
		SELECT kb.id, kb.name, kb.description, kb.header_text, kb.visibility,
		       kb.viewer_see_sources, kb.editor_see_sources,
		       kb.is_published, COALESCE(m.joined_public, false) AS joined_public,
		       CASE
		         WHEN caller.role = '` + auth.RoleSuperAdmin + `' THEN '` + RoleOwner + `'
		         WHEN caller.role = '` + auth.RoleAdmin + `' AND (kb.visibility = 'public' OR ` + SharedSQL + `) THEN
		           CASE WHEN m.role = '` + RoleOwner + `' THEN '` + RoleOwner + `' ELSE '` + RoleAdmin + `' END
		         WHEN m.role IN ('` + RoleView + `', '` + RoleEdit + `', '` +
	RoleAdmin + `', '` + RoleOwner + `') THEN m.role
		         WHEN kb.visibility = 'public' AND kb.is_published THEN '` + RoleView + `'
		       END AS role
		FROM knowledge_bases kb
		LEFT JOIN kb_members m ON m.kb_id = kb.id AND m.user_id = $1::uuid AND ` + activeMember

// SeeSourcesSQL is the SQL mirror of CapabilitiesFor(kb, role).SeeSources
// over a visible_kbs row (VisibleKBsCTE) aliased alias: a boolean expression
// that is true when the row's resolved role may see the KB's sources. It
// mirrors only the flag step — the role it reads is the CTE's mirror of
// EffectiveRole — so the ladder still has exactly one SQL copy.
//
// KEEP IN SYNC WITH CapabilitiesFor (middleware.go), case for case:
//
//   - admin, owner -> true, whatever the flags say
//   - edit         -> editor_see_sources
//   - view         -> viewer_see_sources
//   - no role      -> false (NULL IN (...) is NULL; callers already filter
//     on role IS NOT NULL, and a NULL predicate drops the row like false)
//
// A change to CapabilitiesFor's seeSources rule must be made here in the
// same commit. The parity test is TestVisibilityAgreesWithEffectiveRole in
// internal/globalsearch/store_pg_integration_test.go: for every (caller, KB)
// pair of its fixture matrix — which flips viewer_see_sources and
// editor_see_sources against each other, so a swapped column fails it —
// it requires the KB's file to appear in the search exactly when the real
// EffectiveRole plus the real CapabilitiesFor grant seeSources.
//
// Role literals are spliced in from the Go constants, as in VisibleKBsCTE.
func SeeSourcesSQL(alias string) string {
	return `(` + alias + `.role IN ('` + RoleAdmin + `', '` + RoleOwner + `')
	        OR (` + alias + `.role = '` + RoleEdit + `' AND ` + alias + `.editor_see_sources)
	        OR (` + alias + `.role = '` + RoleView + `' AND ` + alias + `.viewer_see_sources))`
}

// activeMember is ActiveMemberSQL("m") as a constant (the alias every query
// in this package gives kb_members), so VisibleKBsCTE stays a constant.
// TestActiveMemberConstMatchesFunc pins the two to each other.
const activeMember = `(m.expires_at IS NULL OR m.expires_at > now())`

// ActiveMemberSQL is the condition under which a kb_members row (alias
// alias) is a membership at all: a row with expires_at — the temporary view
// access an expert review grants (internal/kbpublication) — counts until that
// moment and not after, even before the hourly sweep deletes it. Every query
// that reads a member role to feed EffectiveRole adds it to its kb_members
// join: GetKBRole (the RequireKBRole path), VisibleKBsCTE, ManagesKBSQL and
// SharedSQL (the RequireOperableKB path) here, the candidate queries of
// internal/notifications, and the membership reads of internal/kb,
// internal/kbcatalog, internal/kbmembers, internal/kbinvites and the chat
// history's section filter. A self-joined row (joined_public) is never a
// review grant (a CHECK of migration 0141).
func ActiveMemberSQL(alias string) string {
	return `(` + alias + `.expires_at IS NULL OR ` + alias + `.expires_at > now())`
}

// TemporaryMemberSQL is the condition under which a kb_members row (alias
// alias) gives access but is no granted membership: a self-join
// (joined_public, POST /api/kb/{id}/join), which unpublishing revokes, or an
// expert review's temporary view access (review_id, active or expired),
// which ends with the review. Adding someone — bulk add, PUT /members, an
// invite link's preview and redeem — treats such a row as no membership: it
// becomes a permanent grant with the chosen role, and the write clears both
// markers. Owners, explicit grants and pending invites are never temporary.
// Use it with the table name as alias in an ON CONFLICT ... WHERE.
func TemporaryMemberSQL(alias string) string {
	return `((` + alias + `.joined_public AND ` + alias + `.role = '` + RoleView + `') OR ` + alias + `.review_id IS NOT NULL)`
}

// ManagesKBSQL is the SQL mirror of "EffectiveRole is admin or owner": a
// boolean expression, true when the user whose id is the SQL expression userID
// manages the KB whose id is the SQL expression kbID. The group feedback
// (internal/kbfeedback, internal/kbpublication) uses it to leave the people
// who run a topic out of its ratings, answer feedback and reminders.
//
// KEEP IN SYNC WITH EffectiveRole (middleware.go), rule for rule:
//
//  1. system role superadmin             -> owner: true
//  2. public or shared (SharedSQL), and  -> admin or owner: true, whatever
//     system role admin                     their row (the rung outranks a
//     lower one, e.g. a self-join's view)
//  3. an active kb_members row with a valid role -> true for admin, owner
//  4. anything else (view at most)        -> false
//
// Unlike VisibleKBsCTE, which takes the caller's system role from the auth
// claims, this reads users.role: it judges other people (raters, chat
// authors), for whom there are no claims. The claims carry users.role, so the
// two agree. The parity test is TestManagesKBSQLAgreesWithEffectiveRole in
// internal/globalsearch/store_pg_integration_test.go (the package is in CI's
// integration list), with the real EffectiveRole as the oracle.
//
// Its own aliases (mu, mm, mk, ms) do not clash with the m, c and r the
// feedback queries pass in kbID and userID; rule 2's shared test is
// sharedOver("mk", "ms"), SharedSQL over those aliases.
func ManagesKBSQL(kbID, userID string) string {
	return `(EXISTS (SELECT 1 FROM users mu WHERE mu.id = ` + userID + ` AND mu.role = '` + auth.RoleSuperAdmin + `')
	OR EXISTS (SELECT 1 FROM knowledge_bases mk JOIN users mu ON mu.id = ` + userID + `
	           WHERE mk.id = ` + kbID + ` AND mu.role = '` + auth.RoleAdmin + `'
	             AND (mk.visibility = 'public' OR ` + sharedOver("mk", "ms") + `))
	OR EXISTS (SELECT 1 FROM kb_members mm
	           WHERE mm.kb_id = ` + kbID + ` AND mm.user_id = ` + userID + ` AND ` + ActiveMemberSQL("mm") + `
	             AND mm.role IN ('` + RoleAdmin + `', '` + RoleOwner + `')))`
}

// sharedOver is SharedSQL over a knowledge_bases row aliased kbAlias, with
// memberAlias for its own kb_members alias, for a query in which kb or sm
// already mean something else. TestSharedOverMatchesSharedSQL pins
// sharedOver("kb", "sm") to SharedSQL.
func sharedOver(kbAlias, memberAlias string) string {
	return `EXISTS (SELECT 1 FROM kb_members ` + memberAlias + ` WHERE ` + memberAlias + `.kb_id = ` + kbAlias + `.id AND ` + memberAlias + `.role <> 'owner'
	AND (` + memberAlias + `.expires_at IS NULL OR ` + memberAlias + `.expires_at > now()))`
}
