package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/httputil"
	"github.com/justrag/go-backend/internal/logctx"
)

type userKey struct{}

// WithUser returns a derived context that carries the given claims under the
// internal user-context key. Other packages and tests should use this helper
// instead of constructing the key themselves — keeping the key unexported
// preserves type safety: a stray context.WithValue with key string("user")
// would silently fail to satisfy UserFromContext.
func WithUser(ctx context.Context, claims *Claims) context.Context {
	return context.WithValue(ctx, userKey{}, claims)
}

// apiKeyIDKey carries the id of the API key a request authenticated with.
type apiKeyIDKey struct{}

// WithAPIKeyID records which API key authenticated this request. Set by
// apikeyauth.Middleware; absent on JWT-authenticated (web) requests.
func WithAPIKeyID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, apiKeyIDKey{}, id)
}

// APIKeyIDFromContext returns the authenticating API key's id, or nil when the
// request was not API-key authenticated. The pointer return is deliberate: it
// maps straight onto the nullable usage_events.api_key_id column, so a web turn
// stores SQL NULL rather than the empty string.
func APIKeyIDFromContext(ctx context.Context) *string {
	id, ok := ctx.Value(apiKeyIDKey{}).(string)
	if !ok || id == "" {
		return nil
	}
	return &id
}

type Middleware struct {
	secret    string
	blacklist *Blacklist
}

func NewMiddleware(secret string, blacklist *Blacklist) *Middleware {
	return &Middleware{secret: secret, blacklist: blacklist}
}

func (m *Middleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		authHeader := r.Header.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Authentication required"})
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")

		claims, err := ParseToken(tokenStr, m.secret)
		if err != nil {
			logctx.From(ctx).Warn("auth.jwt_invalid", "error", err.Error())
			httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Invalid or expired token"})
			return
		}

		checks := m.blacklist.CheckAll(ctx, claims.JTI, claims.ID, claims.IssuedAt)
		if checks.IsBlacklisted {
			logctx.From(ctx).Warn("auth.token_revoked", "user_id", claims.ID, "jti", claims.JTI)
			httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Token has been revoked"})
			return
		}
		if checks.IsTokenBeforeServerBoot {
			logctx.From(ctx).Warn("auth.token_pre_boot", "user_id", claims.ID, "jti", claims.JTI)
			httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Token issued before server restart"})
			return
		}
		switch verdict, err := m.checkSession(ctx, claims, checks, sessionCached); verdict {
		case sessionUnknown:
			// Fail closed, but as a temporary failure.
			logctx.From(ctx).ErrorContext(ctx, "auth.session_version_unavailable", "user_id", claims.ID, "jti", claims.JTI, "error", err)
			WriteSessionUnavailable(ctx, w)
			return
		case sessionEnded:
			logctx.From(ctx).Warn("auth.token_user_invalidated", "user_id", claims.ID, "jti", claims.JTI)
			httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Token has been invalidated"})
			return
		}

		ctx = WithUser(ctx, claims)
		// Make the resolved user ID visible to outer middleware (e.g.
		// the access-log wrapper) that runs before this handler returns
		// but after the inner chain finishes — see logctx.UserIDCapture.
		logctx.SetCapturedUserID(ctx, claims.ID)
		// Debug, not Info: this fires on every authenticated request. The access
		// log already records the (now-captured) user ID per request, so emitting
		// a successful-validation line at Info is pure low-signal volume in prod.
		// Failures stay at Warn below — those are the lines worth alerting on.
		logctx.From(ctx).Debug("auth.jwt_validated", "user_id", claims.ID, "jti", claims.JTI)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// OptionalAuth parses a JWT token if present but does not reject unauthenticated requests.
// If the token is valid, the user claims are added to the context. Otherwise, the request
// proceeds without user claims.
func (m *Middleware) OptionalAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		claims, err := ParseToken(tokenStr, m.secret)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}

		ctx := r.Context()
		checks := m.blacklist.CheckAll(ctx, claims.JTI, claims.ID, claims.IssuedAt)
		if checks.IsBlacklisted || checks.IsTokenBeforeServerBoot {
			next.ServeHTTP(w, r)
			return
		}
		if verdict, _ := m.checkSession(ctx, claims, checks, sessionCached); verdict != sessionValid {
			next.ServeHTTP(w, r)
			return
		}

		ctx = WithUser(ctx, claims)
		logctx.SetCapturedUserID(ctx, claims.ID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ErrSessionDenied marks a revalidation that found the session ended. Any
// other revalidation error means the session could not be checked.
var ErrSessionDenied = errors.New("session ended")

// RevalidateSession checks whether an authenticated JWT may still authorize
// a long-lived request. Role changes and account disablement end the session
// in the same transaction, so the original role is usable only on a match.
func (m *Middleware) RevalidateSession(ctx context.Context, claims *Claims) error {
	return m.revalidateSession(ctx, claims, sessionStream)
}

// RevalidateSessionForWrite checks the session immediately before a side
// effect. It starts its own generation read even if a poll is in flight.
func (m *Middleware) RevalidateSessionForWrite(ctx context.Context, claims *Claims) error {
	return m.revalidateSession(ctx, claims, sessionWrite)
}

func (m *Middleware) revalidateSession(ctx context.Context, claims *Claims, mode sessionCheckMode) error {
	if time.Now().Unix() >= claims.ExpiresAt {
		return fmt.Errorf("authentication expired: %w", ErrSessionDenied)
	}
	checks := m.blacklist.CheckAll(ctx, claims.JTI, claims.ID, claims.IssuedAt)
	if checks.IsBlacklisted || checks.IsTokenBeforeServerBoot {
		if checks.Unavailable {
			return errors.New("authentication could not be checked")
		}
		return fmt.Errorf("authentication revoked: %w", ErrSessionDenied)
	}
	verdict, err := m.checkSession(ctx, claims, checks, mode)
	if err != nil {
		return fmt.Errorf("revalidate authentication: %w", err)
	}
	if verdict != sessionValid {
		return fmt.Errorf("authentication invalidated: %w", ErrSessionDenied)
	}
	return nil
}

// sessionVerdict is checkSession's answer.
type sessionVerdict int

const (
	sessionValid   sessionVerdict = iota
	sessionEnded                  // revoked: password, role or name changed, account disabled or deleted
	sessionUnknown                // the generation could not be read
)

type sessionCheckMode int

const (
	sessionCached sessionCheckMode = iota
	sessionStream
	sessionWrite
)

// checkSession decides whether the token's session is still the user's.
//
// The session generation decides: a token is valid only while the generation
// it carries (0 for a token issued before generations existed) is the user's
// current users.session_version — a deleted or disabled account has none.
// Every revocation raises it in the same transaction as the change (a
// database trigger covers writers that do not), so a token issued under an
// older generation is refused however its issuance interleaved with the
// change, a rolled-back change ends nothing, a lost Redis cutoff revives
// nothing (SessionVersions.Matches names the window its cache leaves), and a
// login in the same second as a revocation passes.
//
// The per-user Redis cutoff refuses on its own only where no generation can:
// a token without a generation issued before it (millisecond rule), and a
// token with one issued in an earlier second than a legacy cutoff — one
// written by a server that does not raise generations (rolling upgrade), with
// no generation-aware marker. Every cutoff tells the generation cache that a
// revocation happened.
func (m *Middleware) checkSession(ctx context.Context, claims *Claims, checks CheckAllResult, mode sessionCheckMode) (sessionVerdict, error) {
	versions := m.blacklist.SessionVersions()
	if versions != nil {
		versions.ObserveCutoff(claims.ID, checks.UserCutoffMs)
	}
	if claims.HasSessionVersion {
		if checks.UserCutoffLegacy && checks.UserCutoffMs >= (claims.IssuedAt+1)*1000 {
			return sessionEnded, nil
		}
	} else if checks.IsUserTokenInvalidated {
		return sessionEnded, nil
	}
	if versions == nil {
		// No generation source configured (unit tests): the cutoff alone.
		return sessionValid, nil
	}
	var ok bool
	var err error
	switch mode {
	case sessionWrite:
		var entry *sessionVersionEntry
		entry, err = versions.readUnshared(ctx, claims.ID, checks.UserCutoffMs)
		ok = entry != nil && entry.found && entry.version == claims.SessionVersion
	case sessionStream:
		// Check the row even when Redis has no cutoff (or it's been lost).
		// Simultaneous streams for one user can share a fresh read.
		var entry *sessionVersionEntry
		entry, _, err = versions.read(ctx, claims.ID, checks.UserCutoffMs, "stream")
		ok = entry != nil && entry.found && entry.version == claims.SessionVersion
	default:
		ok, err = versions.Matches(ctx, claims.ID, checks.UserCutoffMs, claims.SessionVersion)
	}
	switch {
	case err != nil:
		return sessionUnknown, err
	case !ok:
		return sessionEnded, nil
	}
	return sessionValid, nil
}

// WriteSessionUnavailable answers a request whose session generation could
// not be read: 503, not 401 — the session may well be valid, so the client
// must not treat it as logged out.
func WriteSessionUnavailable(ctx context.Context, w http.ResponseWriter) {
	httputil.WriteJSONCtx(ctx, w, http.StatusServiceUnavailable, map[string]string{"error": "Authentication temporarily unavailable"})
}

func (m *Middleware) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			user := UserFromContext(ctx)
			if user == nil {
				httputil.WriteJSONCtx(ctx, w, http.StatusUnauthorized, map[string]string{"error": "Authentication required"})
				return
			}

			// Superadmin bypasses every RequireRole guard. Hoisted out of the
			// loop so the override is obvious to anyone scanning new
			// RequireRole call sites — adding a role here implicitly grants
			// it to superadmin without the caller having to opt in.
			if user.Role == RoleSuperAdmin {
				next.ServeHTTP(w, r)
				return
			}

			for _, role := range roles {
				if user.Role == role {
					next.ServeHTTP(w, r)
					return
				}
			}

			logctx.From(ctx).Warn("auth.permission_denied",
				"user_id", user.ID,
				"user_role", user.Role,
				"required_roles", roles,
				"path", r.URL.Path,
				"method", r.Method,
			)
			httputil.WriteJSONCtx(ctx, w, http.StatusForbidden, map[string]string{"error": "Insufficient permissions"})
		})
	}
}

func UserFromContext(ctx context.Context) *Claims {
	user, _ := ctx.Value(userKey{}).(*Claims)
	return user
}

// RoleChain returns the standard Authenticate → RequireRole composition used
// by every role-gated route group (admin, superadmin, api-key). Extracted out
// of routes.go so the wiring can be exercised directly in unit tests without
// standing up the full server infra dependency tree.
func RoleChain(mw *Middleware, roles ...string) func(http.HandlerFunc) http.Handler {
	return func(h http.HandlerFunc) http.Handler {
		return mw.Authenticate(mw.RequireRole(roles...)(http.HandlerFunc(h)))
	}
}
