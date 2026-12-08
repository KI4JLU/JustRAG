package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/justrag/go-backend/internal/logctx"
)

const (
	tokenBlacklistPrefix  = "token:blacklist:"
	userInvalidatedPrefix = "user:tokens:invalidated:"
	// userGenCutoffPrefix marks a cutoff written by a server that raises
	// session generations: it holds the same value as the cutoff. A cutoff
	// without a matching marker comes from a server that does not
	// (legacy), and only such a cutoff refuses a token whose generation is
	// current. Servers of the previous version never read the marker.
	userGenCutoffPrefix = "user:tokens:invalidated:gen:"
	serverBootKey       = "server:boot:timestamp"
)

// ErrKeyNotFound is returned by BlacklistStore.Get (and StringCmd.Result via
// the pipeline path) when the requested key is absent. It MUST be distinct
// from generic transport errors so callers can distinguish "the key has
// naturally expired / was never set" from "Redis is unreachable" — the former
// means there is no constraint to enforce, the latter is what fail-closed
// production behaviour is for.
var ErrKeyNotFound = errors.New("auth: key not found")

type BlacklistStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, value any, expiration time.Duration) error
	Exists(ctx context.Context, keys ...string) (int64, error)
	Pipeline(ctx context.Context, fn func(pipe PipelineExecer) error) error
}

// PipelineExecer abstracts a Redis pipeline for batching commands.
type PipelineExecer interface {
	Get(ctx context.Context, key string) StringCmd
	Exists(ctx context.Context, keys ...string) IntCmd
}

// StringCmd abstracts the result of a string command.
type StringCmd interface {
	Result() (string, error)
}

// IntCmd abstracts the result of an integer command.
type IntCmd interface {
	Result() (int64, error)
}

type Blacklist struct {
	store        BlacklistStore
	isProduction bool
	// versions, when set, decides tokens that carry a session generation
	// (see SetSessionVersions); nil leaves every token to the cutoff.
	versions *SessionVersions
}

func NewBlacklist(store BlacklistStore, isProduction bool) *Blacklist {
	return &Blacklist{store: store, isProduction: isProduction}
}

// SetSessionVersions makes the users' session generations the authority for
// tokens that carry one: such a token is valid while its generation is the
// user's current one, and the per-user cutoff only tells this process when to
// read the generation again. Call it before serving requests.
func (b *Blacklist) SetSessionVersions(v *SessionVersions) {
	b.versions = v
}

// SessionVersions returns the generation cache set by SetSessionVersions, or
// nil.
func (b *Blacklist) SessionVersions() *SessionVersions {
	return b.versions
}

func (b *Blacklist) Add(ctx context.Context, jti string, expiresAt time.Time) {
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return
	}
	key := tokenBlacklistPrefix + jti
	if err := b.store.Set(ctx, key, "1", ttl); err != nil {
		slog.Error("failed to blacklist token", "jti", jti, "error", err)
	}
}

func (b *Blacklist) IsBlacklisted(ctx context.Context, jti string) bool {
	key := tokenBlacklistPrefix + jti
	count, err := b.store.Exists(ctx, key)
	if err != nil {
		slog.Error("failed to check blacklist", "jti", jti, "error", err)
		return b.isProduction
	}
	return count > 0
}

// InvalidateUserTokens is RevokeUserTokens for a caller that only logs a
// failure: the change that ends the sessions has committed already.
func (b *Blacklist) InvalidateUserTokens(ctx context.Context, userID string) {
	if err := b.RevokeUserTokens(ctx, userID); err != nil {
		logctx.From(ctx).ErrorContext(ctx, "failed to invalidate user tokens", "userId", userID, "error", err)
	}
}

// RevokeUserTokens announces that userID's sessions ended: it drops this
// process's cached session generation and writes the per-user cutoff that
// makes every process read it again. Call it after the change that raised
// users.session_version committed — the generation, not this cutoff, refuses
// a token that carries one, so a failure here delays the refusal in other
// processes by at most the cache TTL. A token without a generation (issued
// before generations existed) is refused when issued before the cutoff. The
// marker lives as long as a token can (24h).
//
// The marker goes first: a cutoff that lands without it reads as legacy,
// which only refuses more (tokens issued in earlier seconds), never less.
func (b *Blacklist) RevokeUserTokens(ctx context.Context, userID string) error {
	if b.versions != nil {
		b.versions.Forget(userID)
	}
	nowMs := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if err := b.store.Set(ctx, userGenCutoffPrefix+userID, nowMs, 24*time.Hour); err != nil {
		return fmt.Errorf("revoke user tokens: marker: %w", err)
	}
	if err := b.store.Set(ctx, userInvalidatedPrefix+userID, nowMs, 24*time.Hour); err != nil {
		return fmt.Errorf("revoke user tokens: %w", err)
	}
	return nil
}

func (b *Blacklist) IsUserTokenInvalidated(ctx context.Context, userID string, tokenIAT int64) bool {
	return tokenIAT*1000 < b.userCutoff(ctx, userID)
}

// userCutoff returns userID's revocation cutoff in Unix ms, 0 when none is
// set or it cannot be read.
func (b *Blacklist) userCutoff(ctx context.Context, userID string) int64 {
	val, err := b.store.Get(ctx, userInvalidatedPrefix+userID)
	if err != nil {
		return 0
	}
	cutoff, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return 0
	}
	return cutoff
}

// legacyCutoff reports whether cutoff (the raw cutoff value, "" = none) was
// written without a generation marker of the same value.
func legacyCutoff(cutoff, marker string) bool {
	return cutoff != "" && marker != cutoff
}

func (b *Blacklist) RecordServerBoot(ctx context.Context) {
	nowMs := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if err := b.store.Set(ctx, serverBootKey, nowMs, 25*time.Hour); err != nil {
		slog.Error("failed to record server boot", "error", err)
	}
}

func (b *Blacklist) IsTokenBeforeServerBoot(ctx context.Context, tokenIAT int64) bool {
	val, err := b.store.Get(ctx, serverBootKey)
	if err != nil {
		// Boot key naturally expired (TTL=25h) or was never set: there is no
		// constraint to enforce. Returning b.isProduction here previously
		// rejected every token after ~25h of uptime.
		if errors.Is(err, ErrKeyNotFound) {
			return false
		}
		return b.isProduction
	}

	bootTime, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return b.isProduction
	}

	tokenIssuedMs := tokenIAT * 1000
	return tokenIssuedMs < bootTime
}

// CheckAllResult holds the results of all three blacklist checks.
type CheckAllResult struct {
	IsBlacklisted           bool
	IsUserTokenInvalidated  bool
	IsTokenBeforeServerBoot bool
	// UserCutoffMs is the user's revocation cutoff (Unix ms), 0 when none is
	// set or it could not be read.
	UserCutoffMs int64
	// UserCutoffLegacy is true when that cutoff was written by a server that
	// does not raise session generations (no matching marker).
	UserCutoffLegacy bool
	// Unavailable is true when Redis could not answer the blacklist or boot
	// check, so a refusal may only be the fail-closed default.
	Unavailable bool
}

// CheckAll performs all three token validity checks in a single Redis pipeline.
// On pipeline error, falls back to individual checks.
func (b *Blacklist) CheckAll(ctx context.Context, jti, userID string, tokenIAT int64) CheckAllResult {
	blacklistKey := tokenBlacklistPrefix + jti
	userKey := userInvalidatedPrefix + userID

	var existsCmd IntCmd
	var userValCmd StringCmd
	var markerCmd StringCmd
	var bootValCmd StringCmd

	err := b.store.Pipeline(ctx, func(pipe PipelineExecer) error {
		existsCmd = pipe.Exists(ctx, blacklistKey)
		userValCmd = pipe.Get(ctx, userKey)
		markerCmd = pipe.Get(ctx, userGenCutoffPrefix+userID)
		bootValCmd = pipe.Get(ctx, serverBootKey)
		return nil
	})

	if err != nil {
		// Fallback to individual checks on pipeline error.
		cutoff := b.userCutoff(ctx, userID)
		raw, _ := b.store.Get(ctx, userKey)
		marker, _ := b.store.Get(ctx, userGenCutoffPrefix+userID)
		return CheckAllResult{
			IsBlacklisted:           b.IsBlacklisted(ctx, jti),
			IsUserTokenInvalidated:  tokenIAT*1000 < cutoff,
			IsTokenBeforeServerBoot: b.IsTokenBeforeServerBoot(ctx, tokenIAT),
			UserCutoffMs:            cutoff,
			UserCutoffLegacy:        cutoff != 0 && legacyCutoff(raw, marker),
			Unavailable:             true,
		}
	}

	var result CheckAllResult

	// Check blacklist
	count, err := existsCmd.Result()
	if err != nil {
		result.IsBlacklisted = b.isProduction
		result.Unavailable = true
	} else {
		result.IsBlacklisted = count > 0
	}

	// Check user token invalidation
	val, err := userValCmd.Result()
	if err == nil {
		if invalidatedAt, parseErr := strconv.ParseInt(val, 10, 64); parseErr == nil {
			tokenIssuedMs := tokenIAT * 1000
			result.IsUserTokenInvalidated = tokenIssuedMs < invalidatedAt
			result.UserCutoffMs = invalidatedAt
			marker, _ := markerCmd.Result()
			result.UserCutoffLegacy = legacyCutoff(val, marker)
		}
	}

	// Check server boot. Treat key-missing as "no constraint" — the 25h TTL
	// will outlive any still-valid 24h JWT, so an absent key means the
	// invalidate-on-restart guard has aged out naturally and there is nothing
	// to enforce. Only genuine transport errors fall through to b.isProduction.
	val, err = bootValCmd.Result()
	if err != nil {
		if errors.Is(err, ErrKeyNotFound) {
			result.IsTokenBeforeServerBoot = false
		} else {
			result.IsTokenBeforeServerBoot = b.isProduction
			result.Unavailable = true
		}
	} else {
		if bootTime, parseErr := strconv.ParseInt(val, 10, 64); parseErr == nil {
			tokenIssuedMs := tokenIAT * 1000
			result.IsTokenBeforeServerBoot = tokenIssuedMs < bootTime
		} else {
			result.IsTokenBeforeServerBoot = b.isProduction
		}
	}

	return result
}
