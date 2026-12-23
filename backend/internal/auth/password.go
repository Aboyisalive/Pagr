// SPDX-License-Identifier: AGPL-3.0-only

// Package auth provides the authentication primitives for Pagr: argon2id
// password hashing (PHC string format), opaque session tokens, and the
// in-memory rate limiter for auth endpoints.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// PasswordParams holds the argon2id cost parameters. The defaults follow
// the build plan (memory 64 MiB, iterations 3, parallelism 2) which match
// the current OWASP recommendation for argon2id.
type PasswordParams struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

// DefaultPasswordParams returns the production argon2id parameters:
// 64 MiB memory, 3 iterations, parallelism 2, 16-byte salt, 32-byte key.
func DefaultPasswordParams() PasswordParams {
	return PasswordParams{
		MemoryKiB:   64 * 1024,
		Iterations:  3,
		Parallelism: 2,
		SaltLength:  16,
		KeyLength:   32,
	}
}

// Validate reports whether the parameters are usable argon2id inputs and
// within sane bounds (so a tampered stored hash cannot force absurd work).
func (p PasswordParams) Validate() error {
	if p.Iterations == 0 {
		return errors.New("auth: argon2id iterations must be positive")
	}
	if p.Iterations > 100 {
		return errors.New("auth: argon2id iterations exceeds maximum")
	}
	if p.Parallelism == 0 {
		return errors.New("auth: argon2id parallelism must be positive")
	}
	// argon2 requires at least 8 KiB of memory per lane (sync points).
	if p.MemoryKiB < uint32(p.Parallelism)*8 {
		return fmt.Errorf("auth: argon2id memory %d KiB is too small for parallelism %d", p.MemoryKiB, p.Parallelism)
	}
	if p.MemoryKiB > 1024*1024 {
		return errors.New("auth: argon2id memory exceeds maximum")
	}
	if p.SaltLength < 8 {
		return errors.New("auth: argon2id salt length must be at least 8 bytes")
	}
	if p.SaltLength > 64 {
		return errors.New("auth: argon2id salt length exceeds maximum")
	}
	if p.KeyLength < 16 {
		return errors.New("auth: argon2id key length must be at least 16 bytes")
	}
	if p.KeyLength > 64 {
		return errors.New("auth: argon2id key length exceeds maximum")
	}
	return nil
}

func (p PasswordParams) withDefaults() PasswordParams {
	d := DefaultPasswordParams()
	if p.MemoryKiB == 0 {
		p.MemoryKiB = d.MemoryKiB
	}
	if p.Iterations == 0 {
		p.Iterations = d.Iterations
	}
	if p.Parallelism == 0 {
		p.Parallelism = d.Parallelism
	}
	if p.SaltLength == 0 {
		p.SaltLength = d.SaltLength
	}
	if p.KeyLength == 0 {
		p.KeyLength = d.KeyLength
	}
	return p
}

// HashPassword hashes password with argon2id using a fresh random salt and
// returns the PHC string encoding:
//
//	$argon2id$v=19$m=<KiB>,t=<iterations>,p=<parallelism>$<salt>$<hash>
//
// Salt and hash are standard base64 without padding, per the PHC format.
func HashPassword(password string, params PasswordParams) (string, error) {
	if password == "" {
		return "", errors.New("auth: password is required")
	}
	params = params.withDefaults()
	if err := params.Validate(); err != nil {
		return "", err
	}
	salt := make([]byte, params.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: read salt: %w", err)
	}
	return encodePHC(password, salt, params), nil
}

func encodePHC(password string, salt []byte, params PasswordParams) string {
	key := argon2.IDKey([]byte(password), salt, params.Iterations, params.MemoryKiB, params.Parallelism, params.KeyLength)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, params.MemoryKiB, params.Iterations, params.Parallelism,
		enc.EncodeToString(salt), enc.EncodeToString(key))
}

// VerifyPassword reports whether password matches the PHC-encoded argon2id
// hash. The cost parameters and key length are taken from the encoded hash,
// so hashes created with older parameters keep verifying. A malformed hash
// is an error; a wrong password is (false, nil). The derived-key comparison
// is constant-time.
func VerifyPassword(password, encoded string) (bool, error) {
	params, salt, want, err := parsePHC(encoded)
	if err != nil {
		return false, err
	}
	params.KeyLength = uint32(len(want))
	got := argon2.IDKey([]byte(password), salt, params.Iterations, params.MemoryKiB, params.Parallelism, params.KeyLength)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

func parsePHC(encoded string) (PasswordParams, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	// "$argon2id$v=19$m=..,t=..,p=..$salt$hash" splits to
	// ["", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash].
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return PasswordParams{}, nil, nil, errors.New("auth: not an argon2id PHC hash")
	}
	version, err := strconv.Atoi(strings.TrimPrefix(parts[2], "v="))
	if err != nil || version != argon2.Version {
		return PasswordParams{}, nil, nil, errors.New("auth: unsupported argon2id version")
	}
	var params PasswordParams
	for _, kv := range strings.Split(parts[3], ",") {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			return PasswordParams{}, nil, nil, errors.New("auth: malformed argon2id parameters")
		}
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return PasswordParams{}, nil, nil, errors.New("auth: malformed argon2id parameters")
		}
		switch key {
		case "m":
			params.MemoryKiB = uint32(n)
		case "t":
			params.Iterations = uint32(n)
		case "p":
			if n > 255 {
				return PasswordParams{}, nil, nil, errors.New("auth: argon2id parallelism out of range")
			}
			params.Parallelism = uint8(n)
		default:
			return PasswordParams{}, nil, nil, errors.New("auth: unknown argon2id parameter")
		}
	}
	// Salt/key lengths come from the decoded values; only the cost
	// parameters are validated here.
	if err := validateCostParams(params); err != nil {
		return PasswordParams{}, nil, nil, err
	}
	salt, err := decodeB64(parts[4])
	if err != nil {
		return PasswordParams{}, nil, nil, errors.New("auth: malformed argon2id salt")
	}
	want, err := decodeB64(parts[5])
	if err != nil {
		return PasswordParams{}, nil, nil, errors.New("auth: malformed argon2id hash")
	}
	if len(salt) == 0 || len(want) == 0 {
		return PasswordParams{}, nil, nil, errors.New("auth: empty argon2id salt or hash")
	}
	return params, salt, want, nil
}

func validateCostParams(p PasswordParams) error {
	if p.Iterations == 0 || p.Iterations > 100 {
		return errors.New("auth: argon2id iterations out of range")
	}
	if p.Parallelism == 0 {
		return errors.New("auth: argon2id parallelism must be positive")
	}
	if p.MemoryKiB < uint32(p.Parallelism)*8 || p.MemoryKiB > 1024*1024 {
		return errors.New("auth: argon2id memory out of range")
	}
	return nil
}

func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	return base64.RawStdEncoding.DecodeString(s)
}

// DummyPasswordHash returns a valid PHC hash of a throwaway password under
// params. Login verifies against it when the email is unknown so the
// response time does not reveal whether an account exists. The salt is
// fixed and the password is not a credential: the result is only ever used
// to burn equivalent argon2id work, and login still fails for unknown
// emails regardless of the comparison outcome.
func DummyPasswordHash(params PasswordParams) string {
	params = params.withDefaults()
	if err := params.Validate(); err != nil {
		params = DefaultPasswordParams()
	}
	dummyMu.Lock()
	defer dummyMu.Unlock()
	if dummyCache == nil {
		dummyCache = map[PasswordParams]string{}
	}
	if h, ok := dummyCache[params]; ok {
		return h
	}
	h := encodePHC("pagr-timing-dummy-password", make([]byte, params.SaltLength), params)
	dummyCache[params] = h
	return h
}

var (
	dummyMu    sync.Mutex
	dummyCache map[PasswordParams]string
)
