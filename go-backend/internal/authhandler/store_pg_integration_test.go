//go:build integration

// Integration tests for PGStore.ApplyPendingInvites: promoting
// pending_kb_invites rows into real kb_members rows on first login. Require a
// live main Postgres; skipped when DB_* env is unset. Pool/skip pattern
// follows internal/kbmembers/store_pg_integration_test.go.

package authhandler_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/kbaccess"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || port == "" || name == "" {
		t.Skip("ApplyPendingInvites tests require DB_* env (main Postgres)")
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// insertUser inserts a throwaway user and returns its id.
func insertUser(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	err := pool.QueryRow(ctx, `
		INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x-not-a-real-hash', 'user')
		RETURNING id::text`, username).Scan(&id)
	if err != nil {
		t.Fatalf("insert user %s: %v", username, err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) //nolint:errcheck
	})
	return id
}

// insertKB inserts a bare personal KB (no owner row needed for these tests —
// ApplyPendingInvites writes non-owner rows only) and returns its id.
func insertKB(t *testing.T, pool *pgxpool.Pool, ownerID string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	err := pool.QueryRow(ctx, `
		INSERT INTO knowledge_bases (name, description, visibility, user_id)
		VALUES ('kb-pending-invite-test', 'fixture', 'private', $1::uuid)
		RETURNING id::text`, ownerID).Scan(&id)
	if err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1::uuid`, id) //nolint:errcheck
	})
	return id
}

// mustExec runs a statement and fails the test on error.
func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// mustQueryRow runs a query and returns the row for the caller to Scan.
func mustQueryRow(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) pgx.Row {
	t.Helper()
	return pool.QueryRow(context.Background(), sql, args...)
}

// TestApplyPendingInvites_AdminRoleSurvivesPromotion covers the case Task 7
// exists for: an invite parked with role='admin' (only possible since
// migration 0064's rename widened pending_kb_invites' CHECK from
// view/edit to view/edit/admin) must land as a kb_members row with
// role='admin', not silently truncated or rejected.
func TestApplyPendingInvites_AdminRoleSurvivesPromotion(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)

	owner := insertUser(t, pool, "api-owner")
	invitee := insertUser(t, pool, "api-invitee")
	kbID := insertKB(t, pool, owner)
	mustExec(t, pool, `
		INSERT INTO pending_kb_invites (kb_id, username, role, invited_by)
		VALUES ($1, LOWER($2), 'admin', $3)`, kbID, "api-invitee", owner)

	if err := store.ApplyPendingInvites(context.Background(), invitee, "api-invitee"); err != nil {
		t.Fatalf("ApplyPendingInvites: %v", err)
	}

	var role string
	if err := mustQueryRow(t, pool, `SELECT role FROM kb_members WHERE kb_id = $1 AND user_id = $2`,
		kbID, invitee).Scan(&role); err != nil {
		t.Fatalf("read promoted member: %v", err)
	}
	if role != kbaccess.RoleAdmin {
		t.Fatalf("promoted role = %q, want %q", role, kbaccess.RoleAdmin)
	}

	var pendingCount int
	if err := mustQueryRow(t, pool, `SELECT COUNT(*) FROM pending_kb_invites WHERE kb_id = $1 AND LOWER(username) = LOWER($2)`,
		kbID, "api-invitee").Scan(&pendingCount); err != nil {
		t.Fatalf("count leftover invites: %v", err)
	}
	if pendingCount != 0 {
		t.Fatalf("pending invite should have been deleted, %d rows remain", pendingCount)
	}
}

// TestApplyPendingInvites_NeverDemotesOwner covers the guard the ON CONFLICT
// ... WHERE kb_members.role <> 'owner' clause exists for: if userID is
// already the owner of a KB a stray pending invite (e.g. from before they
// signed up, or a race against a bulk-invite) must never demote them.
func TestApplyPendingInvites_NeverDemotesOwner(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)

	owner := insertUser(t, pool, "guard-owner")
	kbID := insertKB(t, pool, owner)
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role) VALUES ($1, $2, 'owner')`, kbID, owner)
	mustExec(t, pool, `
		INSERT INTO pending_kb_invites (kb_id, username, role, invited_by)
		VALUES ($1, LOWER($2), 'view', $3)`, kbID, "guard-owner", owner)

	if err := store.ApplyPendingInvites(context.Background(), owner, "guard-owner"); err != nil {
		t.Fatalf("ApplyPendingInvites: %v", err)
	}

	var role string
	if err := mustQueryRow(t, pool, `SELECT role FROM kb_members WHERE kb_id = $1 AND user_id = $2`,
		kbID, owner).Scan(&role); err != nil {
		t.Fatalf("read member: %v", err)
	}
	if role != kbaccess.RoleOwner {
		t.Fatalf("owner role got demoted to %q, want owner (unchanged)", role)
	}
}

// TestApplyPendingInvites_PromotesViewAndEditRoles is a baseline check that
// the ordinary (non-admin) roles still promote correctly after the column
// rename — guards against a typo in the new SQL silently dropping rows.
func TestApplyPendingInvites_PromotesViewAndEditRoles(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)

	owner := insertUser(t, pool, "baseline-owner")
	viewer := insertUser(t, pool, "baseline-viewer")
	editor := insertUser(t, pool, "baseline-editor")
	kbID := insertKB(t, pool, owner)
	mustExec(t, pool, `
		INSERT INTO pending_kb_invites (kb_id, username, role, invited_by)
		VALUES ($1, LOWER($2), 'view', $3)`, kbID, "baseline-viewer", owner)
	mustExec(t, pool, `
		INSERT INTO pending_kb_invites (kb_id, username, role, invited_by)
		VALUES ($1, LOWER($2), 'edit', $3)`, kbID, "baseline-editor", owner)

	if err := store.ApplyPendingInvites(context.Background(), viewer, "baseline-viewer"); err != nil {
		t.Fatalf("ApplyPendingInvites(viewer): %v", err)
	}
	if err := store.ApplyPendingInvites(context.Background(), editor, "baseline-editor"); err != nil {
		t.Fatalf("ApplyPendingInvites(editor): %v", err)
	}

	var viewRole, editRole string
	mustQueryRow(t, pool, `SELECT role FROM kb_members WHERE kb_id = $1 AND user_id = $2`, kbID, viewer).Scan(&viewRole)
	mustQueryRow(t, pool, `SELECT role FROM kb_members WHERE kb_id = $1 AND user_id = $2`, kbID, editor).Scan(&editRole)
	if viewRole != kbaccess.RoleView {
		t.Fatalf("viewer role = %q, want view", viewRole)
	}
	if editRole != kbaccess.RoleEdit {
		t.Fatalf("editor role = %q, want edit", editRole)
	}
}

// TestLinkUserExternalID_Guard pins the SQL gate behind OIDC username
// linking: only an ldap/oidc row not yet linked to a subject (an ldap row's
// directory id does not count) with role user/api-user is linked.
// Every other row comes back (nil, nil) and is left untouched, so a
// preferred_username chosen at the IdP can never take over a local account,
// an admin/superadmin, or an account already bound to another subject.
func TestLinkUserExternalID_Guard(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := authhandler.NewStore(pool)

	mk := func(t *testing.T, authMethod, role string, externalID *string) string {
		t.Helper()
		var id string
		err := pool.QueryRow(ctx, `
			INSERT INTO users (username, password_hash, auth_method, role, external_id)
			VALUES ($1, 'x-not-a-real-hash', $2, $3, $4)
			RETURNING id::text`,
			fmt.Sprintf("link-guard-%s-%s-%d", authMethod, role, len(t.Name())), authMethod, role, externalID).Scan(&id)
		if err != nil {
			t.Fatalf("insert user: %v", err)
		}
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
		return id
	}
	read := func(t *testing.T, id string) (authMethod string, externalID *string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT auth_method, external_id FROM users WHERE id = $1::uuid`, id).
			Scan(&authMethod, &externalID); err != nil {
			t.Fatalf("read back: %v", err)
		}
		return authMethod, externalID
	}
	prior := "sub-prior"
	// An ldap row's directory id is no subject: the link replaces it. The
	// same text on an oidc row is (by the guard) an ordinary subject.
	dirID := authhandler.LDAPExternalIDPrefix + uuid.NewString()
	oidcDirID := authhandler.LDAPExternalIDPrefix + uuid.NewString()

	for _, tc := range []struct {
		name       string
		authMethod string
		role       string
		externalID *string
		linkable   bool
	}{
		{"ldap user", "ldap", "user", nil, true},
		{"ldap api-user", "ldap", "api-user", nil, true},
		{"unlinked oidc user", "oidc", "user", nil, true},
		{"local user", "local", "user", nil, false},
		{"ldap admin", "ldap", "admin", nil, false},
		{"ldap superadmin", "ldap", "superadmin", nil, false},
		{"already linked", "oidc", "user", &prior, false},
		{"ldap user with directory id", "ldap", "user", &dirID, true},
		{"oidc with ldap-like id", "oidc", "user", &oidcDirID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := mk(t, tc.authMethod, tc.role, tc.externalID)
			got, err := store.LinkUserExternalID(ctx, id, "sub-new-"+tc.name)
			if err != nil {
				t.Fatalf("LinkUserExternalID: %v", err)
			}
			method, ext := read(t, id)
			if tc.linkable {
				if got == nil || ext == nil || *ext != "sub-new-"+tc.name || method != "oidc" {
					t.Fatalf("want linked row, got row=%v auth_method=%s external_id=%v", got, method, ext)
				}
				return
			}
			if got != nil {
				t.Fatalf("guard must refuse, got row %+v", got)
			}
			if method != tc.authMethod || (tc.externalID == nil) != (ext == nil) || (ext != nil && *ext != *tc.externalID) {
				t.Fatalf("refused row was modified: auth_method=%s external_id=%v", method, ext)
			}
		})
	}
}

// A glossary invite parked for an unknown username (migration 0114) lands as
// a glossary_members row with its role on the person's first login, and the
// invite is consumed. An existing owner row is never demoted.
func TestApplyPendingInvites_GlossaryInvites(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)
	ctx := context.Background()

	owner := insertUser(t, pool, "gl-owner")
	invitee := insertUser(t, pool, "gl-invitee")
	var g string
	if err := pool.QueryRow(ctx, `INSERT INTO glossaries (name) VALUES ('pending-test') RETURNING id::text`).Scan(&g); err != nil {
		t.Fatalf("insert glossary: %v", err)
	}
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM glossaries WHERE id = $1::uuid`, g) }) //nolint:errcheck
	mustExec(t, pool, `INSERT INTO glossary_members (glossary_id, user_id, role) VALUES ($1, $2, 'owner')`, g, owner)
	mustExec(t, pool, `
		INSERT INTO glossary_pending_invites (glossary_id, username, role, invited_by)
		VALUES ($1, 'gl-invitee', 'editor', $2), ($1, 'gl-owner', 'viewer', $2)`, g, owner)

	if err := store.ApplyPendingInvites(ctx, invitee, "GL-Invitee"); err != nil {
		t.Fatalf("ApplyPendingInvites: %v", err)
	}
	var role string
	if err := pool.QueryRow(ctx, `SELECT role FROM glossary_members WHERE glossary_id = $1::uuid AND user_id = $2::uuid`, g, invitee).Scan(&role); err != nil || role != "editor" {
		t.Fatalf("promoted role = %q, %v; want editor", role, err)
	}
	var left int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM glossary_pending_invites WHERE glossary_id = $1::uuid AND username = 'gl-invitee'`, g).Scan(&left)
	if left != 0 {
		t.Errorf("the applied invite must be consumed, %d left", left)
	}

	// An invite for the owner's own name must not demote the owner row.
	if err := store.ApplyPendingInvites(ctx, owner, "gl-owner"); err != nil {
		t.Fatalf("ApplyPendingInvites (owner): %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT role FROM glossary_members WHERE glossary_id = $1::uuid AND user_id = $2::uuid`, g, owner).Scan(&role); err != nil || role != "owner" {
		t.Errorf("owner role = %q, %v; an invite must never demote the owner", role, err)
	}
}

// Oracle: SyncProfile writes the provider's non-empty values, keeps a field
// the provider left empty, and reports "unchanged" as (nil, nil).
func TestSyncProfile(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := authhandler.NewStore(pool)
	id := insertUser(t, pool, fmt.Sprintf("sync-%d", os.Getpid()))

	got, err := s.SyncProfile(ctx, id, authhandler.ProviderProfile{FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.org"})
	if err != nil || got == nil {
		t.Fatalf("first sync: %+v %v", got, err)
	}
	if *got.FirstName != "Ada" || *got.LastName != "Lovelace" || *got.Email != "ada@example.org" {
		t.Fatalf("first sync wrote %+v", got)
	}
	again, err := s.SyncProfile(ctx, id, authhandler.ProviderProfile{FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.org"})
	if err != nil || again != nil {
		t.Fatalf("unchanged sync: %+v %v", again, err)
	}
	got, err = s.SyncProfile(ctx, id, authhandler.ProviderProfile{Email: "ada@uni.example"})
	if err != nil || got == nil || *got.FirstName != "Ada" || *got.Email != "ada@uni.example" {
		t.Fatalf("partial sync: %+v %v", got, err)
	}
}

// Oracle: a pending invite is an explicit grant — applied over a self-joined
// view membership (joined_public) it clears the marker, so unpublishing the
// topic no longer revokes it.
func TestApplyPendingInvites_ClearsSelfJoin(t *testing.T) {
	pool := testPool(t)
	store := authhandler.NewStore(pool)

	owner := insertUser(t, pool, "selfjoin-owner-"+uuid.NewString()[:8])
	name := "selfjoin-invitee-" + uuid.NewString()[:8]
	invitee := insertUser(t, pool, name)
	kbID := insertKB(t, pool, owner)
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, joined_public) VALUES ($1, $2, 'view', true)`, kbID, invitee)
	mustExec(t, pool, `
		INSERT INTO pending_kb_invites (kb_id, username, role, invited_by)
		VALUES ($1, LOWER($2), 'view', $3)`, kbID, name, owner)

	if err := store.ApplyPendingInvites(context.Background(), invitee, name); err != nil {
		t.Fatalf("ApplyPendingInvites: %v", err)
	}
	var joinedPublic bool
	if err := mustQueryRow(t, pool, `SELECT joined_public FROM kb_members WHERE kb_id = $1 AND user_id = $2`,
		kbID, invitee).Scan(&joinedPublic); err != nil || joinedPublic {
		t.Fatalf("joined_public = %v (%v), want false", joinedPublic, err)
	}
}
