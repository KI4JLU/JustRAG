package authhandler

import (
	"context"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/users"
)

// racedSyncStore's profile write returns the row as a change committed
// between the login's check and the write left it.
type racedSyncStore struct {
	fakeOIDCStore
	after *users.UserRow
}

func (s *racedSyncStore) SyncProfile(context.Context, string, ProviderProfile) (*users.UserRow, error) {
	return s.after, nil
}

// TestSyncProfile_KeepsCheckedAuthorization: an admin disabled and promoted
// the account between the login's check and its profile write. Oracle: the
// login goes on with what it checked — role, auth method, disabled state and
// session generation of the checked row — so its token carries the old
// generation and the middleware refuses it; only names and e-mail come from
// the write.
func TestSyncProfile_KeepsCheckedAuthorization(t *testing.T) {
	str := func(s string) *string { return &s }
	disabled := time.Now()
	checked := &users.UserRow{
		ID: "u-1", Username: "jdoe", Role: "user", AuthMethod: "oidc", ExternalID: str("sub-1"),
		FirstName: str("Jane"), SessionVersion: 4,
	}
	after := &users.UserRow{
		ID: "u-1", Username: "jdoe", Role: "admin", AuthMethod: "oidc", ExternalID: str("sub-1"),
		FirstName: str("Janet"), Email: str("janet@example.org"), SessionVersion: 6, DisabledAt: &disabled,
	}
	store := &racedSyncStore{fakeOIDCStore: fakeOIDCStore{byExternalID: map[string]*users.UserRow{"sub-1": checked}}, after: after}

	for name, got := range map[string]func() (*users.UserRow, error){
		"helper": func() (*users.UserRow, error) {
			return syncProfile(context.Background(), store, checked, ProviderProfile{FirstName: "Janet"}), nil
		},
		"oidc login": func() (*users.UserRow, error) {
			return resolveOIDCUser(context.Background(), store, oidcClaims{Sub: "sub-1", GivenName: "Janet"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			u, err := got()
			if err != nil {
				t.Fatal(err)
			}
			if u.Role != "user" || u.SessionVersion != 4 || u.DisabledAt != nil || u.AuthMethod != "oidc" {
				t.Errorf("authorization = role %s, generation %d, disabled %v, method %s; want the checked user, 4, nil, oidc",
					u.Role, u.SessionVersion, u.DisabledAt, u.AuthMethod)
			}
			if u.FirstName == nil || *u.FirstName != "Janet" || u.Email == nil || *u.Email != "janet@example.org" {
				t.Errorf("profile = %v %v, want the written Janet, janet@example.org", u.FirstName, u.Email)
			}
		})
	}
}
