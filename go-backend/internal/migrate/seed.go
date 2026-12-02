package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/justrag/go-backend/internal/config"
	"golang.org/x/crypto/bcrypt"
)

// Cost 12 (~250ms) defends the seeded passwords — hand-picked low-entropy
// secrets — against offline brute-force if the hash leaks. Seed runs once at
// migrate-time so the latency is irrelevant. Login (authhandler) uses
// CompareHashAndPassword which reads cost from the stored hash, so existing
// cost-10 admin hashes from prior deployments keep working.
const bcryptCost = 12

// seedUser is one row Seed upserts. Each is gated on its own env var, so an
// unset password skips that user without affecting the others.
type seedUser struct {
	username  string
	firstName string
	lastName  string
	role      string
	password  string
	// resetRole overwrites the role of an already-existing row: admin so a
	// demoted or locked-out superadmin is recoverable by re-running migrate,
	// the owui service user so its role stays api-user.
	resetRole bool
	// reenable clears disabled_at on an existing row: re-running migrate is
	// the break-glass recovery for the seeded superadmin, and a disabled
	// account would still be refused at login. Not for the owui service
	// user — an admin who disabled it meant to cut off the plugin.
	reenable bool
}

// seedUsers returns the users to upsert, in a deterministic order. getenv is a
// parameter rather than a direct os.Getenv call so the gating is testable
// without touching process environment.
func seedUsers(getenv func(string) string) []seedUser {
	var users []seedUser
	if pw := getenv("ADMIN_PASSWORD"); pw != "" {
		users = append(users, seedUser{
			username: "admin", firstName: "Admin", lastName: "User",
			role: "superadmin", password: pw, resetRole: true, reenable: true,
		})
	}
	// Other local accounts (testers, a second admin) are created in the admin
	// users panel; the seed only bootstraps what must exist before anyone
	// can log in.
	// The service account behind the /owui surface (ILIAS LfAssistant plugin):
	// it mints the API key the plugin uses and owns every KB the plugin
	// creates. Its role is reset on re-seed because its key lives in an
	// external system — a promotion must not quietly widen what that key can do.
	if pw := getenv("OWUI_SERVICE_PASSWORD"); pw != "" {
		users = append(users, seedUser{
			username: "ilias-lfassistant", firstName: "ILIAS", lastName: "LfAssistant",
			role: "api-user", password: pw, resetRole: true,
		})
	}
	return users
}

// seedUpsertSQL builds the upsert for one seed user. Upserting in a single
// statement means two concurrent migrate invocations (k8s init-containers,
// rolling restarts where an old pod still runs) cannot both observe a missing
// row and race on a unique-constraint violation. ON CONFLICT also collapses
// the create vs. update branches into a single code path.
//
// Only a local row is overwritten: an LDAP or OIDC account that happens to
// carry the name is left alone (and reported), never promoted. It returns the
// written row's id, no row when it left one alone.
func seedUpsertSQL(u seedUser) string {
	set := `password_hash = EXCLUDED.password_hash`
	if u.resetRole {
		set += `,
		         role          = EXCLUDED.role`
	}
	if u.reenable {
		set += `,
		         disabled_at   = NULL`
	}
	return `INSERT INTO users (username, password_hash, first_name, last_name, role)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (username) DO UPDATE
		     SET ` + set + `
		   WHERE users.auth_method = 'local'
		 RETURNING id`
}

// seedSpendLinksSQL spends the seeded row's open setup and reset links: a
// link issued while the account had a lower role must not set the recovery
// password. It runs as a second statement in the upsert's transaction, after
// the upsert took the row lock, so its fresh snapshot also sees a link whose
// issuer committed while the upsert waited for that lock (one statement with
// a CTE would keep the older snapshot and miss it).
const seedSpendLinksSQL = `UPDATE user_password_tokens SET used_at = now()
		 WHERE user_id = $1 AND used_at IS NULL`

// Seed ensures the seeded users exist and have the configured password.
// Passwords are read from ADMIN_PASSWORD and OWUI_SERVICE_PASSWORD; a user
// whose var is empty is skipped. An existing row always has its password
// refreshed and its role overwritten (see seedUser.resetRole). It also makes the
// oldest superadmin the owner of the JLU dictionary while that has no owner
// (ensureGlossaryOwner).
func Seed(ctx context.Context, cfg config.DBConfig) error {
	users := seedUsers(os.Getenv)

	db, err := openSQL(ctx, cfg)
	if err != nil {
		return fmt.Errorf("seed: open db: %w", err)
	}
	defer db.Close()

	if len(users) == 0 {
		slog.Info("no seed passwords set, skipping the seeded users")
	}
	for _, u := range users {
		hash, err := bcrypt.GenerateFromPassword([]byte(u.password), bcryptCost)
		if err != nil {
			return fmt.Errorf("seed: hash password for %s: %w", u.username, err)
		}
		written, err := seedOne(ctx, db, u, string(hash))
		if err != nil {
			return err
		}
		if !written {
			slog.Warn("seed skipped: the username belongs to an LDAP or OIDC account", "username", u.username)
			continue
		}
		slog.Info("user seeded", "username", u.username, "role", u.role)
	}

	// After the users: the admin may have been created just above. Whoever signs in as
	// superadmin later (LDAP, OIDC) becomes the owner at the next run.
	if err := ensureGlossaryOwner(ctx, db, JLUDictionaryGlossaryID); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	return nil
}

// seedOne upserts u and spends its open links in one READ COMMITTED
// transaction. written is false when the name belongs to a non-local account.
func seedOne(ctx context.Context, db *sql.DB, u seedUser, hash string) (written bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("seed: begin %s: %w", u.username, err)
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	err = tx.QueryRowContext(ctx, seedUpsertSQL(u),
		u.username, hash, u.firstName, u.lastName, u.role).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("seed: upsert %s: %w", u.username, err)
	}
	if _, err := tx.ExecContext(ctx, seedSpendLinksSQL, id); err != nil {
		return false, fmt.Errorf("seed: spend links of %s: %w", u.username, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("seed: commit %s: %w", u.username, err)
	}
	return true, nil
}
