// Package authhandler implements the POST /api/auth/login, /logout, and /refresh endpoints.
package authhandler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/justrag/go-backend/internal/adminproviders"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/localauth"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/users"
)

// dummyHash is used in constant-time comparisons when the requested username
// does not exist, preventing user enumeration via timing attacks.
const dummyHash = "$2b$10$5gEqnyws7hSy6rfxgXeOOuOKRY7T9VdAnZx/mpHtO8XfwJVq5ASIi"

// ---------------------------------------------------------------------------
// Store interface
// ---------------------------------------------------------------------------

// Store is the persistence interface used by this handler package.
type Store interface {
	GetUserByUsername(ctx context.Context, username string) (*users.UserRow, error)
	// GetUserByID returns the user with this id, or (nil, nil) if none.
	GetUserByID(ctx context.Context, id string) (*users.UserRow, error)
	// GetUsersByUsername returns every user whose username matches in any
	// letter case.
	GetUsersByUsername(ctx context.Context, username string) ([]*users.UserRow, error)
	// GetUserByExternalID returns the user holding this external_id (an
	// OIDC sub or a namespaced LDAP id), or (nil, nil) if none.
	GetUserByExternalID(ctx context.Context, externalID string) (*users.UserRow, error)
	// BindLDAPIdentity writes a stable LDAP id onto an ldap row without one;
	// (nil, nil) when the row is no such row (any more).
	BindLDAPIdentity(ctx context.Context, userID, ldapID string) (*users.UserRow, error)
	// GetUsersByUsernames returns every user whose username matches one of
	// names in any letter case.
	GetUsersByUsernames(ctx context.Context, names []string) ([]*users.UserRow, error)
	// CreateLDAPUser provisions an ldap account; ErrUsernameTaken when the
	// username exists in any letter case.
	CreateLDAPUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error)
	// CreateUser provisions an oidc account; ErrUsernameTaken when the
	// username exists in any letter case.
	CreateUser(ctx context.Context, data users.UserCreate) (*users.UserRow, error)
	GetActiveAuthProviders(ctx context.Context) ([]adminproviders.AuthProviderRow, error)

	// ApplyPendingInvites promotes bulk/single invites parked for this username
	// into real KB shares. Implemented by PGStore; see store_pg.go.
	ApplyPendingInvites(ctx context.Context, userID, username string) error

	// SyncProfile copies the provider's non-empty name and e-mail into the
	// row; (nil, nil) when nothing changed.
	SyncProfile(ctx context.Context, userID string, p ProviderProfile) (*users.UserRow, error)
}

// ProviderProfile is what a login provider (LDAP, OIDC) says about the
// person; empty = the provider did not send it.
type ProviderProfile struct {
	FirstName, LastName, Email string
}

// syncProfile refreshes user from the provider on a login of an existing
// account, so a changed name or address reaches the app. Best-effort: a
// failure is logged and the login goes on with the stored row.
//
// Only the profile fields come from the written row. What decides the login
// and the token — role, auth method, disabled state, session generation —
// stays as the caller checked it: a change committed between that check and
// this write (a disable, a role change) raised the generation, so the token
// issued under the checked one is refused instead of carrying the new state
// past the check.
func syncProfile(ctx context.Context, store Store, user *users.UserRow, p ProviderProfile) *users.UserRow {
	p.FirstName, p.LastName, p.Email = strings.TrimSpace(p.FirstName), strings.TrimSpace(p.LastName), strings.TrimSpace(p.Email)
	updated, err := store.SyncProfile(ctx, user.ID, p)
	if err != nil {
		logctx.From(ctx).Warn("auth.profile_sync_failed", "user_id", user.ID, "error", err)
		return user
	}
	if updated == nil {
		return user
	}
	out := *user
	out.FirstName, out.LastName, out.Email = updated.FirstName, updated.LastName, updated.Email
	return &out
}

// ---------------------------------------------------------------------------
// Handler
// ---------------------------------------------------------------------------

// LoginFailureRecorder is called to record a failed login attempt for
// rate-limiting purposes. Both RedisRateLimiter and RateLimiter satisfy this.
type LoginFailureRecorder interface {
	RecordFailure(r *http.Request)
}

// Handler holds the dependencies for the auth endpoints.
type Handler struct {
	store         Store
	jwtSecret     string
	blacklist     *auth.Blacklist
	failRecorders []LoginFailureRecorder
	// config reads the local-login switch (localauth.EnabledKey); nil reads
	// as switched on.
	config localauth.ConfigReader
	// ldapAuth binds at the directory; nil = AuthenticateLDAP. Tests swap in
	// a fake directory.
	ldapAuth func(username, password string, cfg LDAPConfig) *LDAPResult
}

// NewHandler creates a new Handler.
func NewHandler(store Store, jwtSecret string, blacklist *auth.Blacklist) *Handler {
	return &Handler{store: store, jwtSecret: jwtSecret, blacklist: blacklist}
}

// SetFailureRecorders configures rate limiters that should be incremented
// only on failed login attempts (not on every request).
func (h *Handler) SetFailureRecorders(recorders ...LoginFailureRecorder) {
	h.failRecorders = recorders
}

// SetConfigReader configures where the local-login switch is read from.
func (h *Handler) SetConfigReader(r localauth.ConfigReader) {
	h.config = r
}

// recordLoginFailure increments all configured rate-limit counters.
func (h *Handler) recordLoginFailure(r *http.Request) {
	for _, rec := range h.failRecorders {
		rec.RecordFailure(r)
	}
}

// ---------------------------------------------------------------------------
// POST /api/auth/login
// ---------------------------------------------------------------------------

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	Token string      `json:"token"`
	User  userPayload `json:"user"`
}

type userPayload struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	AuthMethod string `json:"authMethod,omitempty"`
	FirstName  string `json:"firstName,omitempty"`
	LastName   string `json:"lastName,omitempty"`
	Email      string `json:"email,omitempty"`
	// SystemAccount marks a seed account (localauth.IsSystemAccount): the
	// deployment sets its password, so the app offers no password change.
	SystemAccount bool `json:"systemAccount,omitempty"`
}

// payloadOf is the user as the login response carries it: the profile
// fields too, so the app shows them without another call.
func payloadOf(u *users.UserRow) userPayload {
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	return userPayload{
		ID: u.ID, Username: u.Username, Role: u.Role, AuthMethod: u.AuthMethod,
		FirstName: deref(u.FirstName), LastName: deref(u.LastName), Email: deref(u.Email),
		SystemAccount: localauth.IsSystemAccount(u.Username, u.AuthMethod),
	}
}

// Login handles POST /api/auth/login.
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	if req.Username == "" || req.Password == "" {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusBadRequest, map[string]string{"error": "Username and password are required"})
		return
	}
	if len(req.Username) < 3 || len(req.Username) > 50 {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusBadRequest, map[string]string{"error": "Username must be between 3 and 50 characters"})
		return
	}

	ctx := r.Context()

	// Look up user by username.
	user, err := h.store.GetUserByUsername(ctx, req.Username)
	if err != nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
		return
	}

	// Attempt local authentication. With local login switched off (the admin
	// setting, or the deprecated DISABLE_LOCAL_AUTH override) local password
	// login is rejected for everyone EXCEPT superadmins, which keeps the
	// /admin breakglass working in OIDC-only deployments.
	isSuperadmin := user != nil && user.Role == auth.RoleSuperAdmin
	localAllowed := isSuperadmin
	if !localAllowed {
		on, err := localauth.Enabled(ctx, h.config)
		if err != nil {
			// Fail closed: a stored "off" must not turn on when its read fails.
			logctx.From(ctx).ErrorContext(ctx, "auth: read local-login switch", "error", err)
		}
		localAllowed = on
	}
	localAuthOK := false

	// Only a local account logs in with a stored password: an LDAP or OIDC
	// account that carries a hash (the profile route once let admins set one)
	// still authenticates at its identity provider only.
	if user != nil &&
		user.AuthMethod == users.AuthMethodLocal &&
		user.PasswordHash != "" &&
		!strings.HasPrefix(user.PasswordHash, "$ldap$") &&
		localAllowed {
		// User exists with a local password hash — compare directly.
		err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password))
		localAuthOK = (err == nil)
	} else {
		// No local user or local auth disabled for this user — run a dummy
		// compare to spend the same time, preventing username enumeration via
		// timing.
		_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(req.Password))
	}

	if localAuthOK {
		if user.DisabledAt != nil {
			writeAccountDisabled(r, w, user, "local")
			return
		}
		h.respondWithToken(r.Context(), w, user)
		return
	}

	// ---- LDAP fallback -------------------------------------------------------
	providers, err := h.store.GetActiveAuthProviders(ctx)
	if err != nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
		return
	}

	slog.Info("ldap fallback: evaluating providers", "count", len(providers))
	for _, p := range providers {
		slog.Info("ldap fallback: provider", "id", p.ID, "type", p.Type, "name", p.Name)
		if p.Type != "ldap" {
			continue
		}
		var cfg LDAPConfig
		if jsonErr := json.Unmarshal(p.Config, &cfg); jsonErr != nil {
			// Never the raw config: it carries the (encrypted) bind credentials.
			slog.Warn("ldap config unmarshal failed", "id", p.ID, "err", jsonErr)
			continue
		}
		// Decrypt the service-account password. Values written before LDAP
		// encryption was added carry no `enc:` prefix and are returned verbatim,
		// so legacy plaintext rows keep working until they're re-saved.
		decryptedCreds, decErr := DecryptProviderSecret(cfg.BindCredentials)
		if decErr != nil {
			slog.Warn("ldap bind credentials decrypt failed", "id", p.ID, "err", decErr)
			continue
		}
		cfg.BindCredentials = decryptedCreds
		cfg.ProviderID = p.ID
		slog.Info("ldap config parsed",
			"url", cfg.URL,
			"bindDN", cfg.BindDN,
			"bindCredsLen", len(cfg.BindCredentials),
			"searchBase", cfg.SearchBase,
			"searchFilter", cfg.SearchFilter,
		)
		ldapAuth := h.ldapAuth
		if ldapAuth == nil {
			ldapAuth = AuthenticateLDAP
		}
		result := ldapAuth(req.Username, req.Password, cfg)
		if result == nil || !result.Success {
			continue
		}
		h.finishLDAPLogin(w, r, p.ID, cfg.idAttributes(), req.Username, result)
		return
	}

	// All auth methods failed.
	logctx.From(r.Context()).Warn("auth.login_failed",
		"username", req.Username,
		"user_exists", user != nil,
	)
	h.recordLoginFailure(r)
	httputil.WriteJSONCtx(r.Context(), w, http.StatusUnauthorized, map[string]string{"error": "Invalid username or password"})
}

// finishLDAPLogin answers a login the directory accepted: it resolves the
// account (resolveLDAPUser) and issues the token or the refusal.
func (h *Handler) finishLDAPLogin(w http.ResponseWriter, r *http.Request, providerID string, idAttrs []string, username string, result *LDAPResult) {
	ctx := r.Context()
	if result.StableID == "" {
		// No secrets and no entry values here: the provider and the
		// attributes asked for are enough to fix the configuration.
		detail := "the directory entry carries none of the id attributes; matching by username"
		switch {
		case result.StableIDErr != nil:
			detail = "the id attribute is multi-valued; login refused"
		case result.IDRequired:
			detail = "the configured id attribute has no usable value; login refused"
		}
		logctx.From(ctx).Warn("auth.ldap_no_stable_id",
			"provider_id", providerID, "username", username, "id_attributes", idAttrs, "detail", detail)
	}
	res, err := resolveLDAPUser(ctx, h.store, username, result)
	if err != nil {
		logctx.From(ctx).Error("auth.ldap_resolve_failed", "username", username, "error", err)
		httputil.WriteJSONCtx(ctx, w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
		return
	}
	switch res.refusal {
	case ldapRefusedDisabled:
		writeAccountDisabled(r, w, res.user, "ldap")
		return
	case ldapRefusedGeneric, ldapRefusedQuiet:
		// The response is the same for every reason (no account collision is
		// disclosed); the log tells operators which one it was.
		attrs := []any{"username", username, "method", "ldap", "reason", res.reason}
		if res.user != nil {
			attrs = append(attrs, "user_id", res.user.ID)
		}
		logctx.From(ctx).Warn("auth.login_failed", attrs...)
		if res.refusal == ldapRefusedGeneric {
			h.recordLoginFailure(r)
		}
		httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Invalid username or password"})
		return
	}
	if !res.provisioned {
		syncProfile(ctx, h.store, res.user, ProviderProfile{
			FirstName: result.FirstName, LastName: result.LastName, Email: result.Email,
		})
	}
	// The final decision is made on a fresh read: an admin may have disabled
	// (or deleted) the account since the lookup, whatever the sync did.
	user, err := h.store.GetUserByID(ctx, res.user.ID)
	if err != nil {
		logctx.From(ctx).Error("auth.ldap_reread_failed", "user_id", res.user.ID, "error", err)
		httputil.WriteJSONCtx(ctx, w, http.StatusInternalServerError, map[string]string{"error": "Internal server error"})
		return
	}
	if user == nil {
		logctx.From(ctx).Warn("auth.login_failed",
			"username", username, "method", "ldap", "reason", "account_deleted_during_login")
		httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Invalid username or password"})
		return
	}
	if user.DisabledAt != nil {
		writeAccountDisabled(r, w, user, "ldap")
		return
	}
	h.respondWithToken(ctx, w, user)
}

// writeAccountDisabled refuses a login whose credentials were right but whose
// account an admin disabled. Only someone who knows the password learns that
// the account is disabled.
func writeAccountDisabled(r *http.Request, w http.ResponseWriter, user *users.UserRow, method string) {
	logctx.From(r.Context()).Warn("auth.login_failed",
		"username", user.Username,
		"method", method,
		"reason", "account_disabled",
	)
	httputil.WriteCodedErrorCtx(r.Context(), w, http.StatusForbidden, "account_disabled", "Account disabled")
}

// ---------------------------------------------------------------------------
// POST /api/auth/logout
// ---------------------------------------------------------------------------

// Logout handles POST /api/auth/logout. Requires auth middleware.
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// The auth middleware has already verified the token's signature and
	// stored the parsed claims in the context — use those rather than
	// re-decoding the bearer token unverified. A forged or expired token
	// never reaches this handler, so we can only ever blacklist a JTI that
	// belonged to a genuine, still-valid session.
	claims := auth.UserFromContext(ctx)
	if claims == nil {
		logctx.From(ctx).Info("auth.logout", "decoded", false)
		httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]string{"message": "Logged out"})
		return
	}

	expTime := time.Unix(claims.ExpiresAt, 0)
	h.blacklist.Add(ctx, claims.JTI, expTime)

	logctx.From(ctx).Info("auth.logout", "user_id", claims.ID, "jti", claims.JTI)
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, map[string]string{"message": "Logged out"})
}

// ---------------------------------------------------------------------------
// POST /api/auth/refresh
// ---------------------------------------------------------------------------

// Refresh handles POST /api/auth/refresh. Requires auth middleware.
func (h *Handler) Refresh(w http.ResponseWriter, r *http.Request) {
	claims := auth.UserFromContext(r.Context())
	if claims == nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusUnauthorized, map[string]string{"error": "Authentication required"})
		return
	}

	// A refresh must not outlive the session: the row is the authority — a
	// deleted or disabled account, or a session generation raised since the
	// token was issued (the middleware may have read a cached one), gets no
	// new token. A token from before generations existed is not renewed
	// either: its holder logs in again and gets one that carries the
	// generation.
	user, err := h.store.GetUserByID(r.Context(), claims.ID)
	if err != nil {
		// The generation is unknown, as when the middleware cannot read it
		// (it may have passed on a cached one): the same 503.
		logctx.From(r.Context()).Error("auth.refresh_lookup_failed", "user_id", claims.ID, "error", err)
		auth.WriteSessionUnavailable(r.Context(), w)
		return
	}
	if user == nil || user.DisabledAt != nil || !claims.HasSessionVersion || claims.SessionVersion != user.SessionVersion {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusUnauthorized, map[string]string{"error": "Authentication required"})
		return
	}

	tokenStr, err := h.signToken(user)
	if err != nil {
		httputil.WriteJSONCtx(r.Context(), w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate token"})
		return
	}

	// Invalidate the previous token so a leaked copy can't keep working until
	// its natural expiry alongside the freshly issued one. signToken mints a
	// new JTI, so the new token isn't affected by blacklisting the old one.
	h.blacklist.Add(r.Context(), claims.JTI, time.Unix(claims.ExpiresAt, 0))

	httputil.WriteJSONCtx(r.Context(), w, http.StatusOK, loginResponse{
		Token: tokenStr,
		User: userPayload{
			ID:       user.ID,
			Username: user.Username,
			Role:     user.Role,
		},
	})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (h *Handler) respondWithToken(ctx context.Context, w http.ResponseWriter, user *users.UserRow) {
	// Promote any invites parked for this username into real KB shares — for
	// a directory login only (LDAP here, OIDC in oidc.go): invitations park
	// for a directory user who has not logged in yet, and a local account an
	// admin named the same must not claim them. Best-effort: a failure must
	// never block the login.
	if user.AuthMethod != users.AuthMethodLocal {
		if err := h.store.ApplyPendingInvites(ctx, user.ID, user.Username); err != nil {
			logctx.From(ctx).Warn("auth.pending_invites_failed",
				"err", err, "user_id", user.ID, "username", user.Username)
		}
	}

	tokenStr, err := h.signToken(user)
	if err != nil {
		logctx.From(ctx).Error("auth.login_token_error", "user_id", user.ID, "error", err.Error())
		httputil.WriteJSONCtx(ctx, w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate token"})
		return
	}
	logctx.From(ctx).Info("auth.login_success",
		"user_id", user.ID,
		"username", user.Username,
		"role", user.Role,
		"method", user.AuthMethod,
	)
	httputil.WriteJSONCtx(ctx, w, http.StatusOK, loginResponse{
		Token: tokenStr,
		User:  payloadOf(user),
	})
}

// tokenLifetime is how long a JustRAG token is valid.
const tokenLifetime = 24 * time.Hour

// signToken issues a token for user under the session generation read with
// the row that authenticated it (users.session_version): a revocation
// committed after that read raises the generation and so refuses the token,
// however close the two happen.
func (h *Handler) signToken(user *users.UserRow) (string, error) {
	jti := uuid.NewString()
	now := time.Now()
	exp := now.Add(tokenLifetime)

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id":                     user.ID,
		"username":               user.Username,
		"role":                   user.Role,
		"jti":                    jti,
		"iat":                    now.Unix(),
		"exp":                    exp.Unix(),
		auth.ClaimSessionVersion: user.SessionVersion,
	})

	return token.SignedString([]byte(h.jwtSecret))
}
