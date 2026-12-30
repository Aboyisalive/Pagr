// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testParams() PasswordParams {
	return PasswordParams{MemoryKiB: 1024, Iterations: 2, Parallelism: 1, SaltLength: 16, KeyLength: 32}
}

func TestDefaultPasswordParamsMatchPlan(t *testing.T) {
	p := DefaultPasswordParams()
	assert.Equal(t, uint32(64*1024), p.MemoryKiB)
	assert.Equal(t, uint32(3), p.Iterations)
	assert.Equal(t, uint8(2), p.Parallelism)
	require.NoError(t, p.Validate())
}

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("not-a-real-password-test-fixture", testParams())
	require.NoError(t, err)

	// PHC format with the cost parameters encoded.
	assert.True(t, strings.HasPrefix(hash, "$argon2id$v=19$m=1024,t=2,p=1$"), "hash %q", hash)
	parts := strings.Split(hash, "$")
	require.Len(t, parts, 6)
	assert.NotContains(t, hash, "correct horse")

	ok, err := VerifyPassword("not-a-real-password-test-fixture", hash)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = VerifyPassword("wrong password", hash)
	require.NoError(t, err)
	assert.False(t, ok)

	ok, err = VerifyPassword("", hash)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestHashPasswordUsesRandomSalt(t *testing.T) {
	a, err := HashPassword("same password", testParams())
	require.NoError(t, err)
	b, err := HashPassword("same password", testParams())
	require.NoError(t, err)
	assert.NotEqual(t, a, b)

	for _, h := range []string{a, b} {
		ok, err := VerifyPassword("same password", h)
		require.NoError(t, err)
		assert.True(t, ok)
	}
}

func TestVerifyPasswordHonoursEncodedParams(t *testing.T) {
	// A hash created with different (still valid) parameters verifies.
	p := testParams()
	p.MemoryKiB = 2048
	p.Iterations = 1
	hash, err := HashPassword("pw-12345678", p)
	require.NoError(t, err)
	ok, err := VerifyPassword("pw-12345678", hash)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestVerifyPasswordMalformedHashes(t *testing.T) {
	cases := []string{
		"",
		"not-a-hash",
		"$argon2id$v=19$m=1024,t=2,p=1$onlysalt",
		"$argon2i$v=19$m=1024,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=42$m=1024,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=0,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=1024,t=0,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=1024,t=2,p=0$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=1024,t=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$x=1024,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=1024,t=2,p=1$!!!$aGFzaA",
		"$argon2id$v=19$m=1024,t=2,p=1$c2FsdA$!!!",
		"$argon2id$v=19$m=999999999,t=2,p=1$c2FsdA$aGFzaA",
	}
	for _, tc := range cases {
		ok, err := VerifyPassword("whatever", tc)
		assert.False(t, ok, "%q", tc)
		assert.Error(t, err, "%q", tc)
	}
}

func TestHashPasswordValidation(t *testing.T) {
	_, err := HashPassword("", testParams())
	assert.Error(t, err)

	bad := testParams()
	bad.MemoryKiB = 2 // below 8 KiB per lane
	_, err = HashPassword("pw-12345678", bad)
	assert.Error(t, err)

	// Zero fields fall back to defaults (only cost fields exercised here
	// via a fully zero value would use production params; just check the
	// empty-password and validate paths).
	assert.Error(t, PasswordParams{MemoryKiB: 0, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}.Validate())
}

func TestDummyPasswordHash(t *testing.T) {
	h := DummyPasswordHash(testParams())
	assert.True(t, strings.HasPrefix(h, "$argon2id$"))
	assert.Equal(t, h, DummyPasswordHash(testParams()), "cached per params")

	ok, err := VerifyPassword("pagr-timing-dummy-password", h)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = VerifyPassword("some real attempt", h)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestSessionTokens(t *testing.T) {
	raw1, hash1, err := NewSessionToken()
	require.NoError(t, err)
	raw2, hash2, err := NewSessionToken()
	require.NoError(t, err)

	assert.Len(t, raw1, 43) // 32 bytes, raw base64url
	assert.NotEqual(t, raw1, raw2)
	assert.NotEqual(t, hash1, hash2)
	assert.Equal(t, 64, len(hash1)) // hex SHA-256
	assert.NotContains(t, hash1, raw1)
	assert.Equal(t, hash1, HashSessionToken(raw1))

	assert.True(t, SessionTokenHashEqual(hash1, HashSessionToken(raw1)))
	assert.False(t, SessionTokenHashEqual(hash1, hash2))
	assert.False(t, SessionTokenHashEqual(hash1, ""))
}
