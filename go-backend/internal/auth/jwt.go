package auth

import (
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// ClaimSessionVersion is the JWT claim that carries the session generation
// (users.session_version) a token was issued under.
const ClaimSessionVersion = "sv"

type Claims struct {
	ID        string
	Username  string
	Role      string
	JTI       string
	IssuedAt  int64
	ExpiresAt int64
	// SessionVersion is the user's session generation at issue time.
	// HasSessionVersion is false for a token issued before generations
	// existed; such a token counts as generation 0.
	SessionVersion    int64
	HasSessionVersion bool
}

func ParseToken(tokenStr, secret string) (*Claims, error) {
	token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(secret), nil
	},
		// Defense in depth. The keyfunc above already rejects non-HMAC methods,
		// but WithValidMethods enforces it structurally (before the keyfunc runs)
		// so the guard survives a future keyfunc refactor. HS256 is the only
		// method this service ever issues (authhandler.signToken).
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		// Without this, a token carrying no `exp` claim validates as
		// never-expiring. Every token we issue sets exp, so this changes no
		// current behaviour — it hard-guards against a future issuance path
		// that forgets it, which would otherwise mint immortal credentials.
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, fmt.Errorf("invalid token: %w", err)
	}

	mapClaims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token claims")
	}

	return extractClaims(mapClaims)
}

func DecodeTokenUnverified(tokenStr string) (*Claims, error) {
	parser := jwt.NewParser(jwt.WithoutClaimsValidation())
	token, _, err := parser.ParseUnverified(tokenStr, jwt.MapClaims{})
	if err != nil {
		return nil, fmt.Errorf("failed to decode token: %w", err)
	}

	mapClaims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("invalid token claims")
	}

	return extractClaims(mapClaims)
}

func extractClaims(m jwt.MapClaims) (*Claims, error) {
	c := &Claims{}

	if v, ok := m["id"].(string); ok {
		c.ID = v
	}
	if v, ok := m["username"].(string); ok {
		c.Username = v
	}
	if v, ok := m["role"].(string); ok {
		c.Role = v
	}
	if v, ok := m["jti"].(string); ok {
		c.JTI = v
	}
	if v, ok := m["iat"].(float64); ok {
		c.IssuedAt = int64(v)
	}
	if v, ok := m["exp"].(float64); ok {
		c.ExpiresAt = int64(v)
	}
	if raw, present := m[ClaimSessionVersion]; present {
		v, ok := raw.(float64)
		if !ok || v < 0 || v != float64(int64(v)) {
			return nil, fmt.Errorf("invalid token claims: malformed %s", ClaimSessionVersion)
		}
		c.SessionVersion, c.HasSessionVersion = int64(v), true
	}

	// Required fields. Without id the request has no subject to authorize;
	// without role RequireRole always fails closed (acceptable, but the token
	// is unusable); without jti the blacklist lookup keys on an empty string
	// and silently bypasses revocation — the actual security gap.
	if c.ID == "" {
		return nil, fmt.Errorf("invalid token claims: missing id")
	}
	if c.Role == "" {
		return nil, fmt.Errorf("invalid token claims: missing role")
	}
	if c.JTI == "" {
		return nil, fmt.Errorf("invalid token claims: missing jti")
	}

	return c, nil
}
