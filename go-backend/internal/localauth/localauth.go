// Package localauth holds the primitives of local (username + password)
// accounts shared by the login, the profile route, the admin users panel and
// the public password-setup page: the local-login switch, the password rule
// and the one-time setup tokens.
package localauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// EnabledKey is the global-only site_config key that switches local password
// login on ("true", the default when unset) or off ("false"). Superadmins
// always keep local login (break-glass).
const EnabledKey = "local_auth_enabled"

// envDisableKey is the deprecated environment override: DISABLE_LOCAL_AUTH=true
// switches local login off regardless of EnabledKey.
const envDisableKey = "DISABLE_LOCAL_AUTH"

// ConfigReader reads one site_config value; nil when the key is unset.
type ConfigReader interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}

// EnvDisabled reports whether the deprecated DISABLE_LOCAL_AUTH override is
// set. It wins over the admin setting.
func EnvDisabled() bool { return os.Getenv(envDisableKey) == "true" }

// Enabled reports whether local login is on for non-superadmins: the env
// override is unset and the admin setting is not "false". An unset setting
// is on; a failed read is an error, and callers fail closed on it, so a
// stored "false" is never bypassed by a database hiccup.
func Enabled(ctx context.Context, r ConfigReader) (bool, error) {
	if EnvDisabled() {
		return false, nil
	}
	if r == nil {
		return true, nil
	}
	v, err := r.GetSiteConfigValue(ctx, EnabledKey)
	if err != nil {
		return false, fmt.Errorf("localauth: read %s: %w", EnabledKey, err)
	}
	return v == nil || *v != "false", nil
}

// reservedUsernames are the accounts the env seed (cmd/migrate) upserts by
// username. An app-managed account must never hold one: the next migrate
// would overwrite its password and role (superadmin for admin).
var reservedUsernames = []string{"admin", "ilias-lfassistant"}

// IsSystemAccount reports whether an account is one the env seed manages: a
// local account holding a seed username exactly, the row cmd/migrate's
// upsert finds (users.username is unique as written, so a legacy local
// „Admin" is a different, ordinary account). The seed resets its password
// and role, and an external system (the /owui plugin's API key) or the
// recovery path (admin) depends on it, so the app does not reset, disable,
// re-role or delete it. An LDAP or OIDC account with the name is not one.
// New names are refused in any case by IsReservedUsername.
func IsSystemAccount(username, authMethod string) bool {
	return authMethod == "local" && slices.Contains(reservedUsernames, username)
}

// IsReservedUsername reports whether name is a seed username in any case.
func IsReservedUsername(name string) bool {
	for _, r := range reservedUsernames {
		if strings.EqualFold(name, r) {
			return true
		}
	}
	return false
}

// MinPasswordRunes and MaxPasswordBytes bound a new local password. The upper
// bound is bcrypt's input limit: a longer password is refused rather than
// silently truncated or failing to hash.
const (
	MinPasswordRunes = 8
	MaxPasswordBytes = 72
)

// BcryptCost is the cost new local passwords are hashed with.
const BcryptCost = 12

var hashCost = BcryptCost

// HashPassword hashes a new local password.
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), hashCost)
	return string(h), err
}

// UseFastHashInTests lowers the cost of HashPassword for a test binary: one
// hash at BcryptCost takes seconds under the race detector. Call it from an
// init of the test package. It panics anywhere else.
func UseFastHashInTests() {
	if !testing.Testing() {
		panic("localauth: UseFastHashInTests called outside a test")
	}
	hashCost = bcrypt.MinCost
}

// ValidatePassword returns a user-facing reason when pw is not acceptable as
// a new password, or "" when it is.
func ValidatePassword(pw string) string {
	if utf8.RuneCountInString(pw) < MinPasswordRunes {
		return fmt.Sprintf("password must be at least %d characters", MinPasswordRunes)
	}
	if len(pw) > MaxPasswordBytes {
		return fmt.Sprintf("password must be at most %d bytes", MaxPasswordBytes)
	}
	return ""
}

// Token purposes, the values of user_password_tokens.purpose.
const (
	PurposeSetup = "setup"
	PurposeReset = "reset"
)

// TokenTTL is how long a setup or reset link stays usable.
const TokenTTL = 72 * time.Hour

// NewToken returns a fresh random token (32 bytes, base64url, for the link)
// and the hash to store.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("localauth: new token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

// HashToken is the stored form of a token: hex SHA-256. A plain hash (not
// bcrypt) is enough because the token carries 256 random bits, and it lets
// the lookup be an indexed equality match.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
