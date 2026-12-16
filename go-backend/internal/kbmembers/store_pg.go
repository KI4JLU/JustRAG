// Package kbmembers implements the member-management data layer for the
// four-role KB permission model (view < edit < admin < owner): listing
// members, granting/changing/removing roles, transferring ownership, and
// letting a user leave a KB they belong to.
//
// The owner invariants — a role can never be assigned or removed on an
// owner row outside the explicit transfer — are enforced in SQL, not only
// in Go, so a second caller (a future handler, a script, another package)
// cannot bypass them by calling the store directly. See SetRole and
// RemoveMember.
package kbmembers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbfilters"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// Sentinel errors. Task 6 maps these to HTTP status codes via errors.Is.
var (
	// ErrNotFound means the target row (member, or in TransferOwner's case
	// the KB itself) does not exist.
	ErrNotFound = errors.New("kbmembers: not found")
	// ErrOwnerImmutable means the requested change would assign, demote, or
	// remove an owner role outside the explicit TransferOwner path.
	ErrOwnerImmutable = errors.New("kbmembers: owner role is immutable outside transfer")
	// ErrNotAMember means the acting user has no kb_members row for this KB.
	ErrNotAMember  = errors.New("kbmembers: not a member")
	ErrNotJoinable = errors.New("kbmembers: only published public topics can be joined")
	// ErrKeepChatsUnavailable means a leave asked to keep the chats, but
	// the caller has no role on the KB once the membership is gone (a
	// private or staged topic), so the kept chats would be unreachable.
	ErrKeepChatsUnavailable = errors.New("kbmembers: chats cannot be kept after leaving")
)

// Member is one row of a KB's member listing, joined with display identity.
type Member struct {
	UserID    string    `json:"userId"    db:"user_id"`
	Username  string    `json:"username"  db:"username"`
	FirstName *string   `json:"firstName" db:"first_name"`
	LastName  *string   `json:"lastName"  db:"last_name"`
	Role      string    `json:"role"      db:"role"`
	CreatedAt time.Time `json:"createdAt" db:"created_at"`
}

// Store is the member-management data layer. PGStore is its only
// implementation.
type Store interface {
	ListMembers(ctx context.Context, kbID string) ([]Member, error)
	GetRole(ctx context.Context, kbID, userID string) (string, error)
	PermanentRole(ctx context.Context, kbID, userID string) (string, error)
	SetRole(ctx context.Context, kbID, userID, role, grantedBy string) error
	AddMember(ctx context.Context, kbID, userID, role, grantedBy string) (bool, error)
	RemoveMember(ctx context.Context, kbID, userID string) error
	TransferOwner(ctx context.Context, kbID, newOwnerID string) error
	JoinPublicKB(ctx context.Context, kbID, userID, sysRole string) (JoinedKB, error)
	LeaveKB(ctx context.Context, kbID, userID string, deleteChats bool) (deletedChats int, err error)
	CountOwnChats(ctx context.Context, kbID, userID string) (int, error)
}

// PGStore is the Postgres-backed Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a PGStore over the main pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ Store = (*PGStore)(nil)

// ListMembers returns every permanent member with display names, strongest
// role first. An expert review's temporary view access (review_id set) is not
// a membership the topic's people may see: reviewers stay anonymous to the
// owner (GET /api/kb/{id}/publication shows only their count).
func (s *PGStore) ListMembers(ctx context.Context, kbID string) ([]Member, error) {
	const sql = `
		SELECT m.user_id, u.username, u.first_name, u.last_name, m.role, m.created_at
		FROM kb_members m
		JOIN users u ON u.id = m.user_id
		WHERE m.kb_id = $1::uuid AND m.review_id IS NULL
		ORDER BY CASE m.role
		             WHEN 'owner' THEN 0 WHEN 'admin' THEN 1
		             WHEN 'edit'  THEN 2 ELSE 3 END,
		         u.username`
	return pgxutil.QueryRows[Member](ctx, s.pool, sql, kbID)
}

// GetRole returns the kb_members role for (kbID, userID), or ErrNotFound
// when the user has no row or only an expert review's access that has expired
// (kbaccess.ActiveMemberSQL): that is no membership, so a grant over it is a
// new share and there is nothing to leave.
func (s *PGStore) GetRole(ctx context.Context, kbID, userID string) (string, error) {
	var role string
	err := s.pool.QueryRow(ctx,
		`SELECT m.role FROM kb_members m WHERE m.kb_id = $1::uuid AND m.user_id = $2::uuid AND `+kbaccess.ActiveMemberSQL("m"),
		kbID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("GetRole: %w", err)
	}
	return role, nil
}

// PermanentRole returns userID's permanent kb_members role on kbID, or
// ErrNotFound when the user has no row or only a temporary one
// (kbaccess.TemporaryMemberSQL: a self-join or an expert review's access,
// active or expired). PUT /members asks this, not GetRole, to tell a new
// grant ("shared with you") from a role change: a temporary member given a
// role is a new member, and SetRole makes the grant permanent.
func (s *PGStore) PermanentRole(ctx context.Context, kbID, userID string) (string, error) {
	var role string
	err := s.pool.QueryRow(ctx,
		`SELECT m.role FROM kb_members m
		 WHERE m.kb_id = $1::uuid AND m.user_id = $2::uuid AND NOT `+kbaccess.TemporaryMemberSQL("m"),
		kbID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("PermanentRole: %w", err)
	}
	return role, nil
}

// SetRole grants or changes a non-owner role. The WHERE clause carries both
// invariants so no caller can bypass them: the target role must be assignable
// (checked by the caller via kbaccess.Assignable) and an existing owner row is
// never touched. An assigned role is an explicit, permanent grant: it clears
// joined_public, so unpublishing (which revokes self-joined viewers) keeps it,
// and the expiry of an expert review's temporary view access
// (kb_members.review_id/expires_at), so ending that review no longer takes
// the membership away.
func (s *PGStore) SetRole(ctx context.Context, kbID, userID, role, grantedBy string) error {
	if !kbaccess.Assignable(role) {
		return ErrOwnerImmutable
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO kb_members (kb_id, user_id, role, created_by)
		VALUES ($1::uuid, $2::uuid, $3, NULLIF($4,'')::uuid)
		ON CONFLICT (kb_id, user_id) DO UPDATE
		    SET role = EXCLUDED.role, joined_public = false, review_id = NULL, expires_at = NULL
		    WHERE kb_members.role <> 'owner'`,
		kbID, userID, role, grantedBy)
	if err != nil {
		return fmt.Errorf("SetRole: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Der ON-CONFLICT-Zweig hat wegen der Owner-Bedingung nicht gegriffen.
		return ErrOwnerImmutable
	}
	return nil
}

// AddMember grants role to userID unless they already hold a permanent
// membership, and reports whether it wrote: a new row, or a temporary one
// (kbaccess.TemporaryMemberSQL — a self-join or an expert review's access,
// active or expired) turned into a permanent grant with both markers
// cleared. Any other row is left alone: an invite never changes a role
// somebody granted, and never touches the owner. One statement, so a grant
// given concurrently is never overwritten. Without the conversion,
// unpublishing or the end of the review would take back access an admin
// gave.
func (s *PGStore) AddMember(ctx context.Context, kbID, userID, role, grantedBy string) (bool, error) {
	if !kbaccess.Assignable(role) {
		return false, ErrOwnerImmutable
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO kb_members (kb_id, user_id, role, created_by)
		VALUES ($1::uuid, $2::uuid, $3, NULLIF($4,'')::uuid)
		ON CONFLICT (kb_id, user_id) DO UPDATE
		    SET role = EXCLUDED.role, joined_public = false, review_id = NULL, expires_at = NULL,
		        created_by = EXCLUDED.created_by
		    WHERE `+kbaccess.TemporaryMemberSQL("kb_members"),
		kbID, userID, role, grantedBy)
	if err != nil {
		return false, fmt.Errorf("AddMember: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RemoveMember revokes someone else's role. It deliberately leaves their chats
// alone: a revocation is an administrative act, and destroying another user's
// work on a mis-click must not be possible. Self-service leaving goes through
// LeaveKB, where they can opt into deleting them.
//
// The removed user's favorite and category links on this KB go too, in the
// same transaction — but only when the removal cost them sight of the KB
// (forgetFiltersIfUnreachable). On a private or staged KB they are stars and
// tags on a topic the user can no longer open, and would silently reappear if
// the user were ever re-added. On a published public KB the user still has
// view, and the star is still theirs to use, so it stays. Their categories
// themselves are never touched.
func (s *PGStore) RemoveMember(ctx context.Context, kbID, userID string) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`DELETE FROM kb_members
			 WHERE kb_id = $1::uuid AND user_id = $2::uuid AND role <> 'owner'
			   AND review_id IS NULL`,
			kbID, userID)
		if err != nil {
			return fmt.Errorf("RemoveMember: %w", err)
		}
		if tag.RowsAffected() == 0 {
			// Entweder gab es keine Zeile, oder es war die Owner-Zeile. Ein
			// Folge-SELECT unterscheidet das fuer eine brauchbare Fehlermeldung.
			// Ein Review-Zugang ist keine Mitgliedschaft: er endet mit dem
			// Review, nicht durch den Owner (ErrNotFound).
			var role string
			err := tx.QueryRow(ctx,
				`SELECT role FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid AND review_id IS NULL`,
				kbID, userID).Scan(&role)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("RemoveMember: classify: %w", err)
			}
			return ErrOwnerImmutable
		}
		if err := forgetFiltersIfUnreachable(ctx, tx, kbID, userID); err != nil {
			return fmt.Errorf("RemoveMember: %w", err)
		}
		return nil
	})
}

// TransferOwner moves ownership in one transaction: the current owner is
// demoted to admin (so a transfer never silently revokes access) and the target
// is promoted. The owner mirror on knowledge_bases.user_id follows via trigger.
func (s *PGStore) TransferOwner(ctx context.Context, kbID, newOwnerID string) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Reihenfolge zwingend: erst den alten Owner herabstufen, sonst
		// verletzt der zweite Schritt kb_members_owner_uniq.
		if _, err := tx.Exec(ctx,
			`UPDATE kb_members SET role = 'admin' WHERE kb_id = $1::uuid AND role = 'owner'`,
			kbID); err != nil {
			return fmt.Errorf("TransferOwner: demote previous owner: %w", err)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO kb_members (kb_id, user_id, role)
			VALUES ($1::uuid, $2::uuid, 'owner')
			ON CONFLICT (kb_id, user_id) DO UPDATE SET role = 'owner', joined_public = false, review_id = NULL, expires_at = NULL`,
			kbID, newOwnerID)
		if err != nil {
			return fmt.Errorf("TransferOwner: promote new owner: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// JoinedKB is the answer to a join: the caller's effective role on the
// topic and whether they hold a membership (always true after a join).
type JoinedKB struct {
	KBID   string `json:"kbId"`
	KBName string `json:"kbName"`
	Role   string `json:"role"`
	Joined bool   `json:"joined"`
}

// JoinPublicKB holds the KB row through the insert so unpublishing cannot
// miss a self-join that was approved while the topic was still public.
//
// A system admin or superadmin joins like everyone else and gets the same
// 'view' row; kbaccess.ResolveRole keeps their rung above it, so Role in the
// reply is their effective role (admin, owner), not the row's.
//
// An expert review's temporary view access (review_id; expired or not) is no
// self-join and no grant: joining turns it into the self-join, so the
// membership no longer ends with the review (or is already over) but, like
// any self-join, with the topic's publication. Review grants live on private
// topics and a direct publication ends them, so this only meets leftovers.
func (s *PGStore) JoinPublicKB(ctx context.Context, kbID, userID, sysRole string) (JoinedKB, error) {
	var joined JoinedKB
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id::text, name FROM knowledge_bases
			WHERE id = $1::uuid AND visibility = 'public' AND is_published
			FOR SHARE`, kbID).Scan(&joined.KBID, &joined.KBName)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotJoinable
		}
		if err != nil {
			return fmt.Errorf("JoinPublicKB: load topic: %w", err)
		}

		tag, err := tx.Exec(ctx, `
			INSERT INTO kb_members (kb_id, user_id, role, joined_public)
			VALUES ($1::uuid, $2::uuid, 'view', true)
			ON CONFLICT (kb_id, user_id) DO UPDATE
			    SET role = 'view', joined_public = true, review_id = NULL, expires_at = NULL, created_by = NULL
			    WHERE kb_members.review_id IS NOT NULL`, kbID, userID)
		if err != nil {
			return fmt.Errorf("JoinPublicKB: grant membership: %w", err)
		}
		joined.Joined = true
		member := kbaccess.RoleView
		if tag.RowsAffected() == 0 {
			if err := tx.QueryRow(ctx, `
				SELECT role FROM kb_members WHERE kb_id = $1::uuid AND user_id = $2::uuid`,
				kbID, userID).Scan(&member); err != nil {
				return fmt.Errorf("JoinPublicKB: read existing role: %w", err)
			}
		}
		// Shared plays no part on a public KB (its rung is IsGlobal's).
		joined.Role = kbaccess.EffectiveRole(&kbaccess.KnowledgeBase{IsGlobal: true, IsPublished: true}, sysRole, member)
		return nil
	})
	return joined, err
}

// LeaveKB only removes chats when the member requests it; keeping them
// takes a role on the KB after leaving (ErrKeepChatsUnavailable, nothing
// changed otherwise). Guard the DELETE
// itself because a concurrent ownership transfer may have promoted the member.
// An expert review's access that has expired is no membership
// (kbaccess.ActiveMemberSQL): there is nothing to leave (ErrNotAMember), and
// the hourly sweep deletes the row.
func (s *PGStore) LeaveKB(ctx context.Context, kbID, userID string, deleteChats bool) (int, error) {
	var deleted int
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`DELETE FROM kb_members m
			 WHERE m.kb_id = $1::uuid AND m.user_id = $2::uuid AND m.role <> 'owner'
			   AND m.review_id IS NULL AND `+kbaccess.ActiveMemberSQL("m"),
			kbID, userID)
		if err != nil {
			return fmt.Errorf("LeaveKB: delete membership: %w", err)
		}
		if tag.RowsAffected() == 0 {
			// Entweder gab es keine Zeile, oder es war die Owner-Zeile. Ein
			// Folge-SELECT unterscheidet das fuer eine brauchbare Fehlermeldung
			// (siehe RemoveMember).
			var role string
			err := tx.QueryRow(ctx,
				`SELECT m.role FROM kb_members m WHERE m.kb_id = $1::uuid AND m.user_id = $2::uuid AND `+kbaccess.ActiveMemberSQL("m"),
				kbID, userID).Scan(&role)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotAMember
			}
			if err != nil {
				return fmt.Errorf("LeaveKB: classify: %w", err)
			}
			return ErrOwnerImmutable
		}
		if !deleteChats {
			// Kept chats are only listed where the KB is visible (the
			// chat history joins kbaccess.VisibleKBsCTE): without a role
			// after leaving they would vanish and never be cleaned up.
			reachable, err := reachableWithoutMembership(ctx, tx, kbID, userID)
			if err != nil {
				return fmt.Errorf("LeaveKB: %w", err)
			}
			if !reachable {
				return ErrKeepChatsUnavailable
			}
		}
		if deleteChats {
			// The agent chat's ADK sessions and runs (app 'agentchat', id /
			// thread_id = chat id, no FK to chats) go with the chats.
			if _, err := tx.Exec(ctx,
				`DELETE FROM adk_sessions WHERE app_name = 'agentchat' AND id IN
				   (SELECT id::text FROM chats WHERE kb_id = $1::uuid AND user_id = $2::uuid)`, kbID, userID); err != nil {
				return fmt.Errorf("LeaveKB: delete agent sessions: %w", err)
			}
			if _, err := tx.Exec(ctx,
				`DELETE FROM agent_runs WHERE app_name = 'agentchat' AND thread_id IN
				   (SELECT id::text FROM chats WHERE kb_id = $1::uuid AND user_id = $2::uuid)`, kbID, userID); err != nil {
				return fmt.Errorf("LeaveKB: delete agent runs: %w", err)
			}
			chatTag, err := tx.Exec(ctx,
				`DELETE FROM chats WHERE kb_id = $1::uuid AND user_id = $2::uuid`, kbID, userID)
			if err != nil {
				return fmt.Errorf("LeaveKB: delete chats: %w", err)
			}
			deleted = int(chatTag.RowsAffected())
		}

		if err := forgetFiltersIfUnreachable(ctx, tx, kbID, userID); err != nil {
			return fmt.Errorf("LeaveKB: %w", err)
		}

		return nil
	})
	return deleted, err
}

// forgetFiltersIfUnreachable drops userID's favorite and category links on
// kbID (kbfilters.ForgetKB) when, with their kb_members row already deleted in
// tx, they no longer resolve to any role on the KB (reachableWithoutMembership).
// A published public KB still grants view, so the star there survives a leave
// or a removal; a private or staged KB does not, so it goes.
func forgetFiltersIfUnreachable(ctx context.Context, tx pgx.Tx, kbID, userID string) error {
	reachable, err := reachableWithoutMembership(ctx, tx, kbID, userID)
	if err != nil || reachable {
		return err
	}
	return kbfilters.ForgetKB(ctx, tx, userID, kbID)
}

// reachableWithoutMembership reports whether userID resolves to a role on
// kbID without a kb_members row. The decision is the real ladder —
// kbaccess.ReachableWithoutMembership, which leaves out a system admin's
// rung on a shared KB — fed from the KB and user rows read inside tx, not a
// SQL copy of it. Shared is therefore not loaded. No row for the pair (KB or user
// vanished concurrently) means there is nothing left to see: false.
func reachableWithoutMembership(ctx context.Context, tx pgx.Tx, kbID, userID string) (bool, error) {
	var (
		kb      kbaccess.KnowledgeBase
		sysRole string
	)
	err := tx.QueryRow(ctx, `
		SELECT kb.id::text, (kb.visibility = 'public'), kb.is_published, u.role
		FROM knowledge_bases kb, users u
		WHERE kb.id = $1::uuid AND u.id = $2::uuid`, kbID, userID).
		Scan(&kb.ID, &kb.IsGlobal, &kb.IsPublished, &sysRole)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("read KB and user: %w", err)
	}
	return kbaccess.ReachableWithoutMembership(&kb, sysRole), nil
}

// CountOwnChats backs the leave-confirmation dialog, which names how many chats
// the user is about to lose.
func (s *PGStore) CountOwnChats(ctx context.Context, kbID, userID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx,
		`SELECT COUNT(*)::int FROM chats WHERE kb_id = $1::uuid AND user_id = $2::uuid`,
		kbID, userID).Scan(&n)
	return n, err
}
