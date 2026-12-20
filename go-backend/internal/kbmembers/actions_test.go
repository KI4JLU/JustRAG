package kbmembers_test

import (
	"errors"
	"testing"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/kbaccess"
	"github.com/justrag/go-backend/internal/kbmembers"
)

// Oracle: a caller without an HTTP request gets the routes' checks and
// notifications: ownership is never granted, a refused change reaches neither
// store nor notifier, and the given actor is the one reported.
func TestMemberActionsWithoutRequest(t *testing.T) {
	ctx := t.Context()
	store, pending, n := &mockStore{role: kbaccess.RoleView}, &mockPending{}, &recordingNotifier{}
	h := kbmembers.NewHandler(store, pending)
	h.SetNotifier(n)

	var pe *httputil.PublicError
	if err := h.ChangeRole(ctx, "kb-1", "user-2", kbaccess.RoleOwner, "admin-1"); !errors.As(err, &pe) || pe.Status != 400 {
		t.Errorf("grant owner: %v", err)
	}
	if _, err := h.Invite(ctx, "kb-1", []string{"carol"}, kbaccess.RoleOwner, "admin-1"); !errors.As(err, &pe) || pe.Status != 400 {
		t.Errorf("invite owner: %v", err)
	}
	if store.setRoleCall || len(store.addCalls) != 0 || len(pending.upserted) != 0 || len(n.calls)+len(n.changed) != 0 {
		t.Fatal("a refused change had an effect")
	}

	if err := h.ChangeRole(ctx, "kb-1", "user-2", kbaccess.RoleEdit, "admin-1"); err != nil {
		t.Fatal(err)
	}
	if len(n.changed) != 1 || n.changed[0] != "kb-1/user-2/admin-1/view>edit" {
		t.Errorf("role change reported as %v", n.changed)
	}
	if err := h.Remove(ctx, "kb-1", "user-2", "admin-1"); err != nil {
		t.Fatal(err)
	}
	if len(n.removed) != 1 || n.removed[0] != "kb-1/user-2/admin-1/view/Topic" {
		t.Errorf("removal reported as %v", n.removed)
	}
}
