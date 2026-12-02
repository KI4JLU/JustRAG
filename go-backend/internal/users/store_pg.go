package users

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/pgxutil"
)

// PGStore is a PostgreSQL-backed implementation of the users Store interface.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ Store = (*PGStore)(nil)

const userSelectSQL = `SELECT id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at FROM users`

// userDBRow is an internal struct with db tags for scanning user rows.
type userDBRow struct {
	ID           string     `db:"id"`
	Username     string     `db:"username"`
	PasswordHash string     `db:"password_hash"`
	AuthMethod   string     `db:"auth_method"`
	FirstName    *string    `db:"first_name"`
	LastName     *string    `db:"last_name"`
	Email        *string    `db:"email"`
	Role         string     `db:"role"`
	ExternalID   *string    `db:"external_id"`
	CreatedAt    time.Time  `db:"created_at"`
	DisabledAt   *time.Time `db:"disabled_at"`
}

func toUserRow(r userDBRow) *UserRow {
	return &UserRow{
		ID:           r.ID,
		Username:     r.Username,
		PasswordHash: r.PasswordHash,
		AuthMethod:   r.AuthMethod,
		FirstName:    r.FirstName,
		LastName:     r.LastName,
		Email:        r.Email,
		Role:         r.Role,
		ExternalID:   r.ExternalID,
		CreatedAt:    r.CreatedAt,
		DisabledAt:   r.DisabledAt,
	}
}

// GetUserByID returns the user with the given UUID, or nil if not found.
func (s *PGStore) GetUserByID(ctx context.Context, id string) (*UserRow, error) {
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, userSelectSQL+` WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// GetUserByUsername returns the user with the given username, or nil if not found.
func (s *PGStore) GetUserByUsername(ctx context.Context, username string) (*UserRow, error) {
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, userSelectSQL+` WHERE username = $1`, username)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// SearchUserByTerm returns the first user whose username, first_name, last_name, or
// full name matches the search term (case-insensitive LIKE), or nil if not found.
func (s *PGStore) SearchUserByTerm(ctx context.Context, term string) (*UserRow, error) {
	pattern := "%" + pgxutil.EscapeLike(strings.ToLower(term)) + "%"
	const searchSQL = userSelectSQL + `
WHERE LOWER(username) LIKE $1 ESCAPE '\'
   OR LOWER(first_name) LIKE $1 ESCAPE '\'
   OR LOWER(last_name) LIKE $1 ESCAPE '\'
   OR LOWER(CONCAT(first_name, ' ', last_name)) LIKE $1 ESCAPE '\'`
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, searchSQL, pattern)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// UpdateUser applies the non-nil fields in data to the user with the given ID and returns
// the updated row, or nil when no such user exists.
func (s *PGStore) UpdateUser(ctx context.Context, id string, data UserUpdate) (*UserRow, error) {
	updateSQL, args, ok := buildUserUpdate(id, data, nil)
	if !ok {
		// Nothing to update — return the current row unchanged.
		return s.GetUserByID(ctx, id)
	}
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, updateSQL, args...)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// UpdateUserGuarded is UpdateUser for a change that must not race: it applies
// data only while the row still matches guard, and runs beforeCommit inside
// the transaction, so an error there (or no matching row, which returns nil)
// leaves the row as it was.
func (s *PGStore) UpdateUserGuarded(ctx context.Context, id string, data UserUpdate, guard UserGuard, beforeCommit func(context.Context) error) (*UserRow, error) {
	updateSQL, args, ok := buildUserUpdate(id, data, &guard)
	if !ok {
		return nil, fmt.Errorf("update user guarded: nothing to update")
	}
	var out *UserRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// The address before the change, read under the user row's lock (the
		// lock order every writer of the links keeps: user, then links).
		var oldEmail string
		if data.Email != nil {
			err := tx.QueryRow(ctx, `SELECT COALESCE(email, '') FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&oldEmail)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("lock user: %w", err)
			}
		}
		row, err := pgxutil.QueryOne[userDBRow](ctx, tx, updateSQL, args...)
		if err != nil {
			return err
		}
		if row == nil {
			return nil
		}
		// A link mailed to the old address must not set the password once the
		// address is corrected: a new address ends every open link. Letter
		// case does not count, it names the same mailbox in practice.
		if data.Email != nil && !strings.EqualFold(strings.TrimSpace(oldEmail), strings.TrimSpace(*data.Email)) {
			if _, err := tx.Exec(ctx, `
				UPDATE user_password_tokens SET used_at = now()
				 WHERE user_id = $1 AND used_at IS NULL`, row.ID); err != nil {
				return fmt.Errorf("spend open links: %w", err)
			}
		}
		// A new password ends every open setup or reset link: a link handed
		// out earlier must not overwrite it (row lock order: user, then links).
		if data.PasswordHash != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE user_password_tokens SET used_at = now()
				 WHERE user_id = $1 AND used_at IS NULL`, row.ID); err != nil {
				return fmt.Errorf("spend open links: %w", err)
			}
		}
		if err := beforeCommit(ctx); err != nil {
			return err
		}
		out = toUserRow(*row)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("update user guarded: %w", err)
	}
	return out, nil
}

// buildUserUpdate renders the UPDATE for data; with a guard it only matches
// while the row still carries the guard's password hash, role and auth
// method. ok is false when data sets nothing.
func buildUserUpdate(id string, data UserUpdate, guard *UserGuard) (string, []any, bool) {
	// base=1: $1 is reserved for the WHERE id clause, so the first SET
	// assignment binds $2.
	b := pgxutil.NewClauseBuilder(1)
	if data.FirstName != nil {
		b.Add("first_name = $%d", *data.FirstName)
	}
	if data.LastName != nil {
		b.Add("last_name = $%d", *data.LastName)
	}
	if data.Email != nil {
		b.Add("email = $%d", *data.Email)
	}
	if data.PasswordHash != nil {
		b.Add("password_hash = $%d", *data.PasswordHash)
	}
	if b.Len() == 0 {
		return "", nil, false
	}
	args := append([]any{id}, b.Args()...)
	where := "id = $1"
	if guard != nil {
		args = append(args, guard.PasswordHash, guard.Role, guard.AuthMethod)
		where += fmt.Sprintf(" AND password_hash = $%d AND role = $%d AND auth_method = $%d", len(args)-2, len(args)-1, len(args))
	}
	updateSQL := fmt.Sprintf(
		`UPDATE users SET %s WHERE %s RETURNING id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at`,
		strings.Join(b.Clauses(), ", "), where,
	)
	return updateSQL, args, true
}

// CreateUser inserts a new user and returns the stored row.
func (s *PGStore) CreateUser(ctx context.Context, data UserCreate) (*UserRow, error) {
	const sql = `
		INSERT INTO users (username, password_hash, auth_method, first_name, last_name, email, role, external_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at`

	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, sql,
		data.Username, data.PasswordHash, data.AuthMethod,
		data.FirstName, data.LastName, data.Email, data.Role, data.ExternalID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("CreateUser: no row returned")
	}
	return toUserRow(*row), nil
}
