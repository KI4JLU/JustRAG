//go:build integration

// Parity tests for two more SQL readings of kbaccess.EffectiveRole:
// kbaccess.ManagesKBSQL (effective role admin or owner) and the expiry of a
// temporary membership (kbaccess.ActiveMemberSQL) in VisibleKBsCTE; a
// self-joined membership (joined_public) is a plain view row to both. They live
// here for the reason TestVisibilityAgreesWithEffectiveRole does: this
// package is in CI's integration list.
//
// Oracle: the RequireKBRole path — PGStore.GetKBByID and GetKBRole feeding
// the real EffectiveRole, with the system role the user row holds (the one
// the auth claims carry).

package globalsearch_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/kbaccess"
)

// membership is one kb_members shape of the matrix: none, a role, a
// self-joined view membership of a public topic (joined_public; on a private
// topic only the unpublish trigger's leftovers could hold one), or an expert
// review's temporary view access that has or has not expired.
type membership struct {
	label      string
	role       string
	expires    string // SQL interval from now, "" = permanent
	selfJoined bool
}

var memberships = []membership{
	{"none", "", "", false},
	{"view", kbaccess.RoleView, "", false},
	{"edit", kbaccess.RoleEdit, "", false},
	{"admin", kbaccess.RoleAdmin, "", false},
	{"owner", kbaccess.RoleOwner, "", false},
	{"temporary view", kbaccess.RoleView, "1 hour", false},
	{"expired view", kbaccess.RoleView, "-1 minute", false},
	{"self-joined view", kbaccess.RoleView, "", true},
}

// insertTemporaryMember adds a review's temporary membership: a review row
// for the KB (through a proposal) and a kb_members row carrying its id.
func insertTemporaryMember(t *testing.T, pool *pgxpool.Pool, kbID, userID, role, expires string) {
	t.Helper()
	ctx := context.Background()
	// One open proposal per KB (kb_publication_proposals_open_uniq): a
	// second grant on the KB joins the first one's proposal.
	var proposal, review string
	if err := pool.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO kb_publication_proposals (kb_id) VALUES ($1::uuid) ON CONFLICT DO NOTHING RETURNING id
		)
		SELECT id::text FROM ins
		UNION ALL SELECT id::text FROM kb_publication_proposals WHERE kb_id = $1::uuid
		LIMIT 1`, kbID).Scan(&proposal); err != nil {
		t.Fatalf("insert proposal: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
		VALUES ($1::uuid, $2::uuid, now() + $3::interval, true) RETURNING id::text`,
		proposal, userID, expires).Scan(&review); err != nil {
		t.Fatalf("insert review: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid, now() + $5::interval)`,
		kbID, userID, role, review, expires); err != nil {
		t.Fatalf("insert temporary member: %v", err)
	}
}

// TestManagesKBSQLAgreesWithEffectiveRole runs ManagesKBSQL and VisibleKBsCTE
// for every (system role, visibility, published, membership, sharer)
// combination and requires both to agree with the oracle: ManagesKBSQL is
// true exactly when the effective role is admin or owner, and the CTE's role
// is the effective role — an expired temporary membership included, which
// counts as none. The sharer is somebody else's row on the KB: none, a view
// row (the KB is shared, kbaccess.SharedSQL), or an expired review grant
// (which shares nothing), so a system admin's rung on a shared KB is checked
// with and without a row of their own, owner row included.
func TestManagesKBSQLAgreesWithEffectiveRole(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	access := kbaccess.NewStore(pool)
	m := marker(t)

	managesSQL := `SELECT ` + kbaccess.ManagesKBSQL("$1::uuid", "$2::uuid")
	cteSQL := `WITH ` + kbaccess.VisibleKBsCTE + ` SELECT COALESCE(role, '') FROM visible_kbs WHERE id = $3::uuid`

	sysRoles := []string{auth.RoleUser, auth.RoleAPIUser, auth.RoleAdmin, auth.RoleSuperAdmin}
	sharer := insertUser(t, pool, m+"-mg-sharer", auth.RoleUser)
	sharers := []string{"none", "view", "expired"}
	rules := map[string]bool{}
	n := 0
	for _, sysRole := range sysRoles {
		uid := insertUser(t, pool, fmt.Sprintf("%s-mg-%s", m, sysRole), sysRole)
		for _, vis := range []string{"private", "public"} {
			for _, published := range []bool{true, false} {
				for _, ms := range memberships {
					for _, sh := range sharers {
						n++
						kbID := insertKB(t, pool, kbSpec{name: fmt.Sprintf("%s-mg%03d", m, n), visibility: vis, published: published})
						switch sh {
						case "view":
							insertMember(t, pool, kbID, sharer, kbaccess.RoleView)
						case "expired":
							insertTemporaryMember(t, pool, kbID, sharer, kbaccess.RoleView, "-1 minute")
						}
						switch {
						case ms.role == "":
						case ms.expires != "":
							insertTemporaryMember(t, pool, kbID, uid, ms.role, ms.expires)
						case ms.selfJoined:
							if _, err := pool.Exec(ctx, `
							INSERT INTO kb_members (kb_id, user_id, role, joined_public)
							VALUES ($1::uuid, $2::uuid, $3, true)`, kbID, uid, ms.role); err != nil {
								t.Fatalf("insert self-join: %v", err)
							}
						default:
							insertMember(t, pool, kbID, uid, ms.role)
						}

						kb, err := access.GetKBByID(ctx, kbID)
						if err != nil || kb == nil {
							t.Fatalf("GetKBByID: %v", err)
						}
						memberRole, err := access.GetKBRole(ctx, kbID, uid)
						if err != nil {
							t.Fatal(err)
						}
						want := kbaccess.EffectiveRole(kb, sysRole, memberRole)
						wantManages := want == kbaccess.RoleAdmin || want == kbaccess.RoleOwner
						rules[ladderRule(kb, sysRole, memberRole)] = true
						pair := fmt.Sprintf("sys=%s %s published=%v membership=%s sharer=%s (shared=%v): want role %q",
							sysRole, vis, published, ms.label, sh, kb.Shared, want)
						if vis == "private" && ms.role == "" && sh != "view" && kb.Shared {
							t.Errorf("%s: GetKBByID reports a KB shared that only an expired grant shares", pair)
						}

						if ms.expires == "-1 minute" && memberRole != "" {
							t.Errorf("%s: GetKBRole returned %q for an expired membership", pair, memberRole)
						}
						var manages bool
						if err := pool.QueryRow(ctx, managesSQL, kbID, uid).Scan(&manages); err != nil {
							t.Fatalf("%s: ManagesKBSQL: %v", pair, err)
						}
						if manages != wantManages {
							t.Errorf("%s: ManagesKBSQL = %v", pair, manages)
						}
						var role string
						if err := pool.QueryRow(ctx, cteSQL, uid, sysRole, kbID).Scan(&role); err != nil {
							t.Fatalf("%s: VisibleKBsCTE: %v", pair, err)
						}
						if role != want {
							t.Errorf("%s: VisibleKBsCTE role = %q", pair, role)
						}
					}
				}
			}
		}
	}
	for _, rule := range append(ladderRules, "2 shared+sysadmin over member owner") {
		if !rules[rule] {
			t.Errorf("matrix never exercised rule %q", rule)
		}
	}
}
