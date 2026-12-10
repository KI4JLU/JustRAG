//go:build integration

package kbmembers_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kbmembers"
)

// Oracle: PermanentRole's doc — an expert review's temporary view access,
// active or expired, is no permanent membership; SetRole (the grant
// BulkInvite and /members use) turns it into one, clearing the tie.
func TestPermanentRoleIgnoresReviewGrants(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbmembers.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())
	owner := insertUser(t, pool, "pr-owner-"+suffix)
	kbID := insertKB(t, pool, owner, false, false)

	var proposal string
	if err := mustQueryRow(t, pool, `INSERT INTO kb_publication_proposals (kb_id, proposed_by, status)
		VALUES ($1::uuid, $2::uuid, 'review_requested') RETURNING id::text`, kbID, owner).Scan(&proposal); err != nil {
		t.Fatal(err)
	}
	grant := func(user, due string) {
		t.Helper()
		var review string
		if err := mustQueryRow(t, pool, `INSERT INTO kb_publication_reviews (proposal_id, reviewer_id, due_at, granted_access)
			VALUES ($1::uuid, $2::uuid, now() + $3::interval, true) RETURNING id::text`, proposal, user, due).Scan(&review); err != nil {
			t.Fatal(err)
		}
		mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, review_id, expires_at)
			VALUES ($1::uuid, $2::uuid, 'view', $3::uuid, now() + $4::interval)`, kbID, user, review, due)
	}
	active := insertUser(t, pool, "pr-active-"+suffix)
	expired := insertUser(t, pool, "pr-expired-"+suffix)
	grant(active, "1 day")
	grant(expired, "-1 minute")

	for name, user := range map[string]string{"active": active, "expired": expired} {
		if _, err := store.PermanentRole(ctx, kbID, user); !errors.Is(err, kbmembers.ErrNotFound) {
			t.Errorf("%s review grant: PermanentRole err = %v, want ErrNotFound", name, err)
		}
	}
	if r, err := store.PermanentRole(ctx, kbID, owner); err != nil || r != "owner" {
		t.Errorf("owner: PermanentRole = %q, %v", r, err)
	}

	if err := store.SetRole(ctx, kbID, active, "edit", owner); err != nil {
		t.Fatal(err)
	}
	if r, err := store.PermanentRole(ctx, kbID, active); err != nil || r != "edit" {
		t.Errorf("after SetRole: PermanentRole = %q, %v; want edit", r, err)
	}
}
