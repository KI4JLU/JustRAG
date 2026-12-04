package authhandler

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/users"
)

// ErrUsernameTaken is CreateLDAPUser's and CreateUser's refusal: the
// username exists already in some letter case.
var ErrUsernameTaken = errors.New("username taken")

// ldapRefusal is why an LDAP login with valid credentials gets no session.
type ldapRefusal int

const (
	ldapAccepted ldapRefusal = iota
	// ldapRefusedGeneric answers like wrong credentials (401) and counts as a
	// failed login: the typed name is ambiguous, or its account is not an
	// LDAP one.
	ldapRefusedGeneric
	// ldapRefusedQuiet answers 401 too, without counting a failure: the
	// credentials were right, but the accounts the entry's names reach do not
	// fit it (bound to another entry, a legacy account an admin has to
	// reconcile), or the entry gives no usable id where one is needed. The
	// log names the reason; the response does not.
	ldapRefusedQuiet
	// ldapRefusedDisabled answers 403 account_disabled.
	ldapRefusedDisabled
)

// ldapResolution is the account an LDAP login resolves to, or why it is
// refused. user is the refused account for ldapRefusedDisabled (for the log).
type ldapResolution struct {
	user        *users.UserRow
	refusal     ldapRefusal
	reason      string // log reason of a refusal
	provisioned bool   // user was created by this login
}

func ldapAccept(u *users.UserRow) ldapResolution { return ldapResolution{user: u} }

func ldapRefuse(r ldapRefusal, reason string, u *users.UserRow) ldapResolution {
	return ldapResolution{refusal: r, reason: reason, user: u}
}

// legacyLDAPRow reports whether u is an ldap account without a stable id:
// one from before stable ids.
func legacyLDAPRow(u *users.UserRow) bool {
	return u.AuthMethod == users.AuthMethodLDAP && u.ExternalID == nil
}

// boundLDAPRow reports whether u holds an LDAP entry's stable id.
func boundLDAPRow(u *users.UserRow) bool {
	return u.ExternalID != nil && IsLDAPExternalID(*u.ExternalID)
}

// resolveLDAPUser maps a successful directory bind to a users row.
//
// With a stable id (res.StableID), the row holding it is the account under
// every name; its stored username is kept (a login under another alias
// never renames it). Without such a row — and without a stable id at all —
// resolveLDAPByNames decides from the typed username and the entry's
// aliases. A configured id attribute without a value, a multi-valued id and
// an entry with more than maxAliases names are refused.
//
// Throughout, a non-ldap row is never taken over and a disabled account
// stays refused under every name.
func resolveLDAPUser(ctx context.Context, store Store, username string, res *LDAPResult) (ldapResolution, error) {
	switch {
	case res.StableIDErr != nil:
		return ldapRefuse(ldapRefusedQuiet, "ldap_id_multi_valued", nil), nil
	case res.StableID == "" && res.IDRequired:
		return ldapRefuse(ldapRefusedQuiet, "ldap_id_missing", nil), nil
	case len(res.Aliases) > maxAliases:
		return ldapRefuse(ldapRefusedQuiet, "too_many_aliases", nil), nil
	}

	typed, err := store.GetUsersByUsername(ctx, username)
	if err != nil {
		return ldapResolution{}, fmt.Errorf("lookup by username: %w", err)
	}
	var aliased []*users.UserRow
	if len(res.Aliases) > 0 {
		if aliased, err = store.GetUsersByUsernames(ctx, res.Aliases); err != nil {
			return ldapResolution{}, fmt.Errorf("lookup by aliases: %w", err)
		}
	}

	if res.StableID != "" {
		byID, err := store.GetUserByExternalID(ctx, res.StableID)
		if err != nil {
			return ldapResolution{}, fmt.Errorf("lookup by ldap id: %w", err)
		}
		if byID != nil {
			return ldapIdentityRow(byID, typed, aliased), nil
		}
	}
	return resolveLDAPByNames(ctx, store, username, res, typed, aliased)
}

// ldapIdentityRow decides a login whose stable id has a row. A disabled
// ldap row without an id reached by one of the entry's names is most likely
// the same person's older account, so it refuses the login too: disabling
// one account must not leave the person a way in.
func ldapIdentityRow(byID *users.UserRow, typed, aliased []*users.UserRow) ldapResolution {
	if byID.AuthMethod != users.AuthMethodLDAP {
		return ldapRefuse(ldapRefusedGeneric, "ldap_id_on_non_ldap_account", byID)
	}
	if byID.DisabledAt != nil {
		return ldapRefuse(ldapRefusedDisabled, "account_disabled", byID)
	}
	if d := disabledLegacyRow(typed, aliased); d != nil {
		return ldapRefuse(ldapRefusedDisabled, "legacy_alias_account_disabled", d)
	}
	return ldapAccept(byID)
}

// disabledLegacyRow returns a disabled ldap row without an id among rows.
func disabledLegacyRow(lists ...[]*users.UserRow) *users.UserRow {
	for _, rows := range lists {
		for _, r := range rows {
			if legacyLDAPRow(r) && r.DisabledAt != nil {
				return r
			}
		}
	}
	return nil
}

// resolveLDAPByNames decides a login no row holds the stable id of (or that
// has none), from typed — the rows of the typed username, which the
// provider's login filter just authenticated — and aliased — the rows of the
// entry's other names. The rules are kept simple on purpose:
//   - a disabled ldap row without an id among either refuses (403), and is
//     left as it is;
//   - an ldap row bound to an id among either refuses: it belongs to another
//     entry, or to this one under an id attribute since changed;
//   - two rows of the typed username (letter case) or a non-ldap one refuse;
//   - an enabled ldap row without an id of the typed username is the
//     account, and with a stable id the id is written onto it (backfill) —
//     unless an alias reaches another such row (ambiguous);
//   - no row of the typed username but such a row of an alias refuses: an
//     admin reconciles it (renames the row to the name people log in with),
//     rather than the login binding a row it reached only by an alias or
//     provisioning a second account;
//   - otherwise a new row with the typed username is provisioned.
//
// Every refusal but the disabled one answers like wrong credentials; the log
// names the reason.
func resolveLDAPByNames(ctx context.Context, store Store, username string, res *LDAPResult, typed, aliased []*users.UserRow) (ldapResolution, error) {
	if d := disabledLegacyRow(typed, aliased); d != nil {
		return ldapRefuse(ldapRefusedDisabled, "legacy_account_disabled", d), nil
	}
	for _, rows := range [][]*users.UserRow{typed, aliased} {
		for _, r := range rows {
			if boundLDAPRow(r) {
				return ldapRefuse(ldapRefusedQuiet, "name_bound_to_other_ldap_id", r), nil
			}
		}
	}
	if len(typed) > 1 {
		return ldapRefuse(ldapRefusedGeneric, "username_ambiguous", nil), nil
	}
	var own *users.UserRow
	if len(typed) == 1 {
		own = typed[0]
		if own.AuthMethod != users.AuthMethodLDAP {
			// Never let a directory login inherit a local or OIDC account.
			return ldapRefuse(ldapRefusedGeneric, "auth_method_mismatch", own), nil
		}
	}
	for _, r := range aliased {
		if legacyLDAPRow(r) && (own == nil || r.ID != own.ID) {
			return ldapRefuse(ldapRefusedQuiet, "legacy_alias_account_needs_admin", r), nil
		}
	}

	if own != nil {
		if res.StableID == "" {
			return ldapAccept(own), nil
		}
		bound, err := store.BindLDAPIdentity(ctx, own.ID, res.StableID)
		if err != nil && !pgxutil.IsUniqueViolation(err) {
			return ldapResolution{}, fmt.Errorf("adopt legacy ldap row: %w", err)
		}
		if err != nil || bound == nil {
			// A concurrent login bound the id first, or the row changed since
			// it was read: whatever holds the id now decides.
			return ldapAfterRace(ctx, store, res.StableID, typed, aliased)
		}
		if bound.DisabledAt != nil {
			// Disabled between the lookup and the bind.
			return ldapRefuse(ldapRefusedDisabled, "account_disabled", bound), nil
		}
		return ldapAccept(bound), nil
	}

	created, err := store.CreateLDAPUser(ctx, ldapUserCreate(username, res))
	if err != nil {
		if !errors.Is(err, ErrUsernameTaken) && !pgxutil.IsUniqueViolation(err) {
			return ldapResolution{}, fmt.Errorf("provision ldap user: %w", err)
		}
		if res.StableID == "" {
			return ldapRefuse(ldapRefusedQuiet, "username_taken_concurrently", nil), nil
		}
		// A concurrent login provisioned the id (or took the username).
		return ldapAfterRace(ctx, store, res.StableID, typed, aliased)
	}
	return ldapResolution{user: created, provisioned: true}, nil
}

// ldapAfterRace re-reads the row holding id after a write lost to a
// concurrent login; none means the username went to another entry.
func ldapAfterRace(ctx context.Context, store Store, id string, typed, aliased []*users.UserRow) (ldapResolution, error) {
	byID, err := store.GetUserByExternalID(ctx, id)
	if err != nil {
		return ldapResolution{}, fmt.Errorf("lookup by ldap id: %w", err)
	}
	if byID == nil {
		return ldapRefuse(ldapRefusedQuiet, "username_taken_concurrently", nil), nil
	}
	return ldapIdentityRow(byID, typed, aliased), nil
}

// ldapUserCreate is the row a first LDAP login provisions.
func ldapUserCreate(username string, res *LDAPResult) users.UserCreate {
	opt := func(s string) *string {
		if s = strings.TrimSpace(s); s == "" {
			return nil
		}
		return &s
	}
	var ext *string
	if res.StableID != "" {
		id := res.StableID
		ext = &id
	}
	return users.UserCreate{
		Username:     username,
		PasswordHash: "$ldap$provisioned",
		AuthMethod:   users.AuthMethodLDAP,
		FirstName:    opt(res.FirstName),
		LastName:     opt(res.LastName),
		Email:        opt(res.Email),
		Role:         "user",
		ExternalID:   ext,
	}
}
