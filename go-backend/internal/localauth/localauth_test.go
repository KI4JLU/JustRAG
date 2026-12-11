package localauth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

type reader struct {
	v   *string
	err error
}

func (r reader) GetSiteConfigValue(context.Context, string) (*string, error) { return r.v, r.err }

func ptr(s string) *string { return &s }

// Oracle: the issue — on by default, "false" switches it off, the deprecated
// env var wins; a failed read is an error and reads as off (fail closed).
func TestEnabled(t *testing.T) {
	cases := []struct {
		name    string
		env     string
		r       ConfigReader
		want    bool
		wantErr bool
	}{
		{"no reader", "", nil, true, false},
		{"unset", "", reader{}, true, false},
		{"true", "", reader{v: ptr("true")}, true, false},
		{"false", "", reader{v: ptr("false")}, false, false},
		{"read error fails closed", "", reader{err: errors.New("db")}, false, true},
		{"env wins over true", "true", reader{v: ptr("true")}, false, false},
		{"env other value ignored", "1", reader{}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DISABLE_LOCAL_AUTH", tc.env)
			got, err := Enabled(context.Background(), tc.r)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("Enabled = %v, %v; want %v, err=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// Oracle: at least 8 characters (runes), at most bcrypt's 72 bytes.
func TestValidatePassword(t *testing.T) {
	cases := map[string]bool{
		"1234567":               false,
		"12345678":              true,
		"üüüüüüüü":              true, // 8 runes, 16 bytes
		strings.Repeat("a", 72): true,
		strings.Repeat("a", 73): false,
		strings.Repeat("ü", 37): false, // 74 bytes
	}
	for pw, ok := range cases {
		if got := ValidatePassword(pw) == ""; got != ok {
			t.Errorf("ValidatePassword(%q) ok = %v, want %v", pw, got, ok)
		}
	}
}

// Oracle: tokens are unique, URL-safe, and the hash is what HashToken gives.
func TestNewToken(t *testing.T) {
	a, ha, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _, _ := NewToken()
	if a == b || len(a) != 43 || strings.ContainsAny(a, "+/=") {
		t.Errorf("tokens %q %q: want distinct 43-char base64url", a, b)
	}
	if ha != HashToken(a) || ha == a || len(ha) != 64 {
		t.Errorf("hash %q does not match HashToken", ha)
	}
}

// Oracle: the seed's usernames, in any case.
func TestIsReservedUsername(t *testing.T) {
	for name, want := range map[string]bool{"admin": true, "Admin": true, "ILIAS-LfAssistant": true, "admin2": false, "tester": false} {
		if got := IsReservedUsername(name); got != want {
			t.Errorf("IsReservedUsername(%q) = %v, want %v", name, got, want)
		}
	}
}

// Oracle: the cost bcrypt reads back. This package leaves UseFastHashInTests
// alone, so this is the hash production writes.
func TestHashPasswordCost(t *testing.T) {
	t.Parallel()
	hash, err := HashPassword("a password")
	if err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != 12 {
		t.Fatalf("cost = %d, %v; want 12", cost, err)
	}
}
