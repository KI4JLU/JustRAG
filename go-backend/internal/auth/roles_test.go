package auth_test

import (
	"testing"

	"github.com/justrag/go-backend/internal/auth"
)

// Oracle: the role-change rule — admins manage users and api-users, admin
// and superadmin accounts only a superadmin; nobody assigns superadmin.
func TestCanManageAccount(t *testing.T) {
	cases := []struct {
		viewer, target string
		want           bool
	}{
		{auth.RoleAdmin, auth.RoleUser, true},
		{auth.RoleAdmin, auth.RoleAPIUser, true},
		{auth.RoleAdmin, auth.RoleAdmin, false},
		{auth.RoleAdmin, auth.RoleSuperAdmin, false},
		{auth.RoleSuperAdmin, auth.RoleAdmin, true},
		{auth.RoleSuperAdmin, auth.RoleSuperAdmin, true},
		{auth.RoleUser, auth.RoleUser, false},
		{auth.RoleAPIUser, auth.RoleUser, false},
	}
	for _, tc := range cases {
		if got := auth.CanManageAccount(tc.viewer, tc.target); got != tc.want {
			t.Errorf("auth.CanManageAccount(%s, %s) = %v, want %v", tc.viewer, tc.target, got, tc.want)
		}
	}
	for _, viewer := range []string{auth.RoleAdmin, auth.RoleSuperAdmin, auth.RoleUser} {
		for _, r := range auth.AssignableRoles(viewer) {
			if r == auth.RoleSuperAdmin {
				t.Errorf("%s may assign superadmin", viewer)
			}
		}
	}
	if len(auth.AssignableRoles(auth.RoleUser)) != 0 {
		t.Error("a user may assign roles")
	}
}
