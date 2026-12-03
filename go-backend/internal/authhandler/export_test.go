package authhandler

// SetLDAPAuthenticator replaces the directory bind, so tests in the external
// test package can log in against a fake directory.
func (h *Handler) SetLDAPAuthenticator(f func(username, password string, cfg LDAPConfig) *LDAPResult) {
	h.ldapAuth = f
}
