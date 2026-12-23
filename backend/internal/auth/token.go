// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// SessionTokenBytes is the entropy of a session token: 32 random bytes,
// base64url-encoded (43 characters) in the cookie.
const SessionTokenBytes = 32

// NewSessionToken returns a fresh random session token and the hex
// SHA-256 hash that is stored at rest. The raw token is only ever held in
// the HttpOnly cookie; the database stores just the hash.
func NewSessionToken() (raw string, hash string, err error) {
	b := make([]byte, SessionTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("auth: read token randomness: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(b)
	return raw, HashSessionToken(raw), nil
}

// HashSessionToken returns the at-rest representation of a session token:
// the hex encoding of its SHA-256 digest.
func HashSessionToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// SessionTokenHashEqual compares two at-rest token hashes in constant time.
func SessionTokenHashEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
