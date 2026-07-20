// Package idgen generates RFC 4122 UUIDv4 identifiers using crypto/rand,
// avoiding a third-party UUID dependency for a single 15-line need.
package idgen

import (
	"crypto/rand"
	"fmt"
)

// NewV4 returns a random UUIDv4 string, e.g. "f47ac10b-58cc-4372-a567-0e02b2c3d479".
func NewV4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("idgen: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
