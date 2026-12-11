package siteconfig

import (
	"context"
	"strconv"
	"strings"
)

// BatchReader is the optional extension implemented by stores that can fetch
// multiple site_configs values in a single round-trip. Callers that use a
// per-key `Reader` interface in their public surface can type-assert it to
// `BatchReader` on the hot path; production stores (e.g. chat.PGStore)
// satisfy both, test fakes typically satisfy only the per-key form and fall
// back to per-key reads.
//
// Hoisted here so the chat and vector packages can share a single source of
// truth — divergent local re-declarations meant a method-signature change on
// the concrete store would update one consumer and silently break the other.
type BatchReader interface {
	GetSiteConfigValues(ctx context.Context, keys []string) (map[string]*string, error)
}

// Reader is the minimal site-config interface for a global setting.
type Reader interface {
	GetSiteConfigValue(ctx context.Context, key string) (*string, error)
}

// ParseBool parses a trimmed, case-insensitive "true"/"1"/"false"/"0" into a
// bool, falling back to def when v is nil or unparseable. Operators may set
// "True", " false ", etc.; everything else returns def.
func ParseBool(v *string, def bool) bool {
	if v == nil {
		return def
	}
	switch strings.ToLower(strings.TrimSpace(*v)) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		return def
	}
}

// ParseInt parses a trimmed integer clamped to [lo, hi]. Falls back to def
// when v is nil, doesn't parse, or sits outside [lo, hi].
func ParseInt(v *string, def, lo, hi int) int {
	if v == nil {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(*v))
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

// ReadBool returns the parsed boolean value of key, or def when the reader is
// nil, the key is missing, the read errors, or the value parses to neither
// "true"/"1" nor "false"/"0". Comparison is case-insensitive and
// whitespace-trimmed so operators can set "True", " false ", etc.
func ReadBool(ctx context.Context, r Reader, key string, def bool) bool {
	if r == nil {
		return def
	}
	v, err := r.GetSiteConfigValue(ctx, key)
	if err != nil {
		return def
	}
	return ParseBool(v, def)
}

// ReadInt returns the parsed integer value of key, clamped to [lo, hi]. Falls
// back to def when the reader is nil, the key is missing, the read errors,
// the value doesn't parse, or the parsed value is outside [lo, hi].
func ReadInt(ctx context.Context, r Reader, key string, def, lo, hi int) int {
	if r == nil {
		return def
	}
	v, err := r.GetSiteConfigValue(ctx, key)
	if err != nil {
		return def
	}
	return ParseInt(v, def, lo, hi)
}
