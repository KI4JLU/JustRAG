//go:build integration

package kbmembers_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbmembers"
)

// Oracle: kbaccess.TemporaryMemberSQL and PermanentRole's doc — a self-join
// and an expert review's temporary view access, active or expired, are no
// permanent membership; SetRole (the grant PUT /members uses) turns one into
// a permanent grant, clearing the markers.
func TestPermanentRoleIgnoresTemporaryMembers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbmembers.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())
	owner := insertUser(t, pool, "pr-owner-"+suffix)
	kbID := insertKB(t, pool, owner, false, false)
	proposal := insertProposal(t, pool, kbID)

	active := insertUser(t, pool, "pr-active-"+suffix)
	expired := insertUser(t, pool, "pr-expired-"+suffix)
	joined := insertUser(t, pool, "pr-joined-"+suffix)
	insertReviewGrant(t, pool, proposal, kbID, active, "1 day")
	insertReviewGrant(t, pool, proposal, kbID, expired, "-1 minute")
	mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, joined_public)
		VALUES ($1::uuid, $2::uuid, 'view', true)`, kbID, joined)

	for name, user := range map[string]string{"active review": active, "expired review": expired, "self-join": joined} {
		if _, err := store.PermanentRole(ctx, kbID, user); !errors.Is(err, kbmembers.ErrNotFound) {
			t.Errorf("%s: PermanentRole err = %v, want ErrNotFound", name, err)
		}
	}
	if r, err := store.PermanentRole(ctx, kbID, owner); err != nil || r != "owner" {
		t.Errorf("owner: PermanentRole = %q, %v", r, err)
	}

	for _, user := range []string{active, joined} {
		if err := store.SetRole(ctx, kbID, user, "edit", owner); err != nil {
			t.Fatal(err)
		}
		if r, err := store.PermanentRole(ctx, kbID, user); err != nil || r != "edit" {
			t.Errorf("after SetRole: PermanentRole = %q, %v; want edit", r, err)
		}
		if s := memberState(t, pool, kbID, user); s != "edit/granted/permanent" {
			t.Errorf("after SetRole: row = %s, want edit/granted/permanent", s)
		}
	}
}

// Oracle: AddMember's doc — it writes for no row and for a temporary one
// (self-join, active or expired review access), leaving a permanent grant
// with both markers cleared, and leaves an explicit grant and the owner
// alone.
func TestAddMemberOverTemporaryMembers(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := kbmembers.NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())
	owner := insertUser(t, pool, "am-owner-"+suffix)
	kbID := insertKB(t, pool, owner, false, false)
	proposal := insertProposal(t, pool, kbID)

	for _, tc := range []struct {
		name      string
		setup     func(user string)
		wantWrite bool
		wantState string
	}{
		{"no row", func(string) {}, true, "edit/granted/permanent"},
		{"self-join", func(user string) {
			mustExec(t, pool, `INSERT INTO kb_members (kb_id, user_id, role, joined_public)
				VALUES ($1::uuid, $2::uuid, 'view', true)`, kbID, user)
		}, true, "edit/granted/permanent"},
		{"active review", func(user string) { insertReviewGrant(t, pool, proposal, kbID, user, "1 day") }, true, "edit/granted/permanent"},
		{"expired review", func(user string) { insertReviewGrant(t, pool, proposal, kbID, user, "-1 minute") }, true, "edit/granted/permanent"},
		{"explicit view grant", func(user string) {
			if err := store.SetRole(ctx, kbID, user, kbaccess.RoleView, owner); err != nil {
				t.Fatal(err)
			}
		}, false, "view/granted/permanent"},
	} {
		user := insertUser(t, pool, "am-"+tc.name+"-"+suffix)
		tc.setup(user)
		wrote, err := store.AddMember(ctx, kbID, user, kbaccess.RoleEdit, owner)
		if err != nil || wrote != tc.wantWrite {
			t.Errorf("%s: AddMember = %v, %v, want %v", tc.name, wrote, err, tc.wantWrite)
		}
		if s := memberState(t, pool, kbID, user); s != tc.wantState {
			t.Errorf("%s: row = %s, want %s", tc.name, s, tc.wantState)
		}
	}
	if wrote, err := store.AddMember(ctx, kbID, owner, kbaccess.RoleView, owner); err != nil || wrote {
		t.Errorf("owner: AddMember = %v, %v, want no write", wrote, err)
	}
	if s := memberState(t, pool, kbID, owner); s != "owner/granted/permanent" {
		t.Errorf("owner row = %s, want owner/granted/permanent", s)
	}
}
