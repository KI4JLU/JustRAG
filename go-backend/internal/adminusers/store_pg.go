package adminusers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/pgxutil"
)

// PGStore is a PostgreSQL-backed implementation of the adminusers Store interface.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertion.
var _ Store = (*PGStore)(nil)

// userColumns is the column list every query here returns, in the shape of
// UserListRow. The open link is the newest unspent, unexpired one.
const userColumns = `u.id::text AS id, u.username, u.first_name, u.last_name, u.email,
	u.role, u.auth_method, u.created_at, u.disabled_at,
	(u.auth_method = 'local' AND u.password_hash <> '') AS has_password,
	l.purpose AS link_purpose, l.expires_at AS link_expires_at`

const userFromSQL = `
	FROM users u
	LEFT JOIN LATERAL (
		SELECT purpose, expires_at FROM user_password_tokens t
		 WHERE t.user_id = u.id AND t.used_at IS NULL AND t.expires_at > now()
		 ORDER BY t.created_at DESC LIMIT 1
	) l ON true`

// adminUserListRow is an internal struct with db tags for scanning admin user list rows.
type adminUserListRow struct {
	ID            string     `db:"id"`
	Username      string     `db:"username"`
	FirstName     *string    `db:"first_name"`
	LastName      *string    `db:"last_name"`
	Email         *string    `db:"email"`
	Role          string     `db:"role"`
	AuthMethod    string     `db:"auth_method"`
	CreatedAt     time.Time  `db:"created_at"`
	DisabledAt    *time.Time `db:"disabled_at"`
	HasPassword   bool       `db:"has_password"`
	LinkPurpose   *string    `db:"link_purpose"`
	LinkExpiresAt *time.Time `db:"link_expires_at"`
}

func (r adminUserListRow) toRow() UserListRow {
	out := UserListRow{
		ID:            r.ID,
		Username:      r.Username,
		FirstName:     r.FirstName,
		LastName:      r.LastName,
		Email:         r.Email,
		Role:          r.Role,
		AuthMethod:    r.AuthMethod,
		CreatedAt:     r.CreatedAt,
		DisabledAt:    r.DisabledAt,
		HasPassword:   r.HasPassword,
		SystemAccount: localauth.IsSystemAccount(r.Username, r.AuthMethod),
	}
	if r.LinkPurpose != nil && r.LinkExpiresAt != nil {
		out.PasswordLink = &PasswordLinkState{Purpose: *r.LinkPurpose, ExpiresAt: *r.LinkExpiresAt}
	}
	return out
}

// ListAllUsers returns all users ordered by created_at DESC.
func (s *PGStore) ListAllUsers(ctx context.Context) ([]UserListRow, error) {
	rows, err := pgxutil.QueryRows[adminUserListRow](ctx, s.pool,
		`SELECT `+userColumns+userFromSQL+` ORDER BY u.created_at DESC`)
	if err != nil {
		return nil, err
	}
	result := make([]UserListRow, len(rows))
	for i, r := range rows {
		result[i] = r.toRow()
	}
	return result, nil
}

// GetUserByID returns the user with the given ID, or nil when no user matches.
func (s *PGStore) GetUserByID(ctx context.Context, id string) (*UserListRow, error) {
	return getUser(ctx, s.pool, id, false)
}

// getUser reads one user through q; lock takes the user row's lock for the
// rest of the transaction.
func getUser(ctx context.Context, q pgxutil.Querier, id string, lock bool) (*UserListRow, error) {
	sql := `SELECT ` + userColumns + userFromSQL + ` WHERE u.id = $1`
	if lock {
		sql += ` FOR UPDATE OF u`
	}
	row, err := pgxutil.QueryOne[adminUserListRow](ctx, q, sql, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	out := row.toRow()
	return &out, nil
}

// LogAuditAction inserts a row into admin_audit_logs.
func (s *PGStore) LogAuditAction(ctx context.Context, operatorID, action, targetType, targetID string, diff any) error {
	var diffJSON []byte
	if diff != nil {
		var err error
		diffJSON, err = json.Marshal(diff)
		if err != nil {
			return fmt.Errorf("LogAuditAction marshal diff: %w", err)
		}
	}

	const sql = `
		INSERT INTO admin_audit_logs (operator_id, action, target_type, target_id, diff)
		VALUES ($1, $2, $3, $4, $5)`

	_, err := s.pool.Exec(ctx, sql, operatorID, action, targetType, targetID, diffJSON)
	return err
}
