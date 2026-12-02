package users

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
)

var uuidRegex = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// UserRow holds a full user record from the database.
type UserRow struct {
	ID           string    `json:"id" db:"id"`
	Username     string    `json:"username" db:"username"`
	PasswordHash string    `json:"-" db:"password_hash"`
	AuthMethod   string    `json:"-" db:"auth_method"`
	FirstName    *string   `json:"firstName,omitempty" db:"first_name"`
	LastName     *string   `json:"lastName,omitempty" db:"last_name"`
	Email        *string   `json:"email,omitempty" db:"email"`
	Role         string    `json:"role" db:"role"`
	ExternalID   *string   `json:"-" db:"external_id"`
	CreatedAt    time.Time `json:"createdAt" db:"created_at"`
	// DisabledAt is set while an admin has disabled the account.
	DisabledAt *time.Time `json:"-" db:"disabled_at"`
}

// UserUpdate carries the fields to update for a user. Only non-nil fields are applied.
type UserUpdate struct {
	FirstName    *string
	LastName     *string
	Email        *string
	PasswordHash *string
}

// UserCreate carries the fields needed to insert a new user.
type UserCreate struct {
	Username     string
	PasswordHash string
	AuthMethod   string
	FirstName    *string
	LastName     *string
	Email        *string
	Role         string
	// ExternalID stores the OIDC `sub` of an oidc account, or the stable
	// directory id ("ldap:" + value) of an ldap account. Nil for local
	// accounts and for ldap accounts that have not logged in since.
	ExternalID *string
}

// Store is the persistence interface used by the users handlers.
type Store interface {
	GetUserByID(ctx context.Context, id string) (*UserRow, error)
	GetUserByUsername(ctx context.Context, username string) (*UserRow, error)
	SearchUserByTerm(ctx context.Context, term string) (*UserRow, error)
	UpdateUser(ctx context.Context, id string, data UserUpdate) (*UserRow, error)
	// UpdateUserGuarded applies data only while the row still matches guard
	// and runs beforeCommit before committing; nil when nothing matched.
	UpdateUserGuarded(ctx context.Context, id string, data UserUpdate, guard UserGuard, beforeCommit func(context.Context) error) (*UserRow, error)
}

// UserGuard is the state a guarded update was decided on: the write only
// lands while the row still has it, so a password changed or a role promoted
// in between turns the write into a no-op.
type UserGuard struct {
	PasswordHash string
	Role         string
	AuthMethod   string
}

// FailureRecorder counts a failed credential check toward the login failure
// limit (the login route's rate limiters implement it).
type FailureRecorder interface {
	RecordFailure(r *http.Request)
}

// TokenRevoker revokes every token issued to a user so far
// (*auth.Blacklist implements it).
type TokenRevoker interface {
	RevokeUserTokens(ctx context.Context, userID string) error
}

// Handler holds the dependencies for the users endpoints.
type Handler struct {
	store    Store
	tokens   TokenRevoker
	failures []FailureRecorder
	// selfPasswordLimit wraps a self password change in the login limiters'
	// check; nil = no check.
	selfPasswordLimit func(http.Handler) http.Handler
}

// SetSelfPasswordLimit puts a self password change behind mw (the login
// limiters' CheckOnly): a caller over the login failure budget is refused.
// Other profile edits are not credential checks and do not pass through it.
func (h *Handler) SetSelfPasswordLimit(mw func(http.Handler) http.Handler) {
	h.selfPasswordLimit = mw
}

// NewHandler creates a new Handler backed by store; tokens revokes a user's
// sessions after their password changes, and a wrong current password counts
// toward each of failures (the login limiters), like a failed login.
func NewHandler(store Store, tokens TokenRevoker, failures ...FailureRecorder) *Handler {
	return &Handler{store: store, tokens: tokens, failures: failures}
}

// AuthMethodLocal is users.auth_method for an account that logs in with its
// own password (seeded or created in the app), as opposed to ldap or oidc.
const AuthMethodLocal = "local"

// AuthMethodLDAP is users.auth_method for an account that logs in at an LDAP
// directory.
const AuthMethodLDAP = "ldap"

// fullUserResponse is the response shape for an admin or own-profile lookup.
type fullUserResponse struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	FirstName *string   `json:"firstName,omitempty"`
	LastName  *string   `json:"lastName,omitempty"`
	Email     *string   `json:"email,omitempty"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// limitedUserResponse is the response shape returned to other authenticated users.
type limitedUserResponse struct {
	ID        string  `json:"id"`
	Username  string  `json:"username"`
	FirstName *string `json:"firstName,omitempty"`
	LastName  *string `json:"lastName,omitempty"`
}

// currentEmail is the stored address, "" when there is none.
func currentEmail(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func isAdmin(claims *auth.Claims) bool {
	return claims != nil && (claims.Role == "admin" || claims.Role == "superadmin")
}

// GetUser handles GET /api/users/{id}.
// It resolves the {id} path value as UUID → username → search term.
// Own profile or admin/superadmin receives the full response; others get a limited view.
func (h *Handler) GetUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if id == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "missing id")
		return
	}

	var found *UserRow
	var err error

	if uuidRegex.MatchString(id) {
		found, err = h.store.GetUserByID(ctx, id)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch user")
			return
		}
	}

	if found == nil {
		found, err = h.store.GetUserByUsername(ctx, id)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch user")
			return
		}
	}

	if found == nil {
		found, err = h.store.SearchUserByTerm(ctx, id)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch user")
			return
		}
	}

	if found == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "user not found")
		return
	}

	viewer := auth.UserFromContext(ctx)
	if viewer != nil && (viewer.ID == found.ID || isAdmin(viewer)) {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, fullUserResponse{
			ID:        found.ID,
			Username:  found.Username,
			FirstName: found.FirstName,
			LastName:  found.LastName,
			Email:     found.Email,
			Role:      found.Role,
			CreatedAt: found.CreatedAt,
		})
	} else {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, limitedUserResponse{
			ID:        found.ID,
			Username:  found.Username,
			FirstName: found.FirstName,
			LastName:  found.LastName,
		})
	}
}

// patchBody is the expected JSON body for PATCH /api/users/{id}.
type patchBody struct {
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	Email     *string `json:"email"`
	Password  *string `json:"password"`
	// CurrentPassword is required when users change their own password.
	CurrentPassword *string `json:"currentPassword"`
}

// UpdateUser handles PATCH /api/users/{id}.
// Only the user themselves or an admin/superadmin may update the profile.
// A password can only be set on a local account: users changing their own
// give the current one, an admin sets a user's or api-user's without it, and
// only a superadmin sets an admin's or superadmin's. A new password revokes
// the account's sessions, the caller's own included.
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if id == "" {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "missing id")
		return
	}

	viewer := auth.UserFromContext(ctx)
	if viewer == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusUnauthorized, "authentication required")
		return
	}

	if viewer.ID != id && !isAdmin(viewer) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusForbidden, "forbidden")
		return
	}

	existing, err := h.store.GetUserByID(ctx, id)
	if err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to fetch user")
		return
	}
	if existing == nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "user not found")
		return
	}
	// Another account's profile follows the admin panel's line: an admin
	// changes users and api-users, a superadmin also admins and superadmins.
	if viewer.ID != existing.ID && !auth.CanManageAccount(viewer.Role, existing.Role) {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusForbidden, "only a superadmin can change an admin's or superadmin's profile")
		return
	}

	var body patchBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// Validate fields
	if body.FirstName != nil && len(*body.FirstName) > 50 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "firstName too long (max 50)")
		return
	}
	if body.LastName != nil && len(*body.LastName) > 50 {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "lastName too long (max 50)")
		return
	}
	if body.Email != nil && !strings.Contains(*body.Email, "@") {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid email")
		return
	}
	// A user changes their own address only through a confirmation link to
	// the new one (POST /api/user/email): notification mail goes there. An
	// admin's change is trusted.
	if body.Email != nil && !isAdmin(viewer) && !strings.EqualFold(strings.TrimSpace(*body.Email), strings.TrimSpace(currentEmail(existing.Email))) {
		httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusForbidden, "email_change_needs_confirmation",
			"change your e-mail address through POST /api/user/email")
		return
	}
	// A self password change checks the current password, so it shares the
	// login failure budget: a caller over it is refused as at login. Decided
	// here, on the parsed body and the stored row, so no other spelling of
	// the body or the id slips past the limiters.
	apply := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.applyUpdate(w, r, viewer, existing, body)
	})
	if body.Password != nil && viewer.ID == existing.ID && h.selfPasswordLimit != nil {
		h.selfPasswordLimit(apply).ServeHTTP(w, r)
		return
	}
	apply.ServeHTTP(w, r)
}

// applyUpdate checks and writes body to existing, the second half of
// UpdateUser.
func (h *Handler) applyUpdate(w http.ResponseWriter, r *http.Request, viewer *auth.Claims, existing *UserRow, body patchBody) {
	ctx := r.Context()
	if body.Password != nil {
		// A system account's password is the deployment's (cmd/migrate resets it):
		// a password set here would be overwritten on the next migrate.
		if localauth.IsSystemAccount(existing.Username, existing.AuthMethod) {
			httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusConflict, "system_account",
				"a system account's password is set by the deployment (cmd/migrate)")
			return
		}
		if status, msg := checkPasswordChange(viewer, existing, *body.Password, body.CurrentPassword); status != 0 {
			if status == http.StatusForbidden && viewer.ID == existing.ID {
				// A wrong current password is a failed credential check.
				for _, f := range h.failures {
					f.RecordFailure(r)
				}
			}
			httputil.WriteErrorCtx(r.Context(), w, status, msg)
			return
		}
	}

	update := UserUpdate{
		FirstName: body.FirstName,
		LastName:  body.LastName,
		Email:     body.Email,
	}
	if !isAdmin(viewer) {
		// The same address passed the check above; it is not written again,
		// so neither its spelling nor a change that landed meanwhile moves.
		update.Email = nil
	}

	if body.Password != nil {
		// Cost 12 (~250ms) defends user-chosen low-entropy passwords against
		// offline brute-force if the hash table ever leaks. The login path
		// (authhandler) uses CompareHashAndPassword which reads the cost from
		// the stored hash, so older cost-10 hashes keep working.
		hashed, err := bcrypt.GenerateFromPassword([]byte(*body.Password), localauth.BcryptCost)
		if err != nil {
			httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to hash password")
			return
		}
		s := string(hashed)
		update.PasswordHash = &s
	}

	var (
		updated *UserRow
		err     error
	)
	// Another account's profile is written only while it still has the role
	// the permission check saw: a promotion in between must not let an admin
	// edit a now-privileged account.
	empty := update.FirstName == nil && update.LastName == nil && update.Email == nil && update.PasswordHash == nil
	guarded := update.PasswordHash != nil || (viewer.ID != existing.ID && !empty)
	switch {
	case update.PasswordHash != nil:
		updated, err = h.updatePassword(ctx, existing, update)
	case guarded:
		updated, err = h.store.UpdateUserGuarded(ctx, existing.ID, update,
			UserGuard{PasswordHash: existing.PasswordHash, Role: existing.Role, AuthMethod: existing.AuthMethod},
			func(context.Context) error { return nil })
	default:
		updated, err = h.store.UpdateUser(ctx, existing.ID, update)
	}
	switch {
	case errors.Is(err, errRevokeSessions):
		logctx.From(ctx).ErrorContext(ctx, "users: password unchanged, sessions could not be revoked", "userId", existing.ID, "error", err)
		httputil.WriteErrorCtx(r.Context(), w, http.StatusServiceUnavailable, "password unchanged: sessions could not be revoked, try again")
		return
	case err != nil:
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to update user")
		return
	case updated == nil && guarded:
		// The guard matched nothing: the account went away, or its password,
		// role or auth method changed after it was read (a reset racing a
		// self-change or a promotion).
		httputil.WriteErrorCtx(r.Context(), w, http.StatusConflict, "user changed meanwhile, reload and try again")
		return
	case updated == nil:
		httputil.WriteErrorCtx(r.Context(), w, http.StatusNotFound, "user not found")
		return
	}

	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, fullUserResponse{
		ID:        updated.ID,
		Username:  updated.Username,
		FirstName: updated.FirstName,
		LastName:  updated.LastName,
		Email:     updated.Email,
		Role:      updated.Role,
		CreatedAt: updated.CreatedAt,
	})
}

// checkPasswordChange decides whether viewer may give target the password
// next. It returns 0 when allowed, else the HTTP status and message.
func checkPasswordChange(viewer *auth.Claims, target *UserRow, next string, current *string) (int, string) {
	// An LDAP or OIDC account authenticates elsewhere; a local password would
	// open a second way in that the identity provider does not control.
	if target.AuthMethod != AuthMethodLocal {
		return http.StatusBadRequest, "password can only be set for a local account"
	}
	if msg := localauth.ValidatePassword(next); msg != "" {
		return http.StatusBadRequest, msg
	}
	if viewer.ID == target.ID {
		if current == nil || *current == "" {
			return http.StatusBadRequest, "currentPassword is required"
		}
		if bcrypt.CompareHashAndPassword([]byte(target.PasswordHash), []byte(*current)) != nil {
			return http.StatusForbidden, "current password is wrong"
		}
		return 0, ""
	}
	// The same line as the role change: admins manage users and api-users,
	// an admin or superadmin account is a superadmin's to manage.
	if !auth.CanManageAccount(viewer.Role, target.Role) {
		return http.StatusForbidden, "only a superadmin can set an admin's or superadmin's password"
	}
	return 0, ""
}

// errRevokeSessions marks a password change rolled back because the old
// sessions could not be revoked.
var errRevokeSessions = errors.New("revoke sessions")

// updatePassword writes update (which sets a password) only while target is
// still as checked (password, role, auth method) and revokes target's
// sessions inside the transaction, before the commit: no new password without
// the revocation. The revocation lives in Redis, so a rollback after it still
// logs the target out with the old password kept. A login in the moment
// before the commit could mint a token under the old password, so the
// sessions are revoked once more after it.
func (h *Handler) updatePassword(ctx context.Context, target *UserRow, update UserUpdate) (*UserRow, error) {
	guard := UserGuard{PasswordHash: target.PasswordHash, Role: target.Role, AuthMethod: target.AuthMethod}
	updated, err := h.store.UpdateUserGuarded(ctx, target.ID, update, guard, func(ctx context.Context) error {
		if err := h.tokens.RevokeUserTokens(ctx, target.ID); err != nil {
			return fmt.Errorf("%w: %w", errRevokeSessions, err)
		}
		return nil
	})
	if err != nil || updated == nil {
		return updated, err
	}
	if err := h.tokens.RevokeUserTokens(ctx, target.ID); err != nil {
		logctx.From(ctx).WarnContext(ctx, "users: second session revocation after password change failed", "userId", target.ID, "error", err)
	}
	return updated, nil
}
