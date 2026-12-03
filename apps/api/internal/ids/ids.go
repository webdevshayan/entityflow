// Package ids holds the shared random identifier helper used by every store
// that mints record ids.
package ids

import (
	"crypto/rand"
	"encoding/hex"
)

// New returns a random 128-bit hex id (no UUID dependency needed).
func New() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand failure is unrecoverable for identity
	}

	return hex.EncodeToString(buf)
}
