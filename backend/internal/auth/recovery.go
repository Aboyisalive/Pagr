// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Recovery codes (Stage 0.4): single-use, 10 per set, 12 characters from a
// 32-character unambiguous (Crockford-style) alphabet — no I, L, O or U, so
// codes survive being read aloud or transcribed by hand. Displayed grouped
// as XXXX-XXXX-XXXX. Only a domain-separated SHA-256 hash is ever stored;
// the plain code is returned exactly once and never logged.

const (
	// RecoveryCodeCount is the number of codes in a freshly generated set.
	RecoveryCodeCount = 10
	// RecoveryCodeLength is the number of alphabet characters per code.
	RecoveryCodeLength = 12
	// recoveryCodeAlphabet is the 32-char Crockford base32 alphabet
	// (digits plus letters excluding I, L, O, U).
	recoveryCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	// recoveryCodeDomain separates recovery-code hashes from session
	// token (and any other SHA-256) hashes.
	recoveryCodeDomain = "pagr-recovery-code:"
)

var recoveryCodeAlphabetSet = func() map[rune]bool {
	m := make(map[rune]bool, len(recoveryCodeAlphabet))
	for _, r := range recoveryCodeAlphabet {
		m[r] = true
	}
	return m
}()

// GenerateRecoveryCodes returns a fresh set of RecoveryCodeCount distinct
// formatted codes (XXXX-XXXX-XXXX). Each character is drawn with
// crypto/rand as byte&31, which is uniform over a 32-character alphabet
// (256 is divisible by 32, so there is no modulo bias to correct).
func GenerateRecoveryCodes() ([]string, error) {
	codes := make([]string, 0, RecoveryCodeCount)
	seen := make(map[string]bool, RecoveryCodeCount)
	for len(codes) < RecoveryCodeCount {
		raw := make([]byte, RecoveryCodeLength)
		if _, err := rand.Read(raw); err != nil {
			return nil, fmt.Errorf("auth: read recovery code randomness: %w", err)
		}
		var b strings.Builder
		b.Grow(RecoveryCodeLength)
		for _, v := range raw {
			b.WriteByte(recoveryCodeAlphabet[v&31])
		}
		normalized := b.String()
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		codes = append(codes, FormatRecoveryCode(normalized))
	}
	return codes, nil
}

// FormatRecoveryCode renders a normalized 12-character code in display
// form XXXX-XXXX-XXXX. Input that is not exactly RecoveryCodeLength
// characters is returned unchanged (callers pass generated or normalized
// codes, which always have that length).
func FormatRecoveryCode(normalized string) string {
	if len(normalized) != RecoveryCodeLength {
		return normalized
	}
	return normalized[0:4] + "-" + normalized[4:8] + "-" + normalized[8:12]
}

// NormalizeRecoveryCode canonicalises user-entered code text: it
// uppercases, strips hyphens and spaces, and validates that the result is
// exactly RecoveryCodeLength characters from the recovery alphabet. The
// second result is false for malformed codes.
func NormalizeRecoveryCode(code string) (string, bool) {
	var b strings.Builder
	b.Grow(len(code))
	for _, r := range strings.ToUpper(code) {
		if r == '-' || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			continue
		}
		b.WriteRune(r)
	}
	normalized := b.String()
	if len(normalized) != RecoveryCodeLength {
		return "", false
	}
	for _, r := range normalized {
		if !recoveryCodeAlphabetSet[r] {
			return "", false
		}
	}
	return normalized, true
}

// HashRecoveryCode returns the at-rest representation of a normalized
// recovery code: the hex encoding of SHA-256 over a domain-separated
// string. Callers pass the output of NormalizeRecoveryCode (or the
// hyphen-stripped form of a generated code).
func HashRecoveryCode(normalized string) string {
	sum := sha256.Sum256([]byte(recoveryCodeDomain + normalized))
	return hex.EncodeToString(sum[:])
}
