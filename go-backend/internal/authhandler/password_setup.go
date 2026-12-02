package authhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/users"
)

// PasswordToken is a setup or reset link joined with the user it belongs to.
type PasswordToken struct {
	UserID   string
	Username string
	// FirstName, LastName and Email are empty when the account has none.
	FirstName  string
	LastName   string
	Email      string
	Role       string
	AuthMethod string
	Purpose    string
	ExpiresAt  time.Time
	UsedAt     *time.Time
	DisabledAt *time.Time
}

// PasswordSetupStore is the persistence the public password-setup page needs.
type PasswordSetupStore interface {
	// GetPasswordToken returns the link with the given token hash, or nil.
	GetPasswordToken(ctx context.Context, tokenHash string) (*PasswordToken, error)
	// SetPasswordByToken, in one transaction: locks the link, passes it to
	// check (whose error aborts and is returned as is), sets the user's
	// password, spends every open link of the user, writes the audit row and
	// runs beforeCommit. A missing link reaches check as nil.
	SetPasswordByToken(ctx context.Context, tokenHash, passwordHash string,
		check func(*PasswordToken) error,
		beforeCommit func(context.Context, *PasswordToken) error) error
}

// setupLinkError is a refusal of a setup link, with its response.
type setupLinkError struct {
	status int
	code   string
	msg    string
}

func (e *setupLinkError) Error() string { return e.code }

var (
	errLinkInvalid = &setupLinkError{http.StatusNotFound, "setup_link_invalid", "Link is invalid"}
	errLinkUsed    = &setupLinkError{http.StatusGone, "setup_link_used", "Link was already used"}
	errLinkExpired = &setupLinkError{http.StatusGone, "setup_link_expired", "Link has expired"}
	errLocalOff    = &setupLinkError{http.StatusConflict, "local_auth_disabled", "Local login is switched off"}
)

// checkSetupLink decides whether tok may still set a password at now. The
// local-login switch is checkLocalSwitch's, read once before the transaction.
func checkSetupLink(tok *PasswordToken, now time.Time) *setupLinkError {
	// A disabled or no longer local account reads as an unknown link: the
	// holder learns nothing about the account. So does a system account's
	// link from before system accounts refused links: the deployment sets
	// that password. This check runs again under the row lock.
	if tok == nil || tok.AuthMethod != users.AuthMethodLocal || tok.DisabledAt != nil ||
		localauth.IsSystemAccount(tok.Username, tok.AuthMethod) {
		return errLinkInvalid
	}
	if tok.UsedAt != nil {
		return errLinkUsed
	}
	if !now.Before(tok.ExpiresAt) {
		return errLinkExpired
	}
	return nil
}

// checkLocalSwitch refuses a link while local login is off: a password the
// login would refuse to check is no use. Superadmins keep local login
// (break-glass), so their links still work.
func (h *Handler) checkLocalSwitch(ctx context.Context, tok *PasswordToken) (*setupLinkError, error) {
	if tok.Role == auth.RoleSuperAdmin {
		return nil, nil
	}
	on, err := localauth.Enabled(ctx, h.config)
	if err != nil {
		return nil, err
	}
	if !on {
		return errLocalOff, nil
	}
	return nil, nil
}

// precheckLink reads tok's link and checks it outside any transaction. It
// answers a refusal or error itself and returns ok=false then.
func (h *Handler) precheckLink(w http.ResponseWriter, r *http.Request, store PasswordSetupStore, tokenHash string) (*PasswordToken, bool) {
	ctx := r.Context()
	tok, err := store.GetPasswordToken(ctx, tokenHash)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return nil, false
	}
	if e := checkSetupLink(tok, time.Now()); e != nil {
		h.writeSetupLinkError(w, r, e)
		return nil, false
	}
	e, err := h.checkLocalSwitch(ctx, tok)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return nil, false
	}
	if e != nil {
		h.writeSetupLinkError(w, r, e)
		return nil, false
	}
	return tok, true
}

type passwordSetupRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// passwordSetupInfo is what the page shows its visitor about the account:
// the link's holder is the person it was made for.
type passwordSetupInfo struct {
	Username  string    `json:"username"`
	FirstName string    `json:"firstName,omitempty"`
	LastName  string    `json:"lastName,omitempty"`
	Email     string    `json:"email,omitempty"`
	Purpose   string    `json:"purpose"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// writeSetupLinkError answers a refused link. An unknown link counts against
// the login failure budget: the routes sit behind the login rate limiters.
func (h *Handler) writeSetupLinkError(w http.ResponseWriter, r *http.Request, e *setupLinkError) {
	if e == errLinkInvalid {
		h.recordLoginFailure(r)
	}
	httputil.WriteCodedErrorCtx(r.Context(), w, e.status, e.code, e.msg)
}

// passwordSetupStore returns the store's password-setup side, or nil.
func (h *Handler) passwordSetupStore() PasswordSetupStore {
	s, _ := h.store.(PasswordSetupStore)
	return s
}

// CheckPasswordSetup handles POST /api/auth/password-setup/check: the setup
// page asks whether its link still works before showing the form. The token
// travels in the body, never in a URL the server logs.
func (h *Handler) CheckPasswordSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	store := h.passwordSetupStore()
	if store == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotImplemented, "password setup not available")
		return
	}
	var req passwordSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "token is required")
		return
	}
	tok, ok := h.precheckLink(w, r, store, localauth.HashToken(req.Token))
	if !ok {
		return
	}
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, passwordSetupInfo{
		Username: tok.Username, FirstName: tok.FirstName, LastName: tok.LastName, Email: tok.Email,
		Purpose: tok.Purpose, ExpiresAt: tok.ExpiresAt,
	})
}

// CompletePasswordSetup handles POST /api/auth/password-setup: sets the
// password a setup or reset link is for, spends the link and logs the
// account out everywhere. The caller then logs in as usual.
func (h *Handler) CompletePasswordSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	store := h.passwordSetupStore()
	if store == nil {
		httputil.WriteErrorCtx(ctx, w, http.StatusNotImplemented, "password setup not available")
		return
	}
	var req passwordSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		httputil.WriteErrorCtx(ctx, w, http.StatusBadRequest, "token is required")
		return
	}
	tokenHash := localauth.HashToken(req.Token)

	// Refuse a dead link before the password rule and the bcrypt cost.
	tok, ok := h.precheckLink(w, r, store, tokenHash)
	if !ok {
		return
	}
	if msg := localauth.ValidatePassword(req.Password); msg != "" {
		httputil.WriteCodedErrorCtx(ctx, w, http.StatusBadRequest, "password_invalid", msg)
		return
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), localauth.BcryptCost)
	if err != nil {
		httputil.WriteInternalErrorCtx(ctx, w, fmt.Errorf("hash password: %w", err))
		return
	}

	// The link is checked again under its row lock: of two submissions of
	// the same link only one sets a password. The switch is not read again
	// here: that would need a second pool connection while this transaction
	// holds one.
	check := func(t *PasswordToken) error {
		if e := checkSetupLink(t, time.Now()); e != nil {
			return e
		}
		return nil
	}
	// Old sessions end before the new password exists: a failed revocation
	// rolls the change back.
	revoke := func(ctx context.Context, t *PasswordToken) error {
		if h.blacklist == nil {
			return nil
		}
		if err := h.blacklist.RevokeUserTokens(ctx, t.UserID); err != nil {
			return fmt.Errorf("%w: %w", errRevokeSessions, err)
		}
		return nil
	}
	err = store.SetPasswordByToken(ctx, tokenHash, string(hashed), check, revoke)
	var linkErr *setupLinkError
	switch {
	case errors.As(err, &linkErr):
		h.writeSetupLinkError(w, r, linkErr)
		return
	case errors.Is(err, errRevokeSessions):
		logctx.From(ctx).ErrorContext(ctx, "auth: password setup: revoke sessions failed", "error", err)
		httputil.WriteErrorCtx(ctx, w, http.StatusServiceUnavailable, "could not end the account's sessions, password not changed")
		return
	case err != nil:
		httputil.WriteInternalErrorCtx(ctx, w, err)
		return
	}
	// A login that read the old hash just before the commit may have got a
	// token after the first cutoff; a second cutoff ends it too. Best effort:
	// the password is set either way.
	if h.blacklist != nil {
		if err := h.blacklist.RevokeUserTokens(ctx, tok.UserID); err != nil {
			logctx.From(ctx).WarnContext(ctx, "auth: password setup: post-commit revoke failed", "error", err)
		}
	}
	logctx.From(ctx).Info("auth.password_set", "user_id", tok.UserID, "purpose", tok.Purpose)
	w.WriteHeader(http.StatusNoContent)
}

// errRevokeSessions marks a password setup rolled back because the account's
// sessions could not be revoked.
var errRevokeSessions = errors.New("revoke sessions")
