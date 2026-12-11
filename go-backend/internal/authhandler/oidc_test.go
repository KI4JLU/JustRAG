package authhandler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/users"
)

// fakeOIDCStore is a minimal in-memory OIDCStore for exercising
// resolveOIDCUser's three-branch match. Methods unrelated to the test path
// (CreateUser-by-username, GetActiveAuthProviders, GetUserByUsername,
// GetActiveOIDCProvider) are stubbed.
type fakeOIDCStore struct {
	byExternalID map[string]*users.UserRow
	byUsername   map[string][]*users.UserRow
	linked       []*users.UserRow
	created      []users.UserCreate
	nextID       int

	getExternalErr error
	getUsernameErr error
	linkErr        error
	linkGuarded    bool // LinkUserExternalID reports the guarded UPDATE matching no row
	createErr      error
	// raceCreate, when set, runs on each CreateUser call before it inserts;
	// a non-nil error is returned instead (a concurrent login won).
	raceCreate func(f *fakeOIDCStore, data users.UserCreate) error
	// lateExternal joins byExternalID after the first lookup by subject (a
	// concurrent login committing in between).
	lateExternal    map[string]*users.UserRow
	externalLookups int

	appliedInvitesFor string
	synced            []ProviderProfile
	syncErr           error

	provider *adminproviders.AuthProviderRow // the active OIDC provider, nil = none
}

func (f *fakeOIDCStore) GetUserByUsername(ctx context.Context, username string) (*users.UserRow, error) {
	return nil, nil
}

func (f *fakeOIDCStore) CreateUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.raceCreate != nil {
		if err := f.raceCreate(f, data); err != nil {
			return nil, err
		}
	}
	f.created = append(f.created, data)
	f.nextID++
	row := &users.UserRow{
		ID:         "new-" + idStr(f.nextID),
		Username:   data.Username,
		AuthMethod: data.AuthMethod,
		Email:      data.Email,
		Role:       data.Role,
		ExternalID: data.ExternalID,
		CreatedAt:  time.Now(),
	}
	return row, nil
}

func (f *fakeOIDCStore) GetActiveAuthProviders(ctx context.Context) ([]adminproviders.AuthProviderRow, error) {
	return nil, nil
}

func (f *fakeOIDCStore) GetActiveOIDCProvider(ctx context.Context) (*adminproviders.AuthProviderRow, error) {
	return f.provider, nil
}

func (f *fakeOIDCStore) GetUserByExternalID(ctx context.Context, externalID string) (*users.UserRow, error) {
	if f.getExternalErr != nil {
		return nil, f.getExternalErr
	}
	if f.externalLookups++; f.externalLookups > 1 && f.lateExternal[externalID] != nil {
		return f.lateExternal[externalID], nil
	}
	return f.byExternalID[externalID], nil
}

func (f *fakeOIDCStore) BindLDAPIdentity(context.Context, string, string) (*users.UserRow, error) {
	return nil, errors.New("fakeOIDCStore: BindLDAPIdentity not expected on the OIDC path")
}

func (f *fakeOIDCStore) GetUsersByUsernames(context.Context, []string) ([]*users.UserRow, error) {
	return nil, errors.New("fakeOIDCStore: GetUsersByUsernames not expected on the OIDC path")
}

func (f *fakeOIDCStore) CreateLDAPUser(context.Context, users.UserCreate) (*users.UserRow, error) {
	return nil, errors.New("fakeOIDCStore: CreateLDAPUser not expected on the OIDC path")
}

func (f *fakeOIDCStore) GetUsersByUsername(ctx context.Context, username string) ([]*users.UserRow, error) {
	if f.getUsernameErr != nil {
		return nil, f.getUsernameErr
	}
	return f.byUsername[strings.ToLower(username)], nil
}

func (f *fakeOIDCStore) EndSessions(ctx context.Context, userID string) error {
	return nil
}

func (f *fakeOIDCStore) LinkUserExternalID(ctx context.Context, userID, externalID string) (*users.UserRow, error) {
	if f.linkErr != nil {
		return nil, f.linkErr
	}
	if f.linkGuarded {
		return nil, nil
	}
	for _, list := range f.byUsername {
		for _, u := range list {
			if u.ID == userID {
				u.ExternalID = &externalID
				u.AuthMethod = "oidc"
				f.linked = append(f.linked, u)
				return u, nil
			}
		}
	}
	return nil, errors.New("user not found in fake store")
}

// SyncProfile mirrors PGStore.SyncProfile on the rows the fake knows: only
// non-empty values overwrite; (nil, nil) when nothing changed.
func (f *fakeOIDCStore) GetUserByID(_ context.Context, id string) (*users.UserRow, error) {
	for _, u := range f.byExternalID {
		if u.ID == id {
			return u, nil
		}
	}
	for _, us := range f.byUsername {
		for _, u := range us {
			if u.ID == id {
				return u, nil
			}
		}
	}
	return nil, nil
}

func (f *fakeOIDCStore) SyncProfile(_ context.Context, userID string, p ProviderProfile) (*users.UserRow, error) {
	f.synced = append(f.synced, p)
	if f.syncErr != nil {
		return nil, f.syncErr
	}
	var row *users.UserRow
	for _, u := range f.byExternalID {
		if u.ID == userID {
			row = u
		}
	}
	for _, list := range f.byUsername {
		for _, u := range list {
			if u.ID == userID {
				row = u
			}
		}
	}
	if row == nil {
		return nil, nil
	}
	cp := *row
	changed := false
	set := func(dst **string, v string) {
		if v != "" && (*dst == nil || **dst != v) {
			*dst = &v
			changed = true
		}
	}
	set(&cp.FirstName, p.FirstName)
	set(&cp.LastName, p.LastName)
	set(&cp.Email, p.Email)
	if !changed {
		return nil, nil
	}
	return &cp, nil
}

func (f *fakeOIDCStore) ApplyPendingInvites(_ context.Context, _ string, username string) error {
	f.appliedInvitesFor = username
	return nil
}

func idStr(i int) string {
	const digits = "0123456789"
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{digits[i%10]}, b...)
		i /= 10
	}
	return string(b)
}

func sampleClaims() oidcClaims {
	return oidcClaims{
		Sub:           "sub-123",
		Email:         "alice@example.com",
		EmailVerified: true,
		GivenName:     "Alice",
		FamilyName:    "Liddell",
		PreferredUN:   "alice",
	}
}

// Branch 1: external_id already mapped -> return as-is, no link/create.
func TestResolveOIDCUser_ByExternalID(t *testing.T) {
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{
			"sub-123": {ID: "u-1", Username: "alice", AuthMethod: "oidc"},
		},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != "u-1" {
		t.Fatalf("expected u-1, got %s", got.ID)
	}
	if len(store.created) != 0 || len(store.linked) != 0 {
		t.Fatalf("steady-state lookup must not create or link (created=%d linked=%d)", len(store.created), len(store.linked))
	}
}

// Branch 2: LDAP→OIDC migration — single preferred_username match, link
// preserves users.id (and survives an email change at the IdP).
func TestResolveOIDCUser_LinksExistingByUsername(t *testing.T) {
	existing := &users.UserRow{ID: "u-42", Username: "alice", AuthMethod: "ldap", Role: "user", Email: ptr("alice.old@example.com")}
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername: map[string][]*users.UserRow{
			"alice": {existing},
		},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != "u-42" {
		t.Fatalf("expected the linked row's id u-42, got %s", got.ID)
	}
	if got.AuthMethod != "oidc" {
		t.Fatalf("expected auth_method=oidc after link, got %s", got.AuthMethod)
	}
	if got.ExternalID == nil || *got.ExternalID != "sub-123" {
		t.Fatalf("expected external_id=sub-123 after link, got %v", got.ExternalID)
	}
	if len(store.created) != 0 {
		t.Fatalf("link branch must not create a new user, got %d", len(store.created))
	}
}

// Branch 3: no match -> create new OIDC-provisioned user with external_id set.
func TestResolveOIDCUser_CreatesNewUser(t *testing.T) {
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername:   map[string][]*users.UserRow{},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.AuthMethod != "oidc" {
		t.Fatalf("expected auth_method=oidc, got %s", got.AuthMethod)
	}
	if len(store.created) != 1 {
		t.Fatalf("expected 1 user created, got %d", len(store.created))
	}
	created := store.created[0]
	if created.ExternalID == nil || *created.ExternalID != "sub-123" {
		t.Fatalf("expected external_id=sub-123 in CreateUser arg, got %v", created.ExternalID)
	}
	if created.Username != "alice" {
		t.Fatalf("expected username from preferred_username=alice, got %s", created.Username)
	}
}

// Username conflict: >1 rows share the username -> fail closed (no link, no create).
func TestResolveOIDCUser_FailsClosedOnUsernameConflict(t *testing.T) {
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername: map[string][]*users.UserRow{
			"alice": {
				{ID: "u-1", Username: "alice"},
				{ID: "u-2", Username: "Alice"},
			},
		},
	}
	_, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err == nil {
		t.Fatalf("expected fail-closed error on username conflict")
	}
	if !strings.Contains(err.Error(), "oidc_username_conflict") {
		t.Fatalf("expected oidc_username_conflict in error, got %v", err)
	}
	if len(store.created) != 0 || len(store.linked) != 0 {
		t.Fatalf("conflict must not create or link (created=%d linked=%d)", len(store.created), len(store.linked))
	}
}

// Username derivation falls back to email local part when preferred_username is
// empty. With preferred_username missing, the link branch is skipped entirely
// (no email-fallback match) so this also creates a brand-new user.
func TestResolveOIDCUser_FallsBackToEmailLocalPart(t *testing.T) {
	claims := sampleClaims()
	claims.PreferredUN = ""

	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername:   map[string][]*users.UserRow{},
	}
	_, err := resolveOIDCUser(context.Background(), store, claims)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.created[0].Username != "alice" {
		t.Fatalf("expected fallback username=alice from email local part, got %s", store.created[0].Username)
	}
}

func ptr(s string) *string { return &s }

// Oracle: an ldap row's directory id ("ldap:" + value) is no OIDC subject —
// the LDAP→OIDC link replaces it like an empty external_id, while an oidc
// row's sub still blocks the link.
func TestResolveOIDCUser_LinksLDAPRowWithDirectoryID(t *testing.T) {
	existing := &users.UserRow{ID: "u-42", Username: "alice", AuthMethod: "ldap", Role: "user", ExternalID: ptr("ldap:6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f")}
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername:   map[string][]*users.UserRow{"alice": {existing}},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != "u-42" || got.ExternalID == nil || *got.ExternalID != "sub-123" || got.AuthMethod != "oidc" {
		t.Fatalf("want u-42 linked to sub-123, got %+v", got)
	}
}

// Oracle: external_id holds LDAP ids too; a subject equal to one must not
// log in to that ldap account (nor create a second one).
func TestResolveOIDCUser_SubMatchingLDAPIDIsRefused(t *testing.T) {
	claims := sampleClaims()
	claims.Sub = "ldap:6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f"
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{claims.Sub: {ID: "u-7", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: &claims.Sub}},
		byUsername:   map[string][]*users.UserRow{},
	}
	got, err := resolveOIDCUser(context.Background(), store, claims)
	if !errors.Is(err, ErrOIDCLinkRefused) || got != nil {
		t.Fatalf("want ErrOIDCLinkRefused, got user=%v err=%v", got, err)
	}
	if len(store.created) != 0 || len(store.linked) != 0 {
		t.Fatalf("refusal must neither create nor link (created=%d linked=%d)", len(store.created), len(store.linked))
	}
}

// Branch 2 must never hand an IdP identity an account it cannot prove it
// owns. A preferred_username is chosen by whoever runs the IdP (or, with
// self-service rename, by its users), so the link is refused for local
// accounts (the LDAP path refuses those too), for admin/superadmin rows, and
// for rows already linked to another sub — and nothing is created instead.
func TestResolveOIDCUser_RefusesUnsafeUsernameLinks(t *testing.T) {
	other := "sub-someone-else"
	disabledAt := time.Now()
	cases := map[string]*users.UserRow{
		"local account":  {ID: "u-1", Username: "alice", AuthMethod: "local", Role: "user"},
		"admin account":  {ID: "u-2", Username: "alice", AuthMethod: "ldap", Role: "admin"},
		"superadmin":     {ID: "u-3", Username: "alice", AuthMethod: "oidc", Role: "superadmin"},
		"already linked": {ID: "u-4", Username: "alice", AuthMethod: "oidc", Role: "user", ExternalID: &other},
		// A refused login must not rewrite a disabled LDAP account's login
		// method: after an enable its LDAP login would fail.
		"disabled": {ID: "u-5", Username: "alice", AuthMethod: "ldap", Role: "user", DisabledAt: &disabledAt},
	}
	for name, row := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeOIDCStore{
				byExternalID: map[string]*users.UserRow{},
				byUsername:   map[string][]*users.UserRow{"alice": {row}},
			}
			got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
			if !errors.Is(err, ErrOIDCLinkRefused) {
				t.Fatalf("want ErrOIDCLinkRefused, got user=%v err=%v", got, err)
			}
			if len(store.linked) != 0 || len(store.created) != 0 {
				t.Fatalf("refused link must neither link nor create (linked=%d created=%d)", len(store.linked), len(store.created))
			}
		})
	}
}

// The SQL guard in LinkUserExternalID is the real gate (it also covers a row
// changed between the lookup and the UPDATE); a guarded no-op must surface as
// a refusal, not as a nil user or a fresh account.
func TestResolveOIDCUser_GuardedLinkIsRefused(t *testing.T) {
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		byUsername: map[string][]*users.UserRow{
			"alice": {{ID: "u-5", Username: "alice", AuthMethod: "ldap", Role: "user"}},
		},
		linkGuarded: true,
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if !errors.Is(err, ErrOIDCLinkRefused) || got != nil {
		t.Fatalf("want ErrOIDCLinkRefused and no user, got user=%v err=%v", got, err)
	}
	if len(store.created) != 0 {
		t.Fatalf("guarded link must not fall through to create, got %d", len(store.created))
	}
}

// Oracle: an existing account takes the provider's current name and e-mail
// on every login (here: steady state by external_id, and the LDAP→OIDC
// link); a claim the provider leaves out never clears a stored value; a
// failing sync never blocks the login.
func TestResolveOIDCUser_SyncsProfile(t *testing.T) {
	ctx := context.Background()
	stale := &users.UserRow{ID: "u-1", Username: "alice", AuthMethod: "oidc", FirstName: ptr("Ali"), Email: ptr("old@example.com")}
	store := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{"sub-123": stale}}
	got, err := resolveOIDCUser(ctx, store, sampleClaims())
	if err != nil {
		t.Fatal(err)
	}
	if deref(got.FirstName) != "Alice" || deref(got.LastName) != "Liddell" || deref(got.Email) != "alice@example.com" {
		t.Fatalf("steady state not synced: %s %s %s", deref(got.FirstName), deref(got.LastName), deref(got.Email))
	}

	// Only an e-mail claim: the stored names stay.
	sparse := oidcClaims{Sub: "sub-123", Email: "new@example.com", EmailVerified: true}
	got, err = resolveOIDCUser(ctx, store, sparse)
	if err != nil {
		t.Fatal(err)
	}
	if deref(got.FirstName) != "Ali" || deref(got.Email) != "new@example.com" {
		t.Fatalf("sparse claims: first %q email %q", deref(got.FirstName), deref(got.Email))
	}

	existing := &users.UserRow{ID: "u-42", Username: "alice", AuthMethod: "ldap", Role: "user", Email: ptr("alice.old@example.com")}
	link := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{}, byUsername: map[string][]*users.UserRow{"alice": {existing}}}
	got, err = resolveOIDCUser(ctx, link, sampleClaims())
	if err != nil || got.ID != "u-42" || deref(got.Email) != "alice@example.com" || deref(got.LastName) != "Liddell" {
		t.Fatalf("linked account not synced: %+v %v", got, err)
	}

	failing := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{"sub-123": stale}, syncErr: errors.New("db down")}
	got, err = resolveOIDCUser(ctx, failing, sampleClaims())
	if err != nil || got.ID != "u-1" {
		t.Fatalf("sync failure blocked the login: %+v %v", got, err)
	}
}

// Oracle: given/family name win; without them "name" splits at the first
// space; values are trimmed.
func TestOIDCClaimsProfile(t *testing.T) {
	cases := []struct {
		c    oidcClaims
		want ProviderProfile
	}{
		{oidcClaims{GivenName: " Ada ", FamilyName: "Lovelace", Name: "x y", Email: " a@b.de "}, ProviderProfile{"Ada", "Lovelace", "a@b.de"}},
		{oidcClaims{Name: "Grace Brewster Hopper"}, ProviderProfile{"Grace", "Brewster Hopper", ""}},
		{oidcClaims{Name: "Cher"}, ProviderProfile{"Cher", "", ""}},
		{oidcClaims{}, ProviderProfile{}},
	}
	for _, c := range cases {
		if got := c.c.profile(); got != c.want {
			t.Errorf("%+v: got %+v, want %+v", c.c, got, c.want)
		}
	}
}

// Oracle: the OIDC hand-off carries the profile fields the app shows.
func TestAppendAuthFragmentLeavesOutProfile(t *testing.T) {
	u := &users.UserRow{ID: "u-1", Username: "alice", Role: "user", AuthMethod: "oidc", FirstName: ptr("Alice"), LastName: ptr("Liddell"), Email: ptr("alice@example.com")}
	target := appendAuthFragment("/", "tok", u)
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(target, "/#oidc="))
	if err != nil {
		t.Fatalf("fragment %q: %v", target, err)
	}
	var got loginResponse
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := userPayload{ID: "u-1", Username: "alice", Role: "user", AuthMethod: "oidc"}
	if got.Token != "tok" || got.User != want {
		t.Fatalf("payload = %+v", got)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Oracle: a login that loses to a concurrent write accepts only its own
// subject's row. The same person gets the row the other login created; a
// row that just appeared under the name (another person's case variant, an
// LDAP first login) is refused and never linked.
func TestResolveOIDCUser_LostProvisioningRace(t *testing.T) {
	t.Run("same subject", func(t *testing.T) {
		winner := &users.UserRow{ID: "u-w", Username: "alice", AuthMethod: "oidc", ExternalID: ptr("sub-123")}
		store := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{}, byUsername: map[string][]*users.UserRow{}}
		store.raceCreate = func(f *fakeOIDCStore, _ users.UserCreate) error {
			f.byExternalID["sub-123"], f.byUsername["alice"] = winner, []*users.UserRow{winner}
			return ErrUsernameTaken
		}
		got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
		if err != nil || got.ID != "u-w" {
			t.Fatalf("got %v, %v; want the winner's row", got, err)
		}
		if len(store.created) != 0 {
			t.Fatalf("created %d rows, want 0", len(store.created))
		}
	})
	for _, other := range []*users.UserRow{
		{ID: "u-o", Username: "Alice", AuthMethod: "oidc", Role: "user", ExternalID: ptr("sub-other")},
		{ID: "u-l", Username: "alice", AuthMethod: "ldap", Role: "user", ExternalID: ptr("ldap:0a1b")},
	} {
		t.Run("name taken by "+other.AuthMethod+" row", func(t *testing.T) {
			store := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{}, byUsername: map[string][]*users.UserRow{}}
			store.raceCreate = func(f *fakeOIDCStore, _ users.UserCreate) error {
				f.byUsername["alice"] = []*users.UserRow{other}
				return ErrUsernameTaken
			}
			_, err := resolveOIDCUser(context.Background(), store, sampleClaims())
			if !errors.Is(err, ErrOIDCLinkRefused) {
				t.Fatalf("err = %v, want ErrOIDCLinkRefused", err)
			}
			if len(store.created) != 0 || len(store.linked) != 0 {
				t.Fatalf("created %d, linked %d; want neither", len(store.created), len(store.linked))
			}
		})
	}
}

// Oracle: when this subject's row commits between the lookup by subject and
// the lookup by username, the login gets that row instead of a refusal for
// an account "already linked to another subject".
func TestResolveOIDCUser_SubjectRowAppearsBetweenLookups(t *testing.T) {
	winner := &users.UserRow{ID: "u-w", Username: "alice", AuthMethod: "oidc", Role: "user", ExternalID: ptr("sub-123")}
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		lateExternal: map[string]*users.UserRow{"sub-123": winner},
		byUsername:   map[string][]*users.UserRow{"alice": {winner}},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil || got.ID != "u-w" {
		t.Fatalf("got %v, %v; want the subject's row", got, err)
	}
	if len(store.created) != 0 || len(store.linked) != 0 {
		t.Fatalf("created %d, linked %d; want neither", len(store.created), len(store.linked))
	}
}

// Oracle: when two logins of one subject link the same legacy row, the one
// whose guarded link matches no row gets the row the other one linked.
func TestResolveOIDCUser_LostLinkRace(t *testing.T) {
	legacy := &users.UserRow{ID: "u-42", Username: "alice", AuthMethod: "ldap", Role: "user"}
	linked := &users.UserRow{ID: "u-42", Username: "alice", AuthMethod: "oidc", Role: "user", ExternalID: ptr("sub-123")}
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		lateExternal: map[string]*users.UserRow{"sub-123": linked},
		byUsername:   map[string][]*users.UserRow{"alice": {legacy}},
		linkGuarded:  true,
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if err != nil || got.ID != "u-42" || got.AuthMethod != "oidc" {
		t.Fatalf("got %v, %v; want the row the other login linked", got, err)
	}
}

// Oracle: an ordinary refusal (not a lost race) is final: the subject is not
// looked up again, so a row of that subject appearing meanwhile does not
// turn the refusal into a login.
func TestResolveOIDCUser_RefusalIsNotRetried(t *testing.T) {
	admin := &users.UserRow{ID: "u-a", Username: "alice", AuthMethod: "ldap", Role: "admin"}
	store := &fakeOIDCStore{
		byExternalID: map[string]*users.UserRow{},
		lateExternal: map[string]*users.UserRow{"sub-123": {ID: "u-w", Username: "alice2", AuthMethod: "oidc", ExternalID: ptr("sub-123")}},
		byUsername:   map[string][]*users.UserRow{"alice": {admin}},
	}
	got, err := resolveOIDCUser(context.Background(), store, sampleClaims())
	if !errors.Is(err, ErrOIDCLinkRefused) || got != nil {
		t.Fatalf("got %v, %v; want a refusal", got, err)
	}
	if store.externalLookups != 1 {
		t.Fatalf("%d lookups by subject, want 1", store.externalLookups)
	}
}

// Oracle: every refusal carries ErrOIDCLinkRefused, also an ambiguous
// username and a subject row that vanished again before the re-read.
func TestResolveOIDCUser_RefusalsCarrySentinel(t *testing.T) {
	ambiguous := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{}, byUsername: map[string][]*users.UserRow{
		"alice": {{ID: "u-1", Username: "alice"}, {ID: "u-2", Username: "Alice"}},
	}}
	if _, err := resolveOIDCUser(context.Background(), ambiguous, sampleClaims()); !errors.Is(err, ErrOIDCLinkRefused) {
		t.Fatalf("ambiguous username: err = %v, want ErrOIDCLinkRefused", err)
	}
	vanished := &fakeOIDCStore{byExternalID: map[string]*users.UserRow{}, byUsername: map[string][]*users.UserRow{
		"alice": {{ID: "u-w", Username: "alice", AuthMethod: "oidc", ExternalID: ptr("sub-123")}},
	}}
	if _, err := resolveOIDCUser(context.Background(), vanished, sampleClaims()); !errors.Is(err, ErrOIDCLinkRefused) {
		t.Fatalf("vanished subject row: err = %v, want ErrOIDCLinkRefused", err)
	}
}
