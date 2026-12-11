//go:build integration

package adminusers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	host, port, name := os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_NAME")
	if host == "" || name == "" {
		t.Skip("DB_HOST/DB_NAME not set")
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s",
		url.QueryEscape(os.Getenv("DB_USER")), url.QueryEscape(os.Getenv("DB_PASSWORD")), host, port, name)
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func link(hash, purpose string) NewPasswordLink {
	return NewPasswordLink{TokenHash: hash, Purpose: purpose, ExpiresAt: time.Now().Add(time.Hour)}
}

func accept(u *UserListRow) error {
	if u == nil {
		return errors.New("missing")
	}
	return nil
}

// sessionVersion reads users.session_version from another connection.
func sessionVersion(t *testing.T, pool *pgxpool.Pool, id string) int64 {
	t.Helper()
	var v int64
	if err := pool.QueryRow(context.Background(), `SELECT session_version FROM users WHERE id = $1`, id).Scan(&v); err != nil {
		t.Fatalf("read session_version: %v", err)
	}
	return v
}

// TestAccountStore_PG checks the account transactions against Postgres.
// Oracle: migration 0111 and the issue — a created account has no password
// and one open setup link; usernames are unique in any letter case; a new
// link spends the old one; disable spends links and enable clears the flag;
// a change that fails after its write rolls back whole; every change has an
// audit row. Session generation (migration 0113, as another connection reads
// it): a rename, a disable and a role change raise it by one in the change's
// own transaction; a name-only edit, an enable and a rolled-back change leave
// it.
func TestAccountStore_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())
	name := "acct-" + suffix

	var operator string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x', 'superadmin') RETURNING id::text`, "op-"+suffix).Scan(&operator); err != nil {
		t.Fatal(err)
	}
	var ids []string
	t.Cleanup(func() {
		for _, id := range append(ids, operator) {
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE target_id = $1`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
		}
	})

	u, err := s.CreateLocalUser(ctx, NewLocalUser{Username: name, Role: "user"}, link("h1-"+suffix, "setup"), operator)
	if err != nil {
		t.Fatalf("CreateLocalUser: %v", err)
	}
	ids = append(ids, u.ID)
	if u.AuthMethod != "local" || u.HasPassword || u.PasswordLink == nil || u.PasswordLink.Purpose != "setup" {
		t.Fatalf("created = %+v, want local, no password, open setup link", u)
	}
	if _, err := s.CreateLocalUser(ctx, NewLocalUser{Username: strings.ToUpper(name), Role: "user"}, link("h2-"+suffix, "setup"), operator); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("case-insensitive duplicate = %v, want ErrUsernameTaken", err)
	}

	// A refused check changes nothing; an accepted one spends the old link.
	refused := errors.New("no")
	if err := s.IssuePasswordLink(ctx, u.ID, operator, func(*UserListRow) (NewPasswordLink, error) {
		return NewPasswordLink{}, refused
	}); !errors.Is(err, refused) {
		t.Fatalf("refused link = %v", err)
	}
	if err := s.IssuePasswordLink(ctx, u.ID, operator, func(*UserListRow) (NewPasswordLink, error) {
		return link("h3-"+suffix, "reset"), nil
	}); err != nil {
		t.Fatalf("IssuePasswordLink: %v", err)
	}
	var open int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM user_password_tokens WHERE user_id = $1 AND used_at IS NULL`, u.ID).Scan(&open)
	if open != 1 {
		t.Errorf("open links = %d, want 1", open)
	}

	// Rename: a failure after the write (the audit row names an operator
	// that does not exist) rolls back the name and its generation; a
	// username another user holds in another case is taken.
	newName := name + "-x"
	gen := sessionVersion(t, pool, u.ID)
	if _, err := s.UpdateAccount(ctx, u.ID, AccountUpdate{Username: &newName}, "00000000-0000-0000-0000-00000000dead", accept); err == nil {
		t.Fatal("rename with a missing operator committed")
	}
	if got, _ := s.GetUserByID(ctx, u.ID); got.Username != name {
		t.Errorf("after rollback username = %q, want %q", got.Username, name)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen {
		t.Errorf("after rollback session_version = %d, want %d", v, gen)
	}
	upper := strings.ToUpper("op-" + suffix)
	if _, err := s.UpdateAccount(ctx, u.ID, AccountUpdate{Username: &upper}, operator, accept); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("rename onto another user = %v, want ErrUsernameTaken", err)
	}
	first, empty := "Ada", ""
	got, err := s.UpdateAccount(ctx, u.ID, AccountUpdate{Username: &newName, FirstName: &first, Email: &empty}, operator, accept)
	if err != nil || got.Username != newName || got.FirstName == nil || *got.FirstName != "Ada" || got.Email != nil {
		t.Fatalf("UpdateAccount = %+v, %v", got, err)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+1 {
		t.Errorf("after rename session_version = %d, want %d", v, gen+1)
	}
	second := "Grace"
	if _, err := s.UpdateAccount(ctx, u.ID, AccountUpdate{Username: &newName, FirstName: &second}, operator, accept); err != nil {
		t.Fatalf("name-only edit: %v", err)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+1 {
		t.Errorf("after a name-only edit session_version = %d, want %d", v, gen+1)
	}

	// Disable spends the open link and raises the generation; enable clears
	// the flag and leaves it.
	got, err = s.SetDisabled(ctx, u.ID, true, operator, accept)
	if err != nil || got.DisabledAt == nil || got.PasswordLink != nil {
		t.Fatalf("disable = %+v, %v; want disabled without open link", got, err)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+2 {
		t.Errorf("after disable session_version = %d, want %d", v, gen+2)
	}
	got, err = s.SetDisabled(ctx, u.ID, false, operator, accept)
	if err != nil || got.DisabledAt != nil {
		t.Fatalf("enable = %+v, %v", got, err)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+2 {
		t.Errorf("after enable session_version = %d, want %d", v, gen+2)
	}

	// A role change spends the open link (it was issued under the old
	// role's rules).
	if err := s.IssuePasswordLink(ctx, u.ID, operator, func(*UserListRow) (NewPasswordLink, error) {
		return link("h4-"+suffix, "reset"), nil
	}); err != nil {
		t.Fatalf("IssuePasswordLink: %v", err)
	}
	if _, err := s.UpdateRole(ctx, u.ID, "admin", "00000000-0000-0000-0000-00000000dead", accept); err == nil {
		t.Fatal("role change with a missing operator committed")
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+2 {
		t.Errorf("after a rolled-back role change session_version = %d, want %d", v, gen+2)
	}
	got, err = s.UpdateRole(ctx, u.ID, "admin", operator, accept)
	if err != nil || got.Role != "admin" || got.PasswordLink != nil {
		t.Fatalf("UpdateRole = %+v, %v; want admin without open link", got, err)
	}
	if v := sessionVersion(t, pool, u.ID); v != gen+3 {
		t.Errorf("after role change session_version = %d, want %d", v, gen+3)
	}

	// A seed account keeps its name.
	var seedID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE username = 'admin'`).Scan(&seedID); err != nil {
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role)
			VALUES ('admin', 'x', 'superadmin') RETURNING id::text`).Scan(&seedID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, seedID)
	}
	other := "not-admin-" + suffix
	if _, err := s.UpdateAccount(ctx, seedID, AccountUpdate{Username: &other}, operator, accept); !errors.Is(err, ErrUsernameReserved) {
		t.Fatalf("renaming the seed admin = %v, want ErrUsernameReserved", err)
	}

	var actions []string
	rows, err := pool.Query(ctx, `SELECT action FROM admin_audit_logs WHERE target_id = $1 ORDER BY created_at, id`, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	want := "user.create,user.password_link,user.update,user.update,user.disable,user.enable,user.password_link,user.role_change"
	if strings.Join(actions, ",") != want {
		t.Errorf("audit actions = %v, want %s", actions, want)
	}
}

// TestCreateLocalUser_ConcurrentCaseVariants: the unique constraint is
// case-sensitive, so only the advisory lock in checkUsernameTx keeps two
// concurrent creates of "Bob" and "bob" from both succeeding.
func TestCreateLocalUser_ConcurrentCaseVariants(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())

	var operator string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x', 'superadmin') RETURNING id::text`, "op-race-"+suffix).Scan(&operator); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE operator_id = $1`, operator)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE LOWER(username) LIKE $1`, "race-"+suffix+"-%")
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, operator)
	})

	for round := range 10 {
		base := fmt.Sprintf("race-%s-%d", suffix, round)
		variants := []string{base, strings.ToUpper(base), "R" + base[1:]}
		errs := make(chan error, len(variants))
		start := make(chan struct{})
		for i, v := range variants {
			go func() {
				<-start
				_, err := s.CreateLocalUser(ctx, NewLocalUser{Username: v, Role: "user"},
					link(fmt.Sprintf("race-%s-%d-%d", suffix, round, i), "setup"), operator)
				errs <- err
			}()
		}
		close(start)
		created := 0
		for range variants {
			if err := <-errs; err == nil {
				created++
			} else if !errors.Is(err, ErrUsernameTaken) {
				t.Fatalf("round %d: unexpected error %v", round, err)
			}
		}
		if created != 1 {
			t.Fatalf("round %d: %d case variants created, want exactly 1", round, created)
		}
	}
}

// TestOpenPasswordLink_PG: the lookup behind mailing a link the admin
// already holds. Oracle: migration 0111's meaning of "open" (used_at IS NULL
// and expires_at in the future), as the admin list's userFromSQL reads it,
// and the link must belong to the account asked about.
func TestOpenPasswordLink_PG(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	s := NewStore(pool)
	suffix := fmt.Sprint(time.Now().UnixNano())

	var operator string
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role)
		VALUES ($1, 'x', 'superadmin') RETURNING id::text`, "op-mail-"+suffix).Scan(&operator); err != nil {
		t.Fatal(err)
	}
	var ids []string
	t.Cleanup(func() {
		for _, id := range append(ids, operator) {
			_, _ = pool.Exec(ctx, `DELETE FROM admin_audit_logs WHERE target_id = $1 OR operator_id = $1`, id)
			_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
		}
	})
	a, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "mail-a-" + suffix, Role: "user"}, link("ma1-"+suffix, "setup"), operator)
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, a.ID)
	b, err := s.CreateLocalUser(ctx, NewLocalUser{Username: "mail-b-" + suffix, Role: "user"}, link("mb1-"+suffix, "setup"), operator)
	if err != nil {
		t.Fatal(err)
	}
	ids = append(ids, b.ID)

	got, err := s.OpenPasswordLink(ctx, a.ID, "ma1-"+suffix)
	if err != nil || got == nil || got.Purpose != "setup" || time.Until(got.ExpiresAt) <= 0 {
		t.Fatalf("open link = %+v, %v; want the open setup link", got, err)
	}
	if got, err := s.OpenPasswordLink(ctx, a.ID, "mb1-"+suffix); err != nil || got != nil {
		t.Errorf("another account's link = %+v, %v; want nil", got, err)
	}
	if got, err := s.OpenPasswordLink(ctx, a.ID, "unknown-"+suffix); err != nil || got != nil {
		t.Errorf("unknown hash = %+v, %v; want nil", got, err)
	}

	// A new link spends the old one.
	if err := s.IssuePasswordLink(ctx, a.ID, operator, func(*UserListRow) (NewPasswordLink, error) {
		return link("ma2-"+suffix, "reset"), nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.OpenPasswordLink(ctx, a.ID, "ma1-"+suffix); err != nil || got != nil {
		t.Errorf("replaced link = %+v, %v; want nil", got, err)
	}
	if got, err := s.OpenPasswordLink(ctx, a.ID, "ma2-"+suffix); err != nil || got == nil || got.Purpose != "reset" {
		t.Errorf("new link = %+v, %v; want the open reset link", got, err)
	}

	// An expired link is not open.
	if _, err := pool.Exec(ctx, `UPDATE user_password_tokens SET expires_at = now() - interval '1 minute'
		WHERE token_hash = $1`, "mb1-"+suffix); err != nil {
		t.Fatal(err)
	}
	if got, err := s.OpenPasswordLink(ctx, b.ID, "mb1-"+suffix); err != nil || got != nil {
		t.Errorf("expired link = %+v, %v; want nil", got, err)
	}
}
