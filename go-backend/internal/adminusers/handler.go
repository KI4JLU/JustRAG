// Package adminusers provides handlers for admin user management endpoints.
package adminusers

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
)

// UserListRow is the shape returned to API consumers for the user list.
type UserListRow struct {
	ID         string     `json:"id"`
	Username   string     `json:"username"`
	FirstName  *string    `json:"firstName"`
	LastName   *string    `json:"lastName"`
	Email      *string    `json:"email"`
	Role       string     `json:"role"`
	AuthMethod string     `json:"authMethod"`
	CreatedAt  time.Time  `json:"createdAt"`
	DisabledAt *time.Time `json:"disabledAt"`
	// HasPassword is true for a local account whose password is set; a new
	// local account has none until its setup link is used.
	HasPassword bool `json:"hasPassword"`
	// PasswordLink is the open (unused, unexpired) setup or reset link.
	PasswordLink *PasswordLinkState `json:"passwordLink"`
	// SystemAccount marks an account the env seed manages
	// (localauth.IsSystemAccount): no password link, disable, role change or
	// delete through the API.
	SystemAccount bool `json:"systemAccount"`
}

// PasswordLinkState describes an open setup or reset link without its token.
type PasswordLinkState struct {
	Purpose   string    `json:"purpose"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Store is the persistence interface required by Handler.
type Store interface {
	ListAllUsers(ctx context.Context) ([]UserListRow, error)
	GetUserByID(ctx context.Context, id string) (*UserListRow, error)
	// UpdateRole sets the role of the locked user row after check accepted
	// it and raises its session generation, spends the user's open password
	// links and writes the audit row, in one transaction.
	UpdateRole(ctx context.Context, id, role, operatorID string,
		check func(*UserListRow) error) (*UserListRow, error)
	LogAuditAction(ctx context.Context, operatorID, action, targetType, targetID string, diff any) error

	// CreateLocalUser inserts a local account without a password, stores its
	// setup link and writes the audit row, in one transaction. A username
	// taken in any letter case is ErrUsernameTaken.
	CreateLocalUser(ctx context.Context, data NewLocalUser, link NewPasswordLink, createdBy string) (*UserListRow, error)
	// IssuePasswordLink passes the locked user row (nil when missing) to
	// linkFor, whose error aborts; it then spends the user's open links and
	// stores the returned link.
	IssuePasswordLink(ctx context.Context, id, createdBy string,
		linkFor func(*UserListRow) (NewPasswordLink, error)) error
	// OpenPasswordLink returns the user's link with tokenHash while it is
	// open (unused, unexpired), or nil.
	OpenPasswordLink(ctx context.Context, id, tokenHash string) (*PasswordLinkState, error)
	// UpdateAccount applies upd to the locked user row after check accepted
	// it (a new username raises the session generation) and writes the audit
	// row, in one transaction.
	UpdateAccount(ctx context.Context, id string, upd AccountUpdate, operatorID string,
		check func(*UserListRow) error) (*UserListRow, error)
	// SetDisabled disables (spending the open links and raising the session
	// generation) or enables the locked user row after check accepted it and
	// writes the audit row, in one transaction.
	SetDisabled(ctx context.Context, id string, disabled bool, operatorID string,
		check func(*UserListRow) error) (*UserListRow, error)
}

// CascadeDeleter is the interface used by Handler to remove a user and all
// their owned KBs together with all associated assets.
type CascadeDeleter interface {
	DeleteUser(ctx context.Context, userID string) error
}

// Handler holds the dependencies for the admin user management endpoints.
type Handler struct {
	store     Store
	blacklist *auth.Blacklist
	deleter   CascadeDeleter
	// config reads the local-login switch and the app name; nil reads as
	// switched on and the default name.
	config localauth.ConfigReader
	// mail sends setup and reset links (SetLinkMail); zero means no mail.
	mail LinkMail
}

// SetConfigReader configures where the local-login switch is read from.
func (h *Handler) SetConfigReader(r localauth.ConfigReader) {
	h.config = r
}

// NewHandler creates a Handler with a CascadeDeleter for full cascade user deletion.
func NewHandler(store Store, blacklist *auth.Blacklist, deleter CascadeDeleter) *Handler {
	return &Handler{store: store, blacklist: blacklist, deleter: deleter}
}

// ListUsers handles GET /api/admin/users.
// Returns all users ordered by created_at DESC.
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := h.store.ListAllUsers(ctx)
	if err != nil {
		logctx.From(ctx).ErrorContext(ctx, "adminusers: list users failed", "error", err)
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}

	if rows == nil {
		rows = []UserListRow{}
	}

	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, rows)
}

// updateRoleBody is the expected JSON body for PATCH /api/admin/users/{id}/role.
type updateRoleBody struct {
	Role string `json:"role"`
}

// UpdateUserRole handles PATCH /api/admin/users/{id}/role.
// Rules:
//  1. Validate role value; a role the caller may not assign is 403.
//  2. Cannot change own role.
//  3. Admins cannot change an admin's or superadmin's role.
//  4. On the locked row, in one transaction: update the role and raise the
//     session generation (ending every session), spend open password links (a
//     link issued for a user must not set the password of an admin), audit.
//     After the commit the revocation is announced to every process.
func (h *Handler) UpdateUserRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}

	// Cannot change own role.
	if caller.ID == id {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusForbidden, "cannot change own role")
		return
	}

	var body updateRoleBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if status, msg := checkAssignableRole(caller.Role, body.Role); status != 0 {
		httputil.WriteErrorCtx(ctx, w, status, msg)
		return
	}

	updated, err := h.store.UpdateRole(ctx, id, body.Role, caller.ID, notSystem(managedTarget(caller, false)))
	if err != nil {
		writeAccountError(ctx, w, err)
		return
	}
	h.announceRevocation(ctx, id)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, updated)
}

// checkAssignableRole answers 400 for an unknown role and 403 for a role the
// caller may not assign (nobody assigns superadmin through the API).
func checkAssignableRole(callerRole, role string) (int, string) {
	assignable := auth.AssignableRoles(callerRole)
	if slices.Contains(assignable, role) {
		return 0, ""
	}
	if role == auth.RoleSuperAdmin || slices.Contains(auth.AssignableRoles(auth.RoleSuperAdmin), role) {
		return http.StatusForbidden, "you may assign only: " + strings.Join(assignable, ", ")
	}
	return http.StatusBadRequest, "Invalid role. Allowed roles: " + strings.Join(assignable, ", ")
}

// DeleteUser handles DELETE /api/admin/users/{id}.
//
// Rules:
//  1. Cannot delete self.
//  2. Cascade-delete the user (all owned KBs, files, vector chunks, storage, shares).
//  3. Invalidate the user's tokens.
//  4. Audit log.
//  5. Return 204.
func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// The canonical id: the self check and the Redis revocation key compare
	// strings, while Postgres would accept any spelling of the UUID.
	caller, id, ok := requestTarget(w, r)
	if !ok {
		return
	}

	// Cannot delete self.
	if caller.ID == id {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusForbidden, "cannot delete own account")
		return
	}

	// A system account is never deleted: the next migrate would re-create it
	// without what it owned (the /owui plugin's KBs and API key). Its name
	// cannot change, so the check cannot go stale before the delete.
	target, err := h.store.GetUserByID(ctx, id)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	if target != nil && localauth.IsSystemAccount(target.Username, target.AuthMethod) {
		writeAccountError(ctx, w, errSystemAccount)
		return
	}

	if err := h.deleter.DeleteUser(ctx, id); err != nil {
		httputil.WriteErrorCtx(r.Context(), w, http.StatusInternalServerError, "failed to delete user")
		return
	}

	// The row is gone, so no token of the user passes the session check any
	// more; announcing it makes other processes re-read at once.
	h.announceRevocation(ctx, id)

	// Audit log.
	_ = h.store.LogAuditAction(ctx, caller.ID, "user.delete", "user", id, nil)

	w.WriteHeader(http.StatusNoContent)
}
