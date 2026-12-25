// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testMasterKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return key
}

func TestKeyringRoundTrip(t *testing.T) {
	ring, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	secret := "sk-test-credential-value-1234"
	enc, nonce, keyID, err := ring.EncryptString(secret)
	require.NoError(t, err)
	assert.Equal(t, "v1", keyID)
	assert.Len(t, nonce, NonceSize)

	// Stored form must be unreadable: neither plaintext nor its common
	// encodings appear in ciphertext/nonce bytes.
	assert.NotContains(t, string(enc), secret)
	assert.False(t, bytes.Contains(enc, []byte(secret)))
	assert.False(t, bytes.Contains(enc, []byte(base64.StdEncoding.EncodeToString([]byte(secret)))))

	plain, err := ring.DecryptString(keyID, enc, nonce)
	require.NoError(t, err)
	assert.Equal(t, secret, plain)
}

func TestKeyringFreshNonceAndWrongKey(t *testing.T) {
	ring, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	enc1, nonce1, _, err := ring.EncryptString("same-plaintext")
	require.NoError(t, err)
	enc2, nonce2, _, err := ring.EncryptString("same-plaintext")
	require.NoError(t, err)
	assert.NotEqual(t, nonce1, nonce2, "each record needs a fresh nonce")
	assert.NotEqual(t, enc1, enc2)

	otherKey := make([]byte, 32)
	for i := range otherKey {
		otherKey[i] = byte(200 - i)
	}
	other, err := NewSingleKeyCipher(otherKey)
	require.NoError(t, err)
	_, err = other.DecryptString("v1", enc1, nonce1)
	assert.Error(t, err)

	_, err = ring.DecryptString("nope", enc1, nonce1)
	assert.True(t, errors.Is(err, ErrUnknownKeyID))
}

func TestKeyringRotationDecryptsOldRecords(t *testing.T) {
	oldRing, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	enc, nonce, _, err := oldRing.EncryptString("old-secret")
	require.NoError(t, err)

	newKey := make([]byte, 32)
	for i := range newKey {
		newKey[i] = byte(90 + i)
	}
	ring, err := NewKeyring("v2", newKey, map[string][]byte{"v1": testMasterKey()})
	require.NoError(t, err)
	plain, err := ring.DecryptString("v1", enc, nonce)
	require.NoError(t, err)
	assert.Equal(t, "old-secret", plain)

	_, _, keyID, err := ring.EncryptString("new-secret")
	require.NoError(t, err)
	assert.Equal(t, "v2", keyID)

	_, err = NewSingleKeyCipher(make([]byte, 16))
	assert.True(t, errors.Is(err, ErrBadKeySize))
}

func TestScrubString(t *testing.T) {
	secret := "sk-live-supersecretvalue"
	out := ScrubString("key is "+secret+" ok", secret)
	assert.NotContains(t, out, secret)
	assert.Contains(t, out, "***")
	assert.Equal(t, "unchanged", ScrubString("unchanged", secret))
	// Short fragments must not mangle ordinary text.
	assert.Equal(t, "abc abc", ScrubString("abc abc", "a"))
}

func TestScrubbingLoggerNeverEmitsSecrets(t *testing.T) {
	secret := "sk-live-supersecretvalue-9876"
	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, nil)
	logger := NewScrubbingLogger(base, secret)
	logger.Info("connecting with "+secret, "api_key", secret, "attempt", 1)
	logger.Error("upstream failed", "error", fmt.Errorf("rejected credential %s", secret))
	logger.Info("nested", "group", slog.Group("auth", slog.String("token", secret)))

	out := buf.String()
	assert.NotContains(t, out, secret, "secret leaked into logs:\n%s", out)
	assert.Contains(t, out, "***")
	// Non-secret fields survive scrubbing.
	assert.Contains(t, out, "attempt")
}

func TestMaskedHint(t *testing.T) {
	assert.Equal(t, "••••wxyz", MaskedHint("sk-test-wxyz"))
	assert.Equal(t, "••••", MaskedHint("ab"))
	assert.Equal(t, "ab12", Last4("longer-ab12"))
	assert.True(t, strings.HasPrefix(MaskedHint("sk-test-wxyz"), "••••"))
}
