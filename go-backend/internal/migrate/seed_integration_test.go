//go:build integration

package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/justrag/go-backend/internal/config"
)

func seedTestDB(t *testing.T) *sql.DB {
	t.Helper()
	host, name := os.Getenv("DB_HOST"), os.Getenv("DB_NAME")
	if host == "" || name == "" {
		t.Skip("DB_HOST/DB_NAME not set")
	}
	port, _ := strconv.Atoi(os.Getenv("DB_PORT"))
	db, err := openSQL(context.Background(), config.DBConfig{
		Host: host, Port: port, User: os.Getenv("DB_USER"), Password: os.Getenv("DB_PASSWORD"), Name: name,
		ConnectionTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type seededState struct {
	hash       string
	role       string
	disabled   bool
	generation int64
}

func readSeeded(t *testing.T, db *sql.DB, username string) seededState {
	t.Helper()
	var s seededState
	if err := db.QueryRowContext(context.Background(), `
		SELECT password_hash, role, disabled_at IS NOT NULL, session_version FROM users WHERE username = $1`,
		username).Scan(&s.hash, &s.role, &s.disabled, &s.generation); err != nil {
		t.Fatalf("read %s: %v", username, err)
	}
	return s
}

// TestSeedOne_PG runs the seed against Postgres. Oracle: the row as read
// back — a re-run that finds everything as configured changes nothing (same
// hash, same session generation); a rotated password, a reset role and a
// re-enable each raise the generation by one; a non-local row is left alone;
// two concurrent first runs create one row.
func TestSeedOne_PG(t *testing.T) {
	ctx := context.Background()
	db := seedTestDB(t)
	name := fmt.Sprintf("seedgen-%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM users WHERE username LIKE $1`, name+"%") })
	u := seedUser{username: name, firstName: "S", lastName: "G", role: "superadmin", password: "pw-1", resetRole: true, reenable: true}

	seed := func(u seedUser) {
		t.Helper()
		if ok, err := seedOne(ctx, db, u); err != nil || !ok {
			t.Fatalf("seedOne = %v, %v", ok, err)
		}
	}
	seed(u)
	first := readSeeded(t, db, name)

	seed(u)
	if got := readSeeded(t, db, name); got != first {
		t.Errorf("unchanged re-run: %+v, want %+v", got, first)
	}

	u.password = "pw-2"
	seed(u)
	if got := readSeeded(t, db, name); got.generation != first.generation+1 || got.hash == first.hash {
		t.Errorf("rotated password: %+v, want a new hash and generation %d", got, first.generation+1)
	}

	// Demoted and disabled behind the seed's back (the trigger of migration
	// 0113 raises the generation for that write).
	if _, err := db.ExecContext(ctx, `UPDATE users SET role = 'admin', disabled_at = now() WHERE username = $1`, name); err != nil {
		t.Fatal(err)
	}
	demoted := readSeeded(t, db, name)
	seed(u)
	if got := readSeeded(t, db, name); got.generation != demoted.generation+1 || got.role != "superadmin" || got.disabled {
		t.Errorf("reset role and re-enable: %+v, want superadmin, enabled, generation %d", got, demoted.generation+1)
	}

	ldap := name + "-ldap"
	if _, err := db.ExecContext(ctx, `INSERT INTO users (username, password_hash, auth_method, role) VALUES ($1, 'x', 'ldap', 'user')`, ldap); err != nil {
		t.Fatal(err)
	}
	if ok, err := seedOne(ctx, db, seedUser{username: ldap, role: "superadmin", password: "pw", resetRole: true}); err != nil || ok {
		t.Errorf("ldap row: written %v, %v; want left alone", ok, err)
	}
	if got := readSeeded(t, db, ldap); got.role != "user" || got.generation != 0 {
		t.Errorf("ldap row changed: %+v", got)
	}

	racer := seedUser{username: name + "-race", role: "api-user", password: "pw", resetRole: true}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { _, errs[i] = seedOne(ctx, db, racer) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Errorf("concurrent first run: %v", err)
		}
	}
	if got := readSeeded(t, db, racer.username); got.generation != 0 {
		t.Errorf("concurrent first runs: generation %d, want 0 (same password both times)", got.generation)
	}
}
