package eval

import (
	"crypto/sha256"
	"encoding/hex"
)

// HashFixtureContent returns the lowercase hex sha256 of the given bytes.
// Used when fixture content is in-memory (uploaded via HTTP) rather than on disk.
func HashFixtureContent(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
