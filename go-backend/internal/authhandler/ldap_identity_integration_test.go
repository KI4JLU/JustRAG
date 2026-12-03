//go:build integration

// Integration tests for LDAP logins resolved by the entry's stable id, on the
// real users table (its unique username and external_id constraints) with a
// fake directory in place of the LDAP bind.

package authhandler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/users"
)

// ldapProviderStore is the real store with one active LDAP provider, so the
// tests need no auth_providers row (CI shares the database).
type ldapProviderStore struct{ *authhandler.PGStore }

func (ldapProviderStore) GetActiveAuthProviders(context.Context) ([]adminproviders.AuthProviderRow, error) {
	return []adminproviders.AuthProviderRow{{ID: "ldap-test", Type: "ldap", Name: "Test LDAP",
		Config: json.RawMessage(`{"url":"ldap://directory.invalid"}`), IsActive: true}}, nil
}

// fakeDirectory is one entry: every name its search filter accepts (uid
// and mail), which it also returns as the entry's aliases, and its stable
// id. Any password is right.
type fakeDirectory struct {
	names []string
	id    string
}

func (d fakeDirectory) bind(username, _ string, _ authhandler.LDAPConfig) *authhandler.LDAPResult {
	for _, n := range d.names {
		if strings.EqualFold(n, username) {
			return &authhandler.LDAPResult{Success: true, FirstName: "Jane", LastName: "Doe",
				StableID: d.id, Aliases: d.names}
		}
	}
	return &authhandler.LDAPResult{Success: false}
}

type ldapFixture struct {
	pool *pgxpool.Pool
	h    *authhandler.Handler
	dir  fakeDirectory
	uid  string // the person's uid, unique per test
	mail string // the person's mail alias
	id   string // the entry's stable id
}

func newLDAPFixture(t *testing.T) *ldapFixture {
	t.Helper()
	pool := testPool(t)
	sfx := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	f := &ldapFixture{
		pool: pool,
		uid:  "jd" + sfx,
		mail: "jd" + sfx + "@uni.example",
		id:   authhandler.LDAPExternalIDPrefix + uuid.NewString(),
	}
	f.dir = fakeDirectory{names: []string{f.uid, f.mail}, id: f.id}
	f.h = newHandler(ldapProviderStore{authhandler.NewStore(pool)})
	f.h.SetLDAPAuthenticator(f.dir.bind)
	t.Cleanup(func() {
		pool.Exec(context.Background(), //nolint:errcheck
			`DELETE FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2)) OR external_id = $3`, f.uid, f.mail, f.id)
	})
	return f
}

// login posts a login and returns the status, the error code and the user id.
func (f *ldapFixture) login(t *testing.T, username string) (status int, code, userID string) {
	t.Helper()
	rr := httptest.NewRecorder()
	body := fmt.Sprintf(`{"username":%q,"password":"directory-pw"}`, username)
	f.h.Login(rr, makeRequest(http.MethodPost, "/api/auth/login", body, ""))
	var resp struct {
		Code string `json:"code"`
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("login %s: decode %q: %v", username, rr.Body.String(), err)
	}
	return rr.Code, resp.Code, resp.User.ID
}

func (f *ldapFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// Oracle: the issue — a directory whose filter accepts uid and mail resolves
// both to one entry, so both aliases log in to one account. The account keeps
// the username of its first login; the alias does not rename it.
func TestLDAPLogin_AliasesShareOneAccount(t *testing.T) {
	f := newLDAPFixture(t)

	status, _, first := f.login(t, f.uid)
	if status != http.StatusOK {
		t.Fatalf("first login: status %d", status)
	}
	status, _, second := f.login(t, f.mail)
	if status != http.StatusOK {
		t.Fatalf("alias login: status %d", status)
	}
	if first != second {
		t.Fatalf("aliases got two accounts: %s and %s", first, second)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2)) OR external_id = $3`, f.uid, f.mail, f.id); n != 1 {
		t.Fatalf("rows for the person = %d, want 1", n)
	}
	var username, method string
	if err := f.pool.QueryRow(context.Background(), `SELECT username, auth_method FROM users WHERE external_id = $1`, f.id).
		Scan(&username, &method); err != nil {
		t.Fatalf("read account: %v", err)
	}
	if username != f.uid || method != "ldap" {
		t.Fatalf("account = %s/%s, want %s/ldap", username, method, f.uid)
	}
}

// Oracle: disabling the account blocks the person, whichever alias they
// type — 403 account_disabled, and no second account appears.
func TestLDAPLogin_DisabledUnderEveryAlias(t *testing.T) {
	f := newLDAPFixture(t)
	if status, _, _ := f.login(t, f.uid); status != http.StatusOK {
		t.Fatalf("first login: status %d", status)
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE users SET disabled_at = now() WHERE external_id = $1`, f.id); err != nil {
		t.Fatalf("disable: %v", err)
	}
	for _, alias := range []string{f.uid, f.mail, strings.ToUpper(f.mail)} {
		status, code, _ := f.login(t, alias)
		if status != http.StatusForbidden || code != "account_disabled" {
			t.Fatalf("login as %s: %d %q, want 403 account_disabled", alias, status, code)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2))`, f.uid, f.mail); n != 1 {
		t.Fatalf("rows for the person = %d, want 1", n)
	}
}

// Oracle: a username whose account belongs to another directory entry is
// neither used nor duplicated: the generic 401 (no collision disclosed), no
// row gets the new id, the existing row is unchanged. An id already held by a non-ldap
// row is not taken over either (401, nothing created).
func TestLDAPLogin_CollisionRefusesProvisioning(t *testing.T) {
	ctx := context.Background()

	t.Run("username bound to another entry", func(t *testing.T) {
		f := newLDAPFixture(t)
		other := authhandler.LDAPExternalIDPrefix + uuid.NewString()
		mustExec(t, f.pool, `INSERT INTO users (username, password_hash, auth_method, role, external_id)
			VALUES ($1, '$ldap$provisioned', 'ldap', 'user', $2)`, f.uid, other)
		t.Cleanup(func() { f.pool.Exec(ctx, `DELETE FROM users WHERE external_id = $1`, other) }) //nolint:errcheck

		status, code, _ := f.login(t, f.uid)
		if status != http.StatusUnauthorized || code != "" {
			t.Fatalf("login: %d %q, want the generic 401", status, code)
		}
		if n := f.count(t, `SELECT count(*) FROM users WHERE external_id = $1`, f.id); n != 0 {
			t.Fatalf("the new id was stored on %d rows", n)
		}
		if n := f.count(t, `SELECT count(*) FROM users WHERE username = $1 AND external_id = $2`, f.uid, other); n != 1 {
			t.Fatal("the existing row was changed")
		}
	})

	t.Run("id held by an oidc account", func(t *testing.T) {
		f := newLDAPFixture(t)
		mustExec(t, f.pool, `INSERT INTO users (username, password_hash, auth_method, role, external_id)
			VALUES ($1, '$oidc$provisioned', 'oidc', 'user', $2)`, f.uid+"-sso", f.id)
		t.Cleanup(func() { f.pool.Exec(ctx, `DELETE FROM users WHERE username = $1`, f.uid+"-sso") }) //nolint:errcheck

		if status, _, _ := f.login(t, f.mail); status != http.StatusUnauthorized {
			t.Fatalf("login: status %d, want 401", status)
		}
		if n := f.count(t, `SELECT count(*) FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2))`, f.uid, f.mail); n != 0 {
			t.Fatalf("a refused login provisioned %d rows", n)
		}
	})
}

// Oracle: an ldap row from before stable ids (external_id NULL) is adopted on
// its next login by its username: same row, id written; from then on the
// alias reaches it too.
func TestLDAPLogin_BackfillsLegacyRow(t *testing.T) {
	f := newLDAPFixture(t)
	var legacyID string
	if err := f.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, password_hash, auth_method, role)
		VALUES ($1, '$ldap$provisioned', 'ldap', 'user') RETURNING id::text`, f.uid).Scan(&legacyID); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	status, _, got := f.login(t, strings.ToUpper(f.uid))
	if status != http.StatusOK || got != legacyID {
		t.Fatalf("legacy login: status %d user %s, want 200 %s", status, got, legacyID)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE id = $1::uuid AND external_id = $2`, legacyID, f.id); n != 1 {
		t.Fatal("the stable id was not written onto the legacy row")
	}
	status, _, got = f.login(t, f.mail)
	if status != http.StatusOK || got != legacyID {
		t.Fatalf("alias login after backfill: status %d user %s, want 200 %s", status, got, legacyID)
	}
}

// insertLegacy inserts an ldap row from before stable ids (no external_id).
func (f *ldapFixture) insertLegacy(t *testing.T, username string, disabled bool) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, password_hash, auth_method, role, disabled_at)
		VALUES ($1, '$ldap$provisioned', 'ldap', 'user', CASE WHEN $2 THEN now() END) RETURNING id::text`,
		username, disabled).Scan(&id); err != nil {
		t.Fatalf("insert legacy row %s: %v", username, err)
	}
	return id
}

// Oracle (review): a disabled account from before stable ids stays refused
// when the first login after the upgrade uses another alias — no new enabled
// account appears — and the refusal does not bind the id to it (a row
// reached by an alias is never bound).
func TestLDAPLogin_AliasFirstWithDisabledLegacyRow(t *testing.T) {
	f := newLDAPFixture(t)
	legacy := f.insertLegacy(t, f.uid, true)

	for _, alias := range []string{f.mail, f.uid} {
		status, code, _ := f.login(t, alias)
		if status != http.StatusForbidden || code != "account_disabled" {
			t.Fatalf("login as %s: %d %q, want 403 account_disabled", alias, status, code)
		}
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2))`, f.uid, f.mail); n != 1 {
		t.Fatalf("rows for the person = %d, want 1", n)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE id = $1::uuid AND external_id IS NULL`, legacy); n != 1 {
		t.Fatal("the refused login bound the disabled row")
	}
}

// Oracle (review): an enabled account from before stable ids reached only by
// an alias (stored in another letter case, so the lookup must fold case in
// the database) is neither bound nor duplicated: 401 until an admin
// reconciles it.
func TestLDAPLogin_LegacyRowOnlyByAlias(t *testing.T) {
	f := newLDAPFixture(t)
	legacy := f.insertLegacy(t, strings.ToUpper(f.uid), false)
	// The directory spells the uid in a third way: the match needs LOWER()
	// on both sides.
	f.dir.names[0] = "J" + f.uid[1:]

	if status, _, _ := f.login(t, f.mail); status != http.StatusUnauthorized {
		t.Fatalf("login: status %d, want 401", status)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE LOWER(username) IN (LOWER($1), LOWER($2))`, f.uid, f.mail); n != 1 {
		t.Fatalf("rows for the person = %d, want 1", n)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE id = $1::uuid AND external_id IS NULL`, legacy); n != 1 {
		t.Fatal("the legacy row was bound through an alias")
	}
}

// Oracle: HasLDAPScopedUsers is true exactly when a user holds an id scoped
// to that provider ("ldap:<provider id>:…"), not for unscoped or other
// providers' ids.
func TestHasLDAPScopedUsers(t *testing.T) {
	f := newLDAPFixture(t)
	store := adminproviders.NewStore(f.pool)
	provider := uuid.NewString()
	has := func() bool {
		t.Helper()
		ok, err := store.HasLDAPScopedUsers(context.Background(), provider)
		if err != nil {
			t.Fatalf("HasLDAPScopedUsers: %v", err)
		}
		return ok
	}
	mustExec(t, f.pool, `INSERT INTO users (username, password_hash, auth_method, role, external_id)
		VALUES ($1, '$ldap$provisioned', 'ldap', 'user', $2)`, f.uid, f.id)
	if has() {
		t.Fatal("an unscoped id counted as scoped")
	}
	mustExec(t, f.pool, `UPDATE users SET external_id = $2 WHERE username = $1`,
		f.uid, authhandler.LDAPExternalIDPrefix+provider+":3132")
	t.Cleanup(func() { f.pool.Exec(context.Background(), `DELETE FROM users WHERE username = $1`, f.uid) }) //nolint:errcheck
	if !has() {
		t.Fatal("a scoped id was not found")
	}
}

// Oracle (review): two rows from before stable ids, one per alias, are the
// same entry's; picking one would be a guess, so the login is refused (401,
// no session) and neither row is bound.
func TestLDAPLogin_DuplicateLegacyRowsAmbiguous(t *testing.T) {
	f := newLDAPFixture(t)
	f.insertLegacy(t, f.uid, false)
	f.insertLegacy(t, f.mail, false)

	if status, _, _ := f.login(t, f.uid); status != http.StatusUnauthorized {
		t.Fatalf("login: status %d, want 401", status)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE external_id = $1`, f.id); n != 0 {
		t.Fatalf("an ambiguous login bound %d rows", n)
	}
}

// Oracle (review): CreateLDAPUser refuses a username that exists in another
// letter case (ErrUsernameTaken) — the unique constraint alone would not.
func TestCreateLDAPUser_CaseVariantTaken(t *testing.T) {
	f := newLDAPFixture(t)
	f.insertLegacy(t, strings.ToUpper(f.uid), false)
	store := authhandler.NewStore(f.pool)
	_, err := store.CreateLDAPUser(context.Background(), users.UserCreate{
		Username: f.uid, PasswordHash: "$ldap$provisioned", AuthMethod: "ldap", Role: "user", ExternalID: &f.id,
	})
	if !errors.Is(err, authhandler.ErrUsernameTaken) {
		t.Fatalf("err = %v, want ErrUsernameTaken", err)
	}
	if n := f.count(t, `SELECT count(*) FROM users WHERE external_id = $1`, f.id); n != 0 {
		t.Fatal("a refused provisioning wrote a row")
	}
}

// Oracle: BindLDAPIdentity's WHERE clause is the gate — only an ldap row
// without an id is bound; another row's id fails on the unique index.
func TestBindLDAPIdentity_Guard(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := authhandler.NewStore(pool)
	sfx := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	mk := func(name, method string, ext *string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, auth_method, role, external_id)
			VALUES ($1, 'x-not-a-real-hash', $2, 'user', $3) RETURNING id::text`, name+sfx, method, ext).Scan(&id); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1::uuid`, id) }) //nolint:errcheck
		return id
	}
	held := authhandler.LDAPExternalIDPrefix + uuid.NewString()
	fresh := authhandler.LDAPExternalIDPrefix + uuid.NewString()

	local := mk("bind-local", "local", nil)
	bound := mk("bind-bound", "ldap", &held)
	legacy := mk("bind-legacy", "ldap", nil)
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE external_id = $1`, fresh) }) //nolint:errcheck

	for name, id := range map[string]string{"local": local, "already bound": bound} {
		got, err := store.BindLDAPIdentity(ctx, id, fresh)
		if err != nil || got != nil {
			t.Fatalf("%s row: got %v, %v; want (nil, nil)", name, got, err)
		}
	}
	if _, err := store.BindLDAPIdentity(ctx, legacy, held); !pgxutil.IsUniqueViolation(err) {
		t.Fatalf("binding another row's id: err %v, want a unique violation", err)
	}
	got, err := store.BindLDAPIdentity(ctx, legacy, fresh)
	if err != nil || got == nil || got.ExternalID == nil || *got.ExternalID != fresh {
		t.Fatalf("legacy row: got %+v, %v; want it bound to %s", got, err, fresh)
	}
}
