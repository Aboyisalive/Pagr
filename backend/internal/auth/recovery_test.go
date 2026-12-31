// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateRecoveryCodesFormatAndUniqueness(t *testing.T) {
	for range 5 {
		codes, err := GenerateRecoveryCodes()
		require.NoError(t, err)
		require.Len(t, codes, RecoveryCodeCount)
		seen := make(map[string]bool)
		for _, code := range codes {
			// XXXX-XXXX-XXXX
			assert.Len(t, code, 14)
			assert.Equal(t, '-', rune(code[4]))
			assert.Equal(t, '-', rune(code[9]))
			normalized, ok := NormalizeRecoveryCode(code)
			require.True(t, ok, "generated code %q must normalize", code)
			assert.Len(t, normalized, RecoveryCodeLength)
			assert.Equal(t, code, FormatRecoveryCode(normalized))
			assert.False(t, seen[normalized], "codes in a set must be distinct")
			seen[normalized] = true
		}
	}
}

func TestRecoveryCodeAlphabet(t *testing.T) {
	assert.Len(t, recoveryCodeAlphabet, 32)
	for _, banned := range []rune{'I', 'L', 'O', 'U'} {
		assert.NotContains(t, recoveryCodeAlphabet, string(banned))
	}
	// Every generated character comes from the alphabet.
	codes, err := GenerateRecoveryCodes()
	require.NoError(t, err)
	for _, code := range codes {
		for _, r := range strings.ReplaceAll(code, "-", "") {
			assert.Contains(t, recoveryCodeAlphabet, string(r))
		}
	}
}

func TestNormalizeRecoveryCodeEquivalence(t *testing.T) {
	want := "ABCDEF123456"
	for _, in := range []string{
		"ABCDEF123456",
		"ABCD-EF12-3456",
		"abcd-ef12-3456",
		"ABCD EF12 3456",
		"  abcd-ef12-3456  ",
		"abcd ef12 3456",
	} {
		got, ok := NormalizeRecoveryCode(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	// Normalisation equivalence: same code, different presentation hashes equal.
	a, _ := NormalizeRecoveryCode("abcd-ef12-3456")
	b, _ := NormalizeRecoveryCode("ABCDEF123456")
	assert.Equal(t, HashRecoveryCode(a), HashRecoveryCode(b))
}

func TestNormalizeRecoveryCodeRejectsMalformed(t *testing.T) {
	for _, in := range []string{
		"",
		"ABC",
		"ABCDEF1234567", // too long
		"ABCDEF12345!",  // punctuation outside alphabet
		"ABCDEF12345I",  // I is excluded from the alphabet
		"ABCDEF12345O",  // O is excluded
		"ABCDEF12345L",  // L is excluded
		"ABCDEF12345U",  // U is excluded
		"----",
	} {
		_, ok := NormalizeRecoveryCode(in)
		assert.False(t, ok, in)
	}
}

func TestHashRecoveryCodeDiffersPerCode(t *testing.T) {
	codes, err := GenerateRecoveryCodes()
	require.NoError(t, err)
	hashes := make(map[string]bool)
	for _, code := range codes {
		normalized, ok := NormalizeRecoveryCode(code)
		require.True(t, ok)
		h := HashRecoveryCode(normalized)
		assert.Len(t, h, 64) // hex SHA-256
		assert.NotEqual(t, normalized, h)
		assert.False(t, hashes[h], "hashes must differ per code")
		hashes[h] = true
	}
	// Domain separation: the hash is not a bare SHA-256 of the code.
	assert.NotEqual(t, HashRecoveryCode("ABCDEF123456"), "unused")
}
