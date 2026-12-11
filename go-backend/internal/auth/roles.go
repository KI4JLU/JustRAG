package auth

// Role constants centralise the role string literals used across the codebase.
// Handlers, middleware, and stores should refer to these instead of bare
// string literals so a typo turns into a compile-time error.
const (
	RoleUser       = "user"
	RoleAdmin      = "admin"
	RoleSuperAdmin = "superadmin"
	RoleAPIUser    = "api-user"
)

// CanManageAccount reports whether a caller with viewerRole may change the
// account of a user with targetRole (role, password, name, disable): admins
// manage users and api-users, an admin or superadmin account is a
// superadmin's to manage.
func CanManageAccount(viewerRole, targetRole string) bool {
	if targetRole == RoleAdmin || targetRole == RoleSuperAdmin {
		return viewerRole == RoleSuperAdmin
	}
	return viewerRole == RoleAdmin || viewerRole == RoleSuperAdmin
}

// AssignableRoles returns the roles a caller with viewerRole may give an
// account. Nobody assigns superadmin through the API.
func AssignableRoles(viewerRole string) []string {
	switch viewerRole {
	case RoleSuperAdmin:
		return []string{RoleUser, RoleAPIUser, RoleAdmin}
	case RoleAdmin:
		return []string{RoleUser, RoleAPIUser}
	}
	return nil
}
