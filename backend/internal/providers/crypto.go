// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// KeySize is the required master-key length (AES-256). The key comes from
// PAGR_MASTER_KEY (32 bytes, base64) — see internal/config.
const KeySize = 32

// NonceSize is the AES-GCM nonce length (12 bytes, standard).
const NonceSize = 12

var (
	// ErrBadKeySize is returned when a master key is not 32 bytes.
	ErrBadKeySize = errors.New("providers: master key must be 32 bytes")
	// ErrUnknownKeyID is returned on decrypt with an unregistered key id.
	ErrUnknownKeyID = errors.New("providers: unknown key id")
)

// Keyring encrypts credentials at rest (AI plan section 6): AES-256-GCM
// with a fresh random nonce per record and a key id per record so keys
// can be rotated (old records keep decrypting until re-encrypted).
type Keyring struct {
	currentID string
	keys      map[string][]byte
}

// NewKeyring builds a keyring whose current (encrypting) key is
// currentKey under currentID. Additional previous keys may be supplied
// for decryption during rotation.
func NewKeyring(currentID string, currentKey []byte, previous map[string][]byte) (*Keyring, error) {
	if currentID == "" {
		return nil, errors.New("providers: key id is required")
	}
	if len(currentKey) != KeySize {
		return nil, fmt.Errorf("%w, got %d", ErrBadKeySize, len(currentKey))
	}
	keys := make(map[string][]byte, len(previous)+1)
	for id, key := range previous {
		if len(key) != KeySize {
			return nil, fmt.Errorf("providers: previous key %q: %w, got %d", id, ErrBadKeySize, len(key))
		}
		keys[id] = append([]byte(nil), key...)
	}
	keys[currentID] = append([]byte(nil), currentKey...)
	return &Keyring{currentID: currentID, keys: keys}, nil
}

// NewSingleKeyCipher is the common case: one master key, id "v1".
func NewSingleKeyCipher(masterKey []byte) (*Keyring, error) {
	return NewKeyring("v1", masterKey, nil)
}

// CurrentKeyID returns the key id used for new encryptions.
func (k *Keyring) CurrentKeyID() string { return k.currentID }

// Encrypt seals plaintext under the current key with a fresh nonce,
// returning ciphertext, nonce and the key id to store per record.
func (k *Keyring) Encrypt(plaintext []byte) (ciphertext, nonce []byte, keyID string, err error) {
	gcm, err := k.gcm(k.currentID)
	if err != nil {
		return nil, nil, "", err
	}
	nonce = make([]byte, NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, "", fmt.Errorf("providers: read nonce: %w", err)
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nonce, k.currentID, nil
}

// EncryptString is Encrypt for string credentials.
func (k *Keyring) EncryptString(s string) (ciphertext, nonce []byte, keyID string, err error) {
	return k.Encrypt([]byte(s))
}

// Decrypt opens a record sealed under keyID.
func (k *Keyring) Decrypt(keyID string, ciphertext, nonce []byte) ([]byte, error) {
	gcm, err := k.gcm(keyID)
	if err != nil {
		return nil, err
	}
	if len(nonce) != NonceSize {
		return nil, fmt.Errorf("providers: bad nonce length %d", len(nonce))
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("providers: decrypt credential: %w", err)
	}
	return plain, nil
}

// DecryptString is Decrypt returning a string credential.
func (k *Keyring) DecryptString(keyID string, ciphertext, nonce []byte) (string, error) {
	plain, err := k.Decrypt(keyID, ciphertext, nonce)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (k *Keyring) gcm(keyID string) (cipher.AEAD, error) {
	key, ok := k.keys[keyID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKeyID, keyID)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("providers: create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("providers: create GCM: %w", err)
	}
	return gcm, nil
}

// Cipher is the encryption surface ConnectionService depends on (the
// production value is *Keyring; tests can substitute a fake).
type Cipher interface {
	Encrypt(plaintext []byte) (ciphertext, nonce []byte, keyID string, err error)
	EncryptString(s string) (ciphertext, nonce []byte, keyID string, err error)
	Decrypt(keyID string, ciphertext, nonce []byte) ([]byte, error)
	DecryptString(keyID string, ciphertext, nonce []byte) (string, error)
}

// MaskedHint returns the display-safe hint for a stored credential:
// bullets plus the last 4 characters (never more). Short secrets expose
// nothing beyond their length class.
func MaskedHint(secret string) string {
	if len(secret) <= 4 {
		return "••••"
	}
	return "••••" + secret[len(secret)-4:]
}

// Last4 returns the last up-to-4 characters of s ("" when empty).
func Last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}
