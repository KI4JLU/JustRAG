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

// bcryptMaxPasswordBytes is the longest password bcrypt reads.
const bcryptMaxPasswordBytes = 72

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

// seedInsertSQL creates a seed user whose name is free. Two concurrent
// migrate invocations (k8s init-containers, rolling restarts where an old pod
// still runs) cannot race on the unique constraint: ON CONFLICT DO NOTHING
// waits for a concurrent creator to commit and then returns no row, and the
// caller locks the row that creator wrote.
const seedInsertSQL = `INSERT INTO users (username, password_hash, first_name, last_name, role)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (username) DO NOTHING
		 RETURNING id`

// seedLockSQL locks an existing seed row for the comparison and the update.
const seedLockSQL = `SELECT id, auth_method, password_hash, role, disabled_at IS NOT NULL
		 FROM users WHERE username = $1 FOR UPDATE`

// seedRow is the locked row a re-seed compares against.
type seedRow struct {
	id, authMethod, passwordHash, role string
	disabled                           bool
}

// seedChange is what a re-seed changes on an existing row.
type seedChange struct {
	password, role, enable bool
}

func (c seedChange) any() bool { return c.password || c.role || c.enable }

// seedChanges compares u with the locked row: the password changes only when
// the stored hash does not already match it (every bcrypt hash differs, so
// the hashes cannot be compared), the role only for a resetRole user whose
// role differs, the enabled state only for a reenable user who is disabled.
func seedChanges(u seedUser, row seedRow) seedChange {
	return seedChange{
		password: bcrypt.CompareHashAndPassword([]byte(row.passwordHash), []byte(u.password)) != nil,
		role:     u.resetRole && row.role != u.role,
		enable:   u.reenable && row.disabled,
	}
}

// seedUpdateSQL applies a seedChange. Any change raises the session
// generation (users.session_version) in the same statement: a rotated
// ADMIN_PASSWORD, a reset role or a re-enable ends the sessions opened
// before; a re-run that changes nothing keeps them.
const seedUpdateSQL = `UPDATE users SET
		     password_hash   = CASE WHEN $2 THEN $3 ELSE password_hash END,
		     role            = CASE WHEN $4 THEN $5 ELSE role END,
		     disabled_at     = CASE WHEN $6 THEN NULL ELSE disabled_at END,
		     session_version = session_version + 1
		 WHERE id = $1`

// seedSpendLinksSQL spends the seeded row's open setup and reset links: a
// link issued while the account had a lower role must not set the recovery
// password. It runs as its own statement after the row lock was taken, so its
// fresh snapshot also sees a link whose issuer committed while the seed
// waited for that lock.
const seedSpendLinksSQL = `UPDATE user_password_tokens SET used_at = now()
		 WHERE user_id = $1 AND used_at IS NULL`

// Seed ensures the seeded users exist and have the configured password.
// Passwords are read from ADMIN_PASSWORD and OWUI_SERVICE_PASSWORD; a user
// whose var is empty is skipped. An existing row gets the password when it
// does not match it already, its role overwritten (see seedUser.resetRole)
// and is re-enabled (seedUser.reenable). It also makes the oldest superadmin
// the owner of the JLU dictionary while that has no owner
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
		written, err := seedOne(ctx, db, u)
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

// seedOne creates or updates u and spends its open links in one READ
// COMMITTED transaction. written is false when the name belongs to a
// non-local account.
func seedOne(ctx context.Context, db *sql.DB, u seedUser) (written bool, err error) {
	// bcrypt reads at most 72 bytes: a longer password would compare equal
	// to its first 72, so an oversized rotation is refused before the
	// comparison, as hashing it always was.
	if len(u.password) > bcryptMaxPasswordBytes {
		return false, fmt.Errorf("seed: password for %s: %w", u.username, bcrypt.ErrPasswordTooLong)
	}
	hash := func() (string, error) {
		h, err := bcrypt.GenerateFromPassword([]byte(u.password), bcryptCost)
		if err != nil {
			return "", fmt.Errorf("seed: hash password for %s: %w", u.username, err)
		}
		return string(h), nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("seed: begin %s: %w", u.username, err)
	}
	defer func() { _ = tx.Rollback() }()

	row, err := lockSeedRow(ctx, tx, u.username)
	if err != nil {
		return false, err
	}
	if row == nil {
		h, err := hash()
		if err != nil {
			return false, err
		}
		var id string
		err = tx.QueryRowContext(ctx, seedInsertSQL, u.username, h, u.firstName, u.lastName, u.role).Scan(&id)
		switch {
		case err == nil:
			if err := tx.Commit(); err != nil {
				return false, fmt.Errorf("seed: commit %s: %w", u.username, err)
			}
			return true, nil
		case !errors.Is(err, sql.ErrNoRows):
			return false, fmt.Errorf("seed: insert %s: %w", u.username, err)
		}
		// A concurrent migrate created the row meanwhile: update that one.
		if row, err = lockSeedRow(ctx, tx, u.username); err != nil {
			return false, err
		}
		if row == nil {
			return false, fmt.Errorf("seed: %s neither inserted nor found", u.username)
		}
	}
	// Only a local row is overwritten: an LDAP or OIDC account that happens
	// to carry the name is left alone (and reported), never promoted.
	if row.authMethod != "local" {
		return false, nil
	}
	if change := seedChanges(u, *row); change.any() {
		newHash := ""
		if change.password {
			if newHash, err = hash(); err != nil {
				return false, err
			}
		}
		if _, err := tx.ExecContext(ctx, seedUpdateSQL, row.id,
			change.password, newHash, change.role, u.role, change.enable); err != nil {
			return false, fmt.Errorf("seed: update %s: %w", u.username, err)
		}
	}
	if _, err := tx.ExecContext(ctx, seedSpendLinksSQL, row.id); err != nil {
		return false, fmt.Errorf("seed: spend links of %s: %w", u.username, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("seed: commit %s: %w", u.username, err)
	}
	return true, nil
}

// lockSeedRow locks the row named username, nil when there is none.
func lockSeedRow(ctx context.Context, tx *sql.Tx, username string) (*seedRow, error) {
	var r seedRow
	err := tx.QueryRowContext(ctx, seedLockSQL, username).Scan(&r.id, &r.authMethod, &r.passwordHash, &r.role, &r.disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("seed: lock %s: %w", username, err)
	}
	return &r, nil
}
