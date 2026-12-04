package adminusers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// auditTx writes one admin_audit_logs row inside tx, so the record commits
// or rolls back with the change it describes.
func auditTx(ctx context.Context, tx pgx.Tx, operatorID, action, targetID string, diff any) error {
	var diffJSON []byte
	if diff != nil {
		var err error
		if diffJSON, err = json.Marshal(diff); err != nil {
			return fmt.Errorf("audit %s: marshal diff: %w", action, err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO admin_audit_logs (operator_id, action, target_type, target_id, diff)
		VALUES ($1, $2, 'user', $3, $4)`, operatorID, action, targetID, diffJSON); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

// checkUsernameTx refuses username for a local account: ErrUsernameTaken
// when another user has it in any letter case (users.username is unique
// only case-sensitively, and the OIDC link step refuses a username that
// matches two rows case-insensitively); ErrUsernameReserved when KB
// invitations wait for it — they are meant for that directory user's first
// login, and a local account of the same name would claim them.
//
// The check is serialised per lower-cased name with a transaction advisory
// lock: the unique constraint cannot catch "Bob" next to "bob", so two
// concurrent creates or renames would otherwise both pass. The SELECT runs
// as its own statement after the lock, so under READ COMMITTED it sees a
// row the other transaction committed while this one waited.
func checkUsernameTx(ctx context.Context, tx pgx.Tx, username, exceptID string) error {
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('justrag.username:' || LOWER($1), 0))`, username); err != nil {
		return fmt.Errorf("lock username: %w", err)
	}
	var taken, invited bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users
		                WHERE LOWER(username) = LOWER($1)
		                  AND ($2 = '' OR id::text <> $2)),
		       EXISTS (SELECT 1 FROM pending_kb_invites
		                WHERE LOWER(username) = LOWER($1))`, username, exceptID).Scan(&taken, &invited)
	if err != nil {
		return fmt.Errorf("check username: %w", err)
	}
	switch {
	case taken:
		return ErrUsernameTaken
	case invited:
		return ErrUsernameReserved
	}
	return nil
}

// insertLinkTx spends the user's open links and stores a new one.
func insertLinkTx(ctx context.Context, tx pgx.Tx, userID string, link NewPasswordLink, createdBy string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE user_password_tokens SET used_at = now()
		 WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return fmt.Errorf("spend open links: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_password_tokens (user_id, token_hash, purpose, expires_at, created_by)
		VALUES ($1, $2, $3, $4, $5)`,
		userID, link.TokenHash, link.Purpose, link.ExpiresAt, createdBy); err != nil {
		return fmt.Errorf("insert link: %w", err)
	}
	return nil
}

// CreateLocalUser implements Store.
func (s *PGStore) CreateLocalUser(ctx context.Context, data NewLocalUser, link NewPasswordLink, createdBy string) (*UserListRow, error) {
	var out *UserListRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := checkUsernameTx(ctx, tx, data.Username, ""); err != nil {
			return err
		}
		// An empty hash: the login refuses the account until the setup link
		// sets a password.
		var id string
		err := tx.QueryRow(ctx, `
			INSERT INTO users (username, password_hash, auth_method, first_name, last_name, email, role)
			VALUES ($1, '', 'local', $2, $3, $4, $5)
			RETURNING id::text`,
			data.Username, data.FirstName, data.LastName, data.Email, data.Role).Scan(&id)
		if pgxutil.IsUniqueViolation(err) {
			return ErrUsernameTaken
		}
		if err != nil {
			return fmt.Errorf("insert user: %w", err)
		}
		if err := insertLinkTx(ctx, tx, id, link, createdBy); err != nil {
			return err
		}
		if err := auditTx(ctx, tx, createdBy, "user.create", id,
			map[string]string{"username": data.Username, "role": data.Role}); err != nil {
			return err
		}
		if out, err = getUser(ctx, tx, id, false); err != nil {
			return fmt.Errorf("read created user: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// withLockedUser runs fn on the user row locked for the transaction, after
// check accepted it. A missing user reaches check as nil.
func (s *PGStore) withLockedUser(ctx context.Context, id string,
	check func(*UserListRow) error,
	fn func(pgx.Tx, *UserListRow) error,
) (*UserListRow, error) {
	var out *UserListRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		u, err := getUser(ctx, tx, id, true)
		if err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if err := check(u); err != nil {
			return err
		}
		if err := fn(tx, u); err != nil {
			return err
		}
		if out, err = getUser(ctx, tx, id, false); err != nil {
			return fmt.Errorf("read user: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// IssuePasswordLink implements Store.
func (s *PGStore) IssuePasswordLink(ctx context.Context, id, createdBy string,
	linkFor func(*UserListRow) (NewPasswordLink, error),
) error {
	var link NewPasswordLink
	check := func(u *UserListRow) error {
		var err error
		link, err = linkFor(u)
		return err
	}
	_, err := s.withLockedUser(ctx, id, check, func(tx pgx.Tx, _ *UserListRow) error {
		if err := insertLinkTx(ctx, tx, id, link, createdBy); err != nil {
			return err
		}
		return auditTx(ctx, tx, createdBy, "user.password_link", id,
			map[string]string{"purpose": link.Purpose})
	})
	return err
}

// OpenPasswordLink implements Store. token_hash is unique, so the lookup is
// one index probe.
func (s *PGStore) OpenPasswordLink(ctx context.Context, id, tokenHash string) (*PasswordLinkState, error) {
	var out PasswordLinkState
	err := s.pool.QueryRow(ctx, `
		SELECT purpose, expires_at FROM user_password_tokens
		 WHERE token_hash = $1 AND user_id = $2
		   AND used_at IS NULL AND expires_at > now()`, tokenHash, id).Scan(&out.Purpose, &out.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open password link: %w", err)
	}
	return &out, nil
}

// UpdateAccount implements Store.
func (s *PGStore) UpdateAccount(ctx context.Context, id string, upd AccountUpdate, operatorID string,
	check func(*UserListRow) error,
) (*UserListRow, error) {
	return s.withLockedUser(ctx, id, check, func(tx pgx.Tx, u *UserListRow) error {
		if upd.Username != nil && *upd.Username != u.Username {
			// A seed account keeps its name: renamed, the next migrate would
			// re-create it, or promote whoever took the name.
			if localauth.IsReservedUsername(u.Username) {
				return ErrUsernameReserved
			}
			if err := checkUsernameTx(ctx, tx, *upd.Username, id); err != nil {
				return err
			}
		}
		// A new username ends every session (tokens carry it): the session
		// generation rises in the same statement.
		_, err := tx.Exec(ctx, `
			UPDATE users SET
			    username        = COALESCE($2, username),
			    first_name      = CASE WHEN $3 THEN $4 ELSE first_name END,
			    last_name       = CASE WHEN $5 THEN $6 ELSE last_name END,
			    email           = CASE WHEN $7 THEN $8 ELSE email END,
			    session_version = session_version
			                      + CASE WHEN COALESCE($2, username) <> username THEN 1 ELSE 0 END
			 WHERE id = $1`,
			id, upd.Username,
			upd.FirstName != nil, nullIfEmpty(upd.FirstName),
			upd.LastName != nil, nullIfEmpty(upd.LastName),
			upd.Email != nil, nullIfEmpty(upd.Email))
		if pgxutil.IsUniqueViolation(err) {
			return ErrUsernameTaken
		}
		if err != nil {
			return fmt.Errorf("update account: %w", err)
		}
		// A link mailed to the old address must not set the password once the
		// address is corrected: a new address spends the open links.
		if upd.Email != nil && emailChanged(u.Email, nullIfEmpty(upd.Email)) {
			if _, err := tx.Exec(ctx, `
				UPDATE user_password_tokens SET used_at = now()
				 WHERE user_id = $1 AND used_at IS NULL`, id); err != nil {
				return fmt.Errorf("spend open links: %w", err)
			}
		}
		return auditTx(ctx, tx, operatorID, "user.update", id, upd.diff(u))
	})
}

// emailChanged reports whether next is another address than before (nil is
// none). Letter case does not count: it names the same mailbox in practice.
func emailChanged(before, next *string) bool {
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	return !strings.EqualFold(deref(before), deref(next))
}

// nullIfEmpty maps a cleared field ("") to NULL.
func nullIfEmpty(v *string) *string {
	if v == nil || *v == "" {
		return nil
	}
	return v
}

// UpdateRole implements Store.
func (s *PGStore) UpdateRole(ctx context.Context, id, role, operatorID string,
	check func(*UserListRow) error,
) (*UserListRow, error) {
	return s.withLockedUser(ctx, id, check, func(tx pgx.Tx, u *UserListRow) error {
		// Tokens carry the role: the session generation rises with it.
		if _, err := tx.Exec(ctx,
			`UPDATE users SET role = $2, session_version = session_version + 1 WHERE id = $1`, id, role); err != nil {
			return fmt.Errorf("set role: %w", err)
		}
		// A link was issued under the old role's rules (an admin may reset a
		// user's password, not an admin's): it does not survive the change.
		if _, err := tx.Exec(ctx, `
			UPDATE user_password_tokens SET used_at = now()
			 WHERE user_id = $1 AND used_at IS NULL`, id); err != nil {
			return fmt.Errorf("spend open links: %w", err)
		}
		return auditTx(ctx, tx, operatorID, "user.role_change", id,
			map[string]string{"from": u.Role, "to": role})
	})
}

// SetDisabled implements Store.
func (s *PGStore) SetDisabled(ctx context.Context, id string, disabled bool, operatorID string,
	check func(*UserListRow) error,
) (*UserListRow, error) {
	return s.withLockedUser(ctx, id, check, func(tx pgx.Tx, _ *UserListRow) error {
		action := "user.enable"
		if disabled {
			action = "user.disable"
			// A link handed out before stays dead after a later enable.
			if _, err := tx.Exec(ctx, `
				UPDATE user_password_tokens SET used_at = now()
				 WHERE user_id = $1 AND used_at IS NULL`, id); err != nil {
				return fmt.Errorf("spend open links: %w", err)
			}
		}
		// Keep the first disable time on a repeated disable. A disable ends
		// every session: the generation rises in the same statement (an
		// enable leaves it, so no token from before the disable returns).
		if _, err := tx.Exec(ctx, `
			UPDATE users SET disabled_at     = CASE WHEN $2 THEN COALESCE(disabled_at, $3) ELSE NULL END,
			                 session_version = session_version + CASE WHEN $2 THEN 1 ELSE 0 END
			 WHERE id = $1`, id, disabled, time.Now()); err != nil {
			return fmt.Errorf("set disabled: %w", err)
		}
		return auditTx(ctx, tx, operatorID, action, id, nil)
	})
}
