package authhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/users"
)

// PGStore is a PostgreSQL-backed implementation of authhandler.Store.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewStore creates a new PGStore backed by pool.
func NewStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Compile-time interface assertions. Asserting OIDCStore too means a future
// signature drift on any OIDC method fails the build here, rather than silently
// flipping the runtime h.store.(OIDCStore) assertion to ok=false and disabling
// all OIDC login.
var (
	_ Store     = (*PGStore)(nil)
	_ OIDCStore = (*PGStore)(nil)
)

// ---------------------------------------------------------------------------
// User operations
// ---------------------------------------------------------------------------

// userCols is the column list every user read and RETURNING clause scans.
const userCols = `id, username, password_hash, auth_method, first_name, last_name, email, role, external_id, created_at, disabled_at, session_version`

const userSelectSQL = `SELECT ` + userCols + ` FROM users`

// userDBRow is an internal struct with db tags for scanning user rows.
type userDBRow struct {
	ID             string     `db:"id"`
	Username       string     `db:"username"`
	PasswordHash   string     `db:"password_hash"`
	AuthMethod     string     `db:"auth_method"`
	FirstName      *string    `db:"first_name"`
	LastName       *string    `db:"last_name"`
	Email          *string    `db:"email"`
	Role           string     `db:"role"`
	ExternalID     *string    `db:"external_id"`
	CreatedAt      time.Time  `db:"created_at"`
	DisabledAt     *time.Time `db:"disabled_at"`
	SessionVersion int64      `db:"session_version"`
}

func toUserRow(r userDBRow) *users.UserRow {
	return &users.UserRow{
		ID:             r.ID,
		Username:       r.Username,
		PasswordHash:   r.PasswordHash,
		AuthMethod:     r.AuthMethod,
		FirstName:      r.FirstName,
		LastName:       r.LastName,
		Email:          r.Email,
		Role:           r.Role,
		ExternalID:     r.ExternalID,
		CreatedAt:      r.CreatedAt,
		DisabledAt:     r.DisabledAt,
		SessionVersion: r.SessionVersion,
	}
}

// GetUserByUsername returns the user with the given username, or nil if not found.
func (s *PGStore) GetUserByUsername(ctx context.Context, username string) (*users.UserRow, error) {
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, userSelectSQL+` WHERE username = $1`, username)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// GetUserByID returns the user with the given id, or nil if not found.
func (s *PGStore) GetUserByID(ctx context.Context, id string) (*users.UserRow, error) {
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, userSelectSQL+` WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// CreateUser inserts a new user and returns the stored row.
func (s *PGStore) CreateUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error) {
	const sql = `
		INSERT INTO users (username, password_hash, auth_method, first_name, last_name, email, role, external_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING ` + userCols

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

// SyncProfile copies the name and e-mail the login provider sent into the
// user row. Only non-empty values overwrite (a provider that leaves a claim
// out never clears a field); nothing is written when nothing changed. It
// returns the row as stored afterwards.
func (s *PGStore) SyncProfile(ctx context.Context, userID string, p ProviderProfile) (*users.UserRow, error) {
	const sql = `
		UPDATE users SET
			first_name = COALESCE(NULLIF($2, ''), first_name),
			last_name  = COALESCE(NULLIF($3, ''), last_name),
			email      = COALESCE(NULLIF($4, ''), email)
		WHERE id = $1::uuid
		  AND (first_name IS DISTINCT FROM COALESCE(NULLIF($2, ''), first_name)
		    OR last_name  IS DISTINCT FROM COALESCE(NULLIF($3, ''), last_name)
		    OR email      IS DISTINCT FROM COALESCE(NULLIF($4, ''), email))
		RETURNING ` + userCols
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, sql, userID, p.FirstName, p.LastName, p.Email)
	if err != nil {
		return nil, fmt.Errorf("sync profile: %w", err)
	}
	if row == nil {
		// Unchanged (or gone): the caller keeps the row it has.
		return nil, nil
	}
	return toUserRow(*row), nil
}

// ---------------------------------------------------------------------------
// OIDC-specific lookups
// ---------------------------------------------------------------------------

// GetActiveOIDCProvider returns the single active OIDC auth_providers row, or
// nil if no active OIDC provider is configured. The single-active invariant is
// enforced by the adminproviders handler at write time.
func (s *PGStore) GetActiveOIDCProvider(ctx context.Context) (*adminproviders.AuthProviderRow, error) {
	const sql = `SELECT ` + authProviderSelectCols + ` FROM auth_providers
	             WHERE is_active = true AND type = $1
	             ORDER BY created_at DESC LIMIT 1`
	rows, err := pgxutil.QueryRows[authProviderDBRow](ctx, s.pool, sql, OIDCProviderType)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	r := toAuthProviderRow(rows[0])
	return &r, nil
}

// GetUserByExternalID returns the user whose external_id matches: an OIDC
// `sub` (the first lookup of every OIDC login once the user is linked or
// provisioned) or a namespaced LDAP entry id (the first lookup of every LDAP
// login, see resolveLDAPUser).
func (s *PGStore) GetUserByExternalID(ctx context.Context, externalID string) (*users.UserRow, error) {
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, userSelectSQL+` WHERE external_id = $1`, externalID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// GetUsersByUsername returns every user row whose username matches
// case-insensitively. Used by the OIDC LDAP→OIDC link branch: usernames are
// stable across an employee's lifecycle (emails are not), so the IdP admin
// asked us to key the link on `preferred_username` instead of email.
//
// users.username carries a unique constraint, but it is case-sensitive in
// Postgres, so legacy mixed-case dupes ("JDoe" vs "jdoe") are possible —
// the caller fails closed if >1 rows come back.
func (s *PGStore) GetUsersByUsername(ctx context.Context, username string) ([]*users.UserRow, error) {
	rows, err := pgxutil.QueryRows[userDBRow](ctx, s.pool, userSelectSQL+` WHERE LOWER(username) = LOWER($1)`, username)
	if err != nil {
		return nil, err
	}
	out := make([]*users.UserRow, len(rows))
	for i := range rows {
		out[i] = toUserRow(rows[i])
	}
	return out, nil
}

// GetUsersByUsernames returns every user whose username matches one of
// names in any letter case, oldest first. Letter case is folded by
// PostgreSQL's LOWER() on both sides, as the username lock and recheck do.
func (s *PGStore) GetUsersByUsernames(ctx context.Context, names []string) ([]*users.UserRow, error) {
	rows, err := pgxutil.QueryRows[userDBRow](ctx, s.pool,
		userSelectSQL+` WHERE LOWER(username) IN (SELECT LOWER(n) FROM unnest($1::text[]) AS n) ORDER BY created_at, id`, names)
	if err != nil {
		return nil, fmt.Errorf("users by usernames: %w", err)
	}
	out := make([]*users.UserRow, len(rows))
	for i := range rows {
		out[i] = toUserRow(rows[i])
	}
	return out, nil
}

// CreateLDAPUser provisions an LDAP account. users.username is unique only
// case-sensitively, so the insert is serialised per lower-cased name with the
// transaction advisory lock the admin account routes take, and refused with
// ErrUsernameTaken when a row of that name in any letter case exists by then.
func (s *PGStore) CreateLDAPUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error) {
	var created *users.UserRow
	err := pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended('justrag.username:' || LOWER($1), 0))`, data.Username); err != nil {
			return fmt.Errorf("lock username: %w", err)
		}
		var taken bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM users WHERE LOWER(username) = LOWER($1))`, data.Username).Scan(&taken); err != nil {
			return fmt.Errorf("check username: %w", err)
		}
		if taken {
			return ErrUsernameTaken
		}
		row, err := pgxutil.QueryOne[userDBRow](ctx, tx, `
			INSERT INTO users (username, password_hash, auth_method, first_name, last_name, email, role, external_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING `+userCols,
			data.Username, data.PasswordHash, data.AuthMethod,
			data.FirstName, data.LastName, data.Email, data.Role, data.ExternalID)
		if err != nil {
			return fmt.Errorf("insert ldap user: %w", err)
		}
		if row == nil {
			return errors.New("insert ldap user: no row returned")
		}
		created = toUserRow(*row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// LinkUserExternalID stamps an existing user row with an OIDC `sub` and flips
// its auth_method to 'oidc'. Used for the LDAP→OIDC migration link step; the
// sub replaces an ldap row's directory id. Returns the updated row, or
// (nil, nil) when the row does not exist or is not linkable (already linked
// to a subject, local account, admin/superadmin role).
func (s *PGStore) LinkUserExternalID(ctx context.Context, userID, externalID string) (*users.UserRow, error) {
	// The WHERE clause is the gate (oidcLinkRefusal only names the reason):
	// an ldap/oidc row not yet linked to a subject with a non-privileged
	// role, checked in the same statement that writes, so a row changed
	// since the lookup is not linked either.
	const sql = `UPDATE users SET external_id = $2, auth_method = 'oidc'
	             WHERE id = $1
	               AND (external_id IS NULL OR (auth_method = 'ldap' AND starts_with(external_id, $3)))
	               AND auth_method IN ('ldap', 'oidc')
	               AND role IN ('user', 'api-user')
	               AND disabled_at IS NULL
	             RETURNING ` + userCols
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, sql, userID, externalID, LDAPExternalIDPrefix)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// EndSessions raises the user's session generation, which ends every session
// the user holds. A missing user is no error: it holds no session.
func (s *PGStore) EndSessions(ctx context.Context, userID string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE users SET session_version = session_version + 1 WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	return nil
}

// BindLDAPIdentity writes an LDAP entry's stable id onto an ldap row that has
// none yet (a row from before stable ids, on its next login). Returns the
// updated row, or (nil, nil) when the row is gone, not an ldap row, or
// already holds an id. An id another row holds already fails with the
// unique violation of users_external_id_unique_idx.
func (s *PGStore) BindLDAPIdentity(ctx context.Context, userID, ldapID string) (*users.UserRow, error) {
	const sql = `UPDATE users SET external_id = $2
	             WHERE id = $1 AND auth_method = 'ldap' AND external_id IS NULL
	             RETURNING ` + userCols
	row, err := pgxutil.QueryOne[userDBRow](ctx, s.pool, sql, userID, ldapID)
	if err != nil {
		return nil, fmt.Errorf("bind ldap id: %w", err)
	}
	if row == nil {
		return nil, nil
	}
	return toUserRow(*row), nil
}

// ---------------------------------------------------------------------------
// Auth providers
// ---------------------------------------------------------------------------

// authProviderDBRow is an internal struct with db tags for scanning auth_providers rows.
type authProviderDBRow struct {
	ID        string          `db:"id"`
	Type      string          `db:"type"`
	Name      string          `db:"name"`
	Config    json.RawMessage `db:"config"`
	IsActive  bool            `db:"is_active"`
	CreatedAt time.Time       `db:"created_at"`
}

func toAuthProviderRow(r authProviderDBRow) adminproviders.AuthProviderRow {
	return adminproviders.AuthProviderRow{
		ID:        r.ID,
		Type:      r.Type,
		Name:      r.Name,
		Config:    r.Config,
		IsActive:  r.IsActive,
		CreatedAt: r.CreatedAt,
	}
}

const authProviderSelectCols = `id, type, name, config, is_active, created_at`

// ApplyPendingInvites promotes any pending_kb_invites matching this username
// into real kb_members rows for userID and any glossary_pending_invites into
// glossary_members rows (migration 0114), deleting the promoted invites. Each
// kind is ONE statement (a data-modifying CTE), so it fires exactly once per
// invite; the two kinds are two statements, not one transaction. Best-effort:
// the glossary statement is attempted even when the KB statement failed, and a
// failure of either is returned, both joined when both failed (the caller logs
// it and lets the login go on). Idempotent: a re-run finds nothing to move.
// Called on every successful directory login — LDAP
// (authhandler.respondWithToken) and OIDC (oidc.go), never for a local account,
// which must not claim invites parked for a directory user of the same name.
// The owner row wins: DO UPDATE skips rows that already carry ownership, so a
// pending invite (view/edit/admin only — kbaccess.Assignable) can never
// demote an owner.
func (s *PGStore) ApplyPendingInvites(ctx context.Context, userID, username string) error {
	return applyPendingInvites(ctx, s.pool, userID, username)
}

// pendingInviteExec is the one pool method the invite statements use.
type pendingInviteExec interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func applyPendingInvites(ctx context.Context, db pendingInviteExec, userID, username string) error {
	_, kbErr := db.Exec(ctx, `
		WITH moved AS (
			DELETE FROM pending_kb_invites
			WHERE LOWER(username) = LOWER($2)
			RETURNING kb_id, role
		)
		INSERT INTO kb_members (kb_id, user_id, role)
		SELECT kb_id, $1, role FROM moved
		ON CONFLICT (kb_id, user_id) DO UPDATE
		    SET role = EXCLUDED.role
		    WHERE kb_members.role <> 'owner'`,
		userID, username)
	if kbErr != nil {
		kbErr = fmt.Errorf("apply pending kb invites: %w", kbErr)
	}
	// The same for glossary invites: the username was stored lower-cased, a
	// role is never owner (the table's CHECK). Attempted whatever became of
	// the KB statement.
	_, glossaryErr := db.Exec(ctx, `
		WITH moved AS (
			DELETE FROM glossary_pending_invites
			WHERE username = LOWER($2)
			RETURNING glossary_id, role
		)
		INSERT INTO glossary_members (glossary_id, user_id, role)
		SELECT glossary_id, $1, role FROM moved
		ON CONFLICT (glossary_id, user_id) DO UPDATE
		    SET role = EXCLUDED.role
		    WHERE glossary_members.role <> 'owner'`,
		userID, username)
	if glossaryErr != nil {
		glossaryErr = fmt.Errorf("apply pending glossary invites: %w", glossaryErr)
	}
	return errors.Join(kbErr, glossaryErr)
}

// GetActiveAuthProviders returns all active auth provider rows ordered by created_at DESC.
func (s *PGStore) GetActiveAuthProviders(ctx context.Context) ([]adminproviders.AuthProviderRow, error) {
	const sql = `SELECT ` + authProviderSelectCols + ` FROM auth_providers WHERE is_active = true ORDER BY created_at DESC`

	rows, err := pgxutil.QueryRows[authProviderDBRow](ctx, s.pool, sql)
	if err != nil {
		return nil, err
	}

	result := make([]adminproviders.AuthProviderRow, len(rows))
	for i, r := range rows {
		result[i] = toAuthProviderRow(r)
	}
	return result, nil
}

// ---------------------------------------------------------------------------
// Password setup links
// ---------------------------------------------------------------------------

var _ PasswordSetupStore = (*PGStore)(nil)

const passwordTokenSelectSQL = `
	SELECT u.id::text, u.username, COALESCE(u.first_name, ''), COALESCE(u.last_name, ''),
	       COALESCE(u.email, ''), u.role, u.auth_method, t.purpose,
	       t.expires_at, t.used_at, u.disabled_at
	  FROM user_password_tokens t
	  JOIN users u ON u.id = t.user_id
	 WHERE t.token_hash = $1`

func scanPasswordToken(row pgx.Row) (*PasswordToken, error) {
	var t PasswordToken
	err := row.Scan(&t.UserID, &t.Username, &t.FirstName, &t.LastName, &t.Email, &t.Role, &t.AuthMethod, &t.Purpose,
		&t.ExpiresAt, &t.UsedAt, &t.DisabledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// GetPasswordToken returns the link with the given token hash, or nil.
func (s *PGStore) GetPasswordToken(ctx context.Context, tokenHash string) (*PasswordToken, error) {
	t, err := scanPasswordToken(s.pool.QueryRow(ctx, passwordTokenSelectSQL, tokenHash))
	if err != nil {
		return nil, fmt.Errorf("get password token: %w", err)
	}
	return t, nil
}

// SetPasswordByToken implements PasswordSetupStore. Locking the user row,
// then the link, makes two submissions of one link, or a link racing a
// disable, role change or new link, serialise: the second sees the link
// spent or the account changed. Every writer of these rows locks the user
// first, so the order cannot deadlock. The new password raises the session
// generation in the same statement.
func (s *PGStore) SetPasswordByToken(ctx context.Context, tokenHash, passwordHash string,
	check func(*PasswordToken) error,
) error {
	return pgxutil.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `SELECT user_id::text FROM user_password_tokens WHERE token_hash = $1`, tokenHash).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return check(nil)
		}
		if err != nil {
			return fmt.Errorf("find password token: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		t, err := scanPasswordToken(tx.QueryRow(ctx, passwordTokenSelectSQL+` FOR UPDATE OF t`, tokenHash))
		if err != nil {
			return fmt.Errorf("lock password token: %w", err)
		}
		if err := check(t); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE users SET password_hash = $2, session_version = session_version + 1 WHERE id = $1`,
			t.UserID, passwordHash); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE user_password_tokens SET used_at = now() WHERE user_id = $1 AND used_at IS NULL`, t.UserID); err != nil {
			return fmt.Errorf("spend password tokens: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO admin_audit_logs (operator_id, action, target_type, target_id, diff)
			VALUES ($1::uuid, 'user.password_set', 'user', $1::text, jsonb_build_object('purpose', $2::text))`,
			t.UserID, t.Purpose); err != nil {
			return fmt.Errorf("audit password set: %w", err)
		}
		return nil
	})
}
