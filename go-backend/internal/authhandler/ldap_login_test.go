package authhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/users"
)

// fakeLDAPStore keeps users in memory with the constraints the users table
// and PGStore have: a unique username (case-sensitive, like
// users_username_unique), a unique non-null external_id
// (users_external_id_unique_idx) reported as the unique violation Postgres
// sends, and CreateLDAPUser's refusal of a name taken in any letter case.
type fakeLDAPStore struct {
	rows   []*users.UserRow
	nextID int

	// beforeWrite runs before CreateLDAPUser and BindLDAPIdentity write, to
	// stage a concurrent login or admin action.
	beforeWrite func(s *fakeLDAPStore)
	// syncDisabled makes SyncProfile report the row as disabled meanwhile.
	syncDisabled bool
	// disableOnRead disables the row when GetUserByID reads it: an admin
	// disabled the account after the lookup, the profile unchanged.
	disableOnRead bool
	creates       int
	binds         []string // row ids BindLDAPIdentity wrote
}

var _ Store = (*fakeLDAPStore)(nil)

var errUnique = &pgconn.PgError{Code: "23505"}

func (s *fakeLDAPStore) add(u users.UserRow) *users.UserRow {
	row := u
	if row.ID == "" {
		s.nextID++
		row.ID = fmt.Sprintf("u-%d", s.nextID)
	}
	s.rows = append(s.rows, &row)
	return &row
}

func (s *fakeLDAPStore) byID(id string) *users.UserRow {
	for _, u := range s.rows {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (s *fakeLDAPStore) GetUserByUsername(_ context.Context, username string) (*users.UserRow, error) {
	for _, u := range s.rows {
		if u.Username == username {
			return u, nil
		}
	}
	return nil, nil
}

func (s *fakeLDAPStore) GetUserByID(_ context.Context, id string) (*users.UserRow, error) {
	u := s.byID(id)
	if u != nil && s.disableOnRead {
		now := time.Now()
		u.DisabledAt = &now
	}
	return u, nil
}

func (s *fakeLDAPStore) GetUsersByUsername(ctx context.Context, username string) ([]*users.UserRow, error) {
	return s.GetUsersByUsernames(ctx, []string{username})
}

func (s *fakeLDAPStore) GetUsersByUsernames(_ context.Context, names []string) ([]*users.UserRow, error) {
	var out []*users.UserRow
	for _, u := range s.rows {
		for _, n := range names {
			if strings.EqualFold(u.Username, n) {
				out = append(out, u)
				break
			}
		}
	}
	return out, nil
}

func (s *fakeLDAPStore) GetUserByExternalID(_ context.Context, externalID string) (*users.UserRow, error) {
	for _, u := range s.rows {
		if u.ExternalID != nil && *u.ExternalID == externalID {
			return u, nil
		}
	}
	return nil, nil
}

func (s *fakeLDAPStore) holdsExternalID(id string) bool {
	u, _ := s.GetUserByExternalID(context.Background(), id)
	return u != nil
}

func (s *fakeLDAPStore) BindLDAPIdentity(_ context.Context, userID, ldapID string) (*users.UserRow, error) {
	if s.beforeWrite != nil {
		s.beforeWrite(s)
	}
	if s.holdsExternalID(ldapID) {
		return nil, errUnique
	}
	u := s.byID(userID)
	if u == nil || u.AuthMethod != users.AuthMethodLDAP || u.ExternalID != nil {
		return nil, nil
	}
	id := ldapID
	u.ExternalID = &id
	s.binds = append(s.binds, userID)
	cp := *u
	return &cp, nil
}

func (s *fakeLDAPStore) CreateUser(_ context.Context, data users.UserCreate) (*users.UserRow, error) {
	if u, _ := s.GetUserByUsername(context.Background(), data.Username); u != nil {
		return nil, errUnique
	}
	if data.ExternalID != nil && s.holdsExternalID(*data.ExternalID) {
		return nil, errUnique
	}
	return s.add(users.UserRow{
		Username: data.Username, AuthMethod: data.AuthMethod, Role: data.Role,
		FirstName: data.FirstName, LastName: data.LastName, Email: data.Email,
		ExternalID: data.ExternalID,
	}), nil
}

func (s *fakeLDAPStore) CreateLDAPUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error) {
	s.creates++
	if s.beforeWrite != nil {
		s.beforeWrite(s)
	}
	if taken, _ := s.GetUsersByUsername(ctx, data.Username); len(taken) > 0 {
		return nil, ErrUsernameTaken
	}
	return s.CreateUser(ctx, data)
}

func (s *fakeLDAPStore) GetActiveAuthProviders(context.Context) ([]adminproviders.AuthProviderRow, error) {
	return []adminproviders.AuthProviderRow{{ID: "ldap-1", Type: "ldap", Config: json.RawMessage(`{"url":"ldap://fake"}`), IsActive: true}}, nil
}

func (s *fakeLDAPStore) ApplyPendingInvites(context.Context, string, string) error { return nil }

func (s *fakeLDAPStore) SyncProfile(_ context.Context, userID string, _ ProviderProfile) (*users.UserRow, error) {
	if !s.syncDisabled {
		return nil, nil
	}
	u := s.byID(userID)
	now := time.Now()
	u.DisabledAt = &now
	cp := *u
	return &cp, nil
}

const (
	idJDoe  = "ldap:6e1b8f2c-0d3a-4c8e-9f11-2b7a3c4d5e6f"
	idOther = "ldap:aaaaaaaa-0000-0000-0000-000000000001"
)

func strp(s string) *string { return &s }

// Oracle: the issue's rules and the reviews' —
//   - the row holding the entry's stable id is the account under every alias
//     and keeps its username;
//   - otherwise: a disabled ldap row without an id reached by the typed
//     name or any alias refuses (403) and is left unbound; a row bound to an
//     ldap id reached by any name refuses; the id is written only onto the
//     enabled legacy row of the TYPED name; a legacy row reached only by an
//     alias, or two legacy rows, refuse (an admin reconciles); a non-ldap row
//     of the typed name or two case variants refuse; else one row with the
//     id is provisioned;
//   - a configured id attribute without a value, a multi-valued id or too
//     many aliases refuse; without an id the same name checks apply.
func TestResolveLDAPUser(t *testing.T) {
	disabled := time.Now()
	aliases := []string{"jdoe", "jdoe@uni-giessen.de"}
	tooMany := make([]string, maxAliases+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("alias%d", i)
	}
	type want struct {
		refusal  ldapRefusal
		userID   string // the accepted row; "" = do not check
		external string // the accepted row's external_id afterwards
		creates  int
		boundTo  string // the row the id is written onto, "" = none
	}
	cases := []struct {
		name  string
		rows  []users.UserRow
		typed string
		res   LDAPResult
		want  want
	}{
		{
			name:  "alias resolves to the id row and keeps its username",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idJDoe)}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapAccepted, userID: "a", external: idJDoe},
		},
		{
			name:  "id row disabled stays refused under an alias",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idJDoe), DisabledAt: &disabled}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name: "disabled legacy row of another alias refuses too",
			rows: []users.UserRow{
				{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idJDoe)},
				{ID: "b", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", DisabledAt: &disabled},
			},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name: "enabled legacy row of an alias is left alone",
			rows: []users.UserRow{
				{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idJDoe)},
				{ID: "b", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap"},
			},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapAccepted, userID: "a", external: idJDoe},
		},
		{
			name:  "id on a non-ldap row is never taken over",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "oidc", ExternalID: strp(idJDoe)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe},
			want: want{refusal: ldapRefusedGeneric},
		},
		{
			name:  "legacy row of the typed name is backfilled",
			rows:  []users.UserRow{{ID: "a", Username: "JDoe", AuthMethod: "ldap"}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapAccepted, userID: "a", external: idJDoe, boundTo: "a"},
		},
		{
			name:  "legacy row reached only by an alias is neither bound nor duplicated",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap"}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "alias-first login with a disabled legacy row refuses, unbound",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", DisabledAt: &disabled}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name:  "disabled legacy row of the typed name refuses, unbound",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", DisabledAt: &disabled}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name: "two legacy rows are ambiguous",
			rows: []users.UserRow{
				{ID: "a", Username: "jdoe", AuthMethod: "ldap"},
				{ID: "b", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap"},
			},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "typed name bound to another id refuses",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idOther)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "alias bound to another id refuses instead of provisioning",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", ExternalID: strp(idOther)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "local account of the typed name is not taken over",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "local"}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe},
			want: want{refusal: ldapRefusedGeneric},
		},
		{
			name:  "local account of an alias is ignored",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe@uni-giessen.de", AuthMethod: "local"}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapAccepted, external: idJDoe, creates: 1},
		},
		{
			name:  "first login provisions a row holding the id",
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: aliases},
			want: want{refusal: ldapAccepted, external: idJDoe, creates: 1},
		},
		{
			name:  "configured id attribute without a value refuses",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap"}},
			typed: "jdoe", res: LDAPResult{IDRequired: true},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "multi-valued id attribute refuses",
			typed: "jdoe", res: LDAPResult{StableIDErr: errLDAPIDMultiValued},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "more aliases than checked refuses",
			typed: "jdoe", res: LDAPResult{StableID: idJDoe, Aliases: tooMany},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "no stable id: typed name bound to an id refuses",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", ExternalID: strp(idOther)}},
			typed: "JDOE", res: LDAPResult{},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "no stable id: alias bound to an id refuses",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", ExternalID: strp(idOther)}},
			typed: "jdoe", res: LDAPResult{Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name: "no stable id: disabled legacy alias row refuses",
			rows: []users.UserRow{
				{ID: "a", Username: "jdoe", AuthMethod: "ldap"},
				{ID: "b", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", DisabledAt: &disabled},
			},
			typed: "jdoe", res: LDAPResult{Aliases: aliases},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name:  "no stable id: legacy row reached only by an alias refuses",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap"}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{Aliases: aliases},
			want: want{refusal: ldapRefusedQuiet},
		},
		{
			name:  "no stable id: the typed name's legacy row is the account",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap"}},
			typed: "JDOE", res: LDAPResult{Aliases: aliases},
			want: want{refusal: ldapAccepted, userID: "a"},
		},
		{
			name: "no stable id: case variants are ambiguous",
			rows: []users.UserRow{
				{ID: "a", Username: "jdoe", AuthMethod: "ldap"},
				{ID: "b", Username: "JDoe", AuthMethod: "ldap"},
			},
			typed: "jdoe", res: LDAPResult{},
			want: want{refusal: ldapRefusedGeneric},
		},
		{
			name:  "no stable id: disabled stays refused",
			rows:  []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", DisabledAt: &disabled}},
			typed: "jdoe", res: LDAPResult{},
			want: want{refusal: ldapRefusedDisabled},
		},
		{
			name:  "no stable id: provisions without one",
			typed: "jdoe", res: LDAPResult{Aliases: aliases},
			want: want{refusal: ldapAccepted, creates: 1},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeLDAPStore{}
			for _, r := range tc.rows {
				store.add(r)
			}
			before := len(store.rows)
			res := tc.res
			res.Success = true
			got, err := resolveLDAPUser(context.Background(), store, tc.typed, &res)
			if err != nil {
				t.Fatalf("resolveLDAPUser: %v", err)
			}
			if got.refusal != tc.want.refusal {
				t.Fatalf("refusal = %d (%s), want %d", got.refusal, got.reason, tc.want.refusal)
			}
			if store.creates != tc.want.creates || len(store.rows) != before+tc.want.creates {
				t.Fatalf("creates = %d (rows %d→%d), want %d", store.creates, before, len(store.rows), tc.want.creates)
			}
			if wantBound := tc.want.boundTo; (wantBound == "") != (len(store.binds) == 0) || (wantBound != "" && store.binds[0] != wantBound) {
				t.Fatalf("id written onto %v, want %q", store.binds, wantBound)
			}
			if tc.want.refusal != ldapAccepted {
				return
			}
			if tc.want.userID != "" && got.user.ID != tc.want.userID {
				t.Fatalf("user = %s, want %s", got.user.ID, tc.want.userID)
			}
			ext := ""
			if got.user.ExternalID != nil {
				ext = *got.user.ExternalID
			}
			if ext != tc.want.external {
				t.Fatalf("external_id = %q, want %q", ext, tc.want.external)
			}
			if got.provisioned {
				if got.user.Username != tc.typed || got.user.AuthMethod != users.AuthMethodLDAP {
					t.Fatalf("provisioned %+v, want an ldap row named %q", got.user, tc.typed)
				}
			} else if got.user.Username != findRow(tc.rows, got.user.ID).Username {
				t.Fatalf("login renamed the account to %q", got.user.Username)
			}
		})
	}
}

func findRow(rows []users.UserRow, id string) users.UserRow {
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	return users.UserRow{}
}

// Oracle: when a concurrent login or admin action changes the rows between
// the lookup and the write, the unique index (or the provisioning recheck)
// refuses the losing write and the login takes what holds the id now —
// never a second account; a row disabled meanwhile stays refused.
func TestResolveLDAPUser_Concurrent(t *testing.T) {
	ctx := context.Background()
	res := func() *LDAPResult { return &LDAPResult{Success: true, StableID: idJDoe} }

	t.Run("provision lost to the other alias", func(t *testing.T) {
		store := &fakeLDAPStore{}
		store.beforeWrite = func(s *fakeLDAPStore) {
			s.beforeWrite = nil
			s.add(users.UserRow{ID: "winner", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", ExternalID: strp(idJDoe)})
		}
		got, err := resolveLDAPUser(ctx, store, "jdoe", res())
		if err != nil || got.refusal != ldapAccepted || got.user.ID != "winner" || got.provisioned {
			t.Fatalf("got %+v, %v; want the winner's row", got, err)
		}
		if len(store.rows) != 1 {
			t.Fatalf("rows = %d, want 1", len(store.rows))
		}
	})

	t.Run("case variant provisioned meanwhile", func(t *testing.T) {
		store := &fakeLDAPStore{}
		store.beforeWrite = func(s *fakeLDAPStore) {
			s.beforeWrite = nil
			s.add(users.UserRow{ID: "other", Username: "JDoe", AuthMethod: "ldap", ExternalID: strp(idOther)})
		}
		got, err := resolveLDAPUser(ctx, store, "jdoe", res())
		if err != nil || got.refusal != ldapRefusedQuiet {
			t.Fatalf("got %+v, %v; want a quiet refusal", got, err)
		}
		if len(store.rows) != 1 {
			t.Fatalf("rows = %d, want 1 (no case-variant duplicate)", len(store.rows))
		}
	})

	t.Run("backfill lost to the other alias", func(t *testing.T) {
		store := &fakeLDAPStore{}
		store.add(users.UserRow{ID: "legacy", Username: "jdoe", AuthMethod: "ldap"})
		store.beforeWrite = func(s *fakeLDAPStore) {
			s.beforeWrite = nil
			s.add(users.UserRow{ID: "winner", Username: "jdoe@uni-giessen.de", AuthMethod: "ldap", ExternalID: strp(idJDoe)})
		}
		got, err := resolveLDAPUser(ctx, store, "jdoe", res())
		if err != nil || got.refusal != ldapAccepted || got.user.ID != "winner" {
			t.Fatalf("got %+v, %v; want the winner's row", got, err)
		}
	})

	t.Run("disabled between lookup and backfill", func(t *testing.T) {
		store := &fakeLDAPStore{}
		store.add(users.UserRow{ID: "legacy", Username: "jdoe", AuthMethod: "ldap"})
		store.beforeWrite = func(s *fakeLDAPStore) {
			s.beforeWrite = nil
			now := time.Now()
			s.byID("legacy").DisabledAt = &now
		}
		got, err := resolveLDAPUser(ctx, store, "jdoe", res())
		if err != nil || got.refusal != ldapRefusedDisabled {
			t.Fatalf("got %+v, %v; want a disabled refusal", got, err)
		}
	})
}

// Oracle: the HTTP contract — an alias of a known entry logs in to the same
// account (200, stored username in the token response); a disabled account
// answers 403 account_disabled, also when disabled while the login ran (the
// final decision is made on a fresh read); a username bound to another
// entry answers the generic 401, like an entry without a required id, and
// neither counts as a failed login.
func TestLogin_LDAPStableID(t *testing.T) {
	disabled := time.Now()
	cases := []struct {
		name         string
		rows         []users.UserRow
		typed        string
		res          LDAPResult
		syncDisabled bool
		readDisabled bool
		status       int
		code         string
		username     string
		failures     int
	}{
		{name: "alias", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: strp(idJDoe)}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe}, status: http.StatusOK, username: "jdoe"},
		{name: "disabled", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: strp(idJDoe), DisabledAt: &disabled}},
			typed: "jdoe@uni-giessen.de", res: LDAPResult{StableID: idJDoe}, status: http.StatusForbidden, code: "account_disabled"},
		{name: "disabled while logging in", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: strp(idJDoe)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe}, syncDisabled: true, status: http.StatusForbidden, code: "account_disabled"},
		{name: "disabled after the lookup, profile unchanged", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: strp(idJDoe)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe}, readDisabled: true, status: http.StatusForbidden, code: "account_disabled"},
		{name: "bound to another entry", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user", ExternalID: strp(idOther)}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe}, status: http.StatusUnauthorized},
		{name: "local account", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "local", Role: "user"}},
			typed: "jdoe", res: LDAPResult{StableID: idJDoe}, status: http.StatusUnauthorized, failures: 1},
		{name: "required id missing", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user"}},
			typed: "jdoe", res: LDAPResult{IDRequired: true}, status: http.StatusUnauthorized},
		{name: "no stable id", rows: []users.UserRow{{ID: "a", Username: "jdoe", AuthMethod: "ldap", Role: "user"}},
			typed: "jdoe", res: LDAPResult{}, status: http.StatusOK, username: "jdoe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeLDAPStore{syncDisabled: tc.syncDisabled, disableOnRead: tc.readDisabled}
			for _, r := range tc.rows {
				store.add(r)
			}
			h := NewHandler(store, "test-secret-key", auth.NewBlacklist(nil, false))
			rec := &failureCounter{}
			h.SetFailureRecorders(rec)
			var gotCfg LDAPConfig
			h.ldapAuth = func(_, _ string, cfg LDAPConfig) *LDAPResult {
				gotCfg = cfg
				res := tc.res
				res.Success = true
				return &res
			}
			body := fmt.Sprintf(`{"username":%q,"password":"directory-pw"}`, tc.typed)
			rr := httptest.NewRecorder()
			h.Login(rr, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body)))
			if rr.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tc.status, rr.Body.String())
			}
			if gotCfg.ProviderID != "ldap-1" {
				t.Fatalf("the bind got provider id %q, want ldap-1", gotCfg.ProviderID)
			}
			var resp struct {
				Code string `json:"code"`
				User struct {
					Username string `json:"username"`
				} `json:"user"`
			}
			_ = json.Unmarshal(rr.Body.Bytes(), &resp)
			if resp.Code != tc.code || resp.User.Username != tc.username {
				t.Fatalf("code=%q username=%q, want %q %q", resp.Code, resp.User.Username, tc.code, tc.username)
			}
			if rec.n != tc.failures {
				t.Fatalf("recorded failures = %d, want %d", rec.n, tc.failures)
			}
		})
	}
}

type failureCounter struct{ n int }

func (c *failureCounter) RecordFailure(*http.Request) { c.n++ }
