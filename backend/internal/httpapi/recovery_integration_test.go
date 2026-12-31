// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// Stage 0.4 recovery-code integration tests. Each test gets a fresh
// schema (via the shared harness) and a fresh router/limiter, so the
// strict default reset budget (5/IP) is never tripped incidentally —
// the rate-limit test builds its own tight limiter explicitly.

type recoveryFixture struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	router http.Handler
}

func setupRecovery(t *testing.T, limiter *auth.AuthLimiter) *recoveryFixture {
	t.Helper()
	dsn := testDSN(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	_, err = sqlDB.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool, err := db.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return &recoveryFixture{t: t, ctx: ctx, pool: pool, router: recoveryRouter(pool, limiter)}
}

func recoveryRouter(pool *pgxpool.Pool, limiter *auth.AuthLimiter) http.Handler {
	return httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		Limiter:    limiter,
	})
}

func (f *recoveryFixture) client() *client { return &client{t: f.t, router: f.router} }

func (f *recoveryFixture) signup(c *client, email, password string) (string, []string) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	code, resp := c.do(http.MethodPost, "/api/v1/auth/signup", string(body))
	require.Equal(f.t, http.StatusCreated, code, string(resp))
	var parsed struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	require.NoError(f.t, json.Unmarshal(resp, &parsed))
	return parsed.User.ID, parsed.RecoveryCodes
}

func (f *recoveryFixture) remaining(c *client) int {
	f.t.Helper()
	code, body := c.do(http.MethodGet, "/api/v1/me/recovery-codes", "")
	require.Equal(f.t, http.StatusOK, code, string(body))
	var status struct {
		Remaining int `json:"remaining"`
	}
	require.NoError(f.t, json.Unmarshal(body, &status))
	return status.Remaining
}

func (f *recoveryFixture) reset(c *client, email, code, newPassword string) (int, []byte) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]string{
		"email": email, "recovery_code": code, "new_password": newPassword,
	})
	return c.do(http.MethodPost, "/api/v1/auth/reset-password", string(body))
}

func (f *recoveryFixture) login(email, password string) (*client, int, []byte) {
	f.t.Helper()
	c := f.client()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	code, resp := c.do(http.MethodPost, "/api/v1/auth/login", string(body))
	return c, code, resp
}

// fakeCode returns a well-formed code that is not in avoid.
func fakeCode(t *testing.T, avoid []string) string {
	t.Helper()
	avoidSet := make(map[string]bool, len(avoid))
	for _, code := range avoid {
		avoidSet[code] = true
		if normalized, ok := auth.NormalizeRecoveryCode(code); ok {
			avoidSet[normalized] = true
		}
	}
	for {
		codes, err := auth.GenerateRecoveryCodes()
		require.NoError(t, err)
		candidate := codes[0]
		if normalized, ok := auth.NormalizeRecoveryCode(candidate); ok && !avoidSet[candidate] && !avoidSet[normalized] {
			return candidate
		}
	}
}

func userUUID(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	u := pgtype.UUID{Valid: true}
	require.NoError(t, u.Scan(id))
	return u
}

func TestIntegrationRecoverySignupReturnsCodesHashesOnly(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()

	userID, codes := f.signup(alice, "alice@example.com", "alice-password-1")
	require.Len(t, codes, 10)
	seen := make(map[string]bool)
	for _, code := range codes {
		assert.Len(t, code, 14, code)
		normalized, ok := auth.NormalizeRecoveryCode(code)
		require.True(t, ok, code)
		assert.False(t, seen[normalized], "signup codes must be distinct")
		seen[normalized] = true
		// DB stores only the hash: neither the plain nor normalized
		// code appears, and the stored value is the expected hash.
		var stored string
		require.NoError(t, f.pool.QueryRow(f.ctx,
			"SELECT code_hash FROM recovery_codes WHERE user_id = $1 AND code_hash = $2",
			userUUID(t, userID), auth.HashRecoveryCode(normalized)).Scan(&stored))
		assert.Equal(t, auth.HashRecoveryCode(normalized), stored)
		assert.NotContains(t, stored, normalized)
	}
	var rowCount int
	require.NoError(t, f.pool.QueryRow(f.ctx,
		"SELECT count(*) FROM recovery_codes WHERE user_id = $1", userUUID(t, userID)).Scan(&rowCount))
	assert.Equal(t, 10, rowCount)

	assert.Equal(t, 10, f.remaining(alice))

	anon := f.client()
	code, _ := anon.do(http.MethodGet, "/api/v1/me/recovery-codes", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = anon.do(http.MethodPost, "/api/v1/me/recovery-codes", `{"password":"whatever-password"}`)
	assert.Equal(t, http.StatusUnauthorized, code)
}

func TestIntegrationRecoveryResetHappyPath(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()
	_, codes := f.signup(alice, "alice@example.com", "alice-old-password")
	// A second live session for the same user.
	alice2, code, body := f.login("alice@example.com", "alice-old-password")
	require.Equal(t, http.StatusOK, code, string(body))

	anon := f.client()
	// Short new password is a 400 before any code/account check.
	code, _ = f.reset(anon, "alice@example.com", codes[0], "short")
	assert.Equal(t, http.StatusBadRequest, code)

	// Happy path with the grouped/displayed form.
	code, body = f.reset(anon, "alice@example.com", codes[0], "alice-new-password")
	require.Equal(t, http.StatusNoContent, code, string(body))

	// All prior sessions revoked.
	for _, stale := range []*client{alice, alice2} {
		code, _ = stale.do(http.MethodGet, "/api/v1/me", "")
		assert.Equal(t, http.StatusUnauthorized, code)
	}
	// Old password fails, new password works.
	_, code, _ = f.login("alice@example.com", "alice-old-password")
	assert.Equal(t, http.StatusUnauthorized, code)
	alice3, code, body := f.login("alice@example.com", "alice-new-password")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Equal(t, 9, f.remaining(alice3))

	// The burned code cannot be reused.
	code, reuseBody := f.reset(anon, "alice@example.com", codes[0], "alice-third-password")
	assert.Equal(t, http.StatusUnauthorized, code)

	// Another code from the set still works (entry in lower-case,
	// unhyphenated form exercises normalisation), password changes
	// again, remaining decrements to 8.
	normalized, ok := auth.NormalizeRecoveryCode(codes[1])
	require.True(t, ok)
	code, body = f.reset(anon, "alice@example.com", strings.ToLower(normalized), "alice-third-password")
	require.Equal(t, http.StatusNoContent, code, string(body))
	alice4, code, body := f.login("alice@example.com", "alice-third-password")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Equal(t, 8, f.remaining(alice4))
	_ = reuseBody
}

func TestIntegrationRecoveryResetUniformFailures(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()
	_, codes := f.signup(alice, "alice@example.com", "alice-old-password")
	anon := f.client()
	wrong := fakeCode(t, codes)

	var bodies [][]byte
	collect := func(email, code string) {
		c, body := f.reset(anon, email, code, "alice-new-password")
		require.Equal(t, http.StatusUnauthorized, c, string(body))
		bodies = append(bodies, body)
	}
	collect("alice@example.com", "bogus!code") // malformed
	collect("nobody@example.com", codes[0])    // unknown email
	collect("alice@example.com", wrong)        // wrong code

	// Burn codes[0], then reuse it: used code joins the uniform set.
	c, body := f.reset(anon, "alice@example.com", codes[0], "alice-new-password")
	require.Equal(t, http.StatusNoContent, c, string(body))
	collect("alice@example.com", codes[0]) // already used

	for i := 1; i < len(bodies); i++ {
		assert.JSONEq(t, string(bodies[0]), string(bodies[i]),
			"failure %d must be identical to the malformed-code failure", i)
	}
	assert.Contains(t, string(bodies[0]), "invalid email or recovery code")
}

func TestIntegrationRecoveryGenerateAndAuthz(t *testing.T) {
	f := setupRecovery(t, nil)
	owner := f.client()
	_, ownerCodes := f.signup(owner, "owner@example.com", "owner-password-1")
	stranger := f.client()
	_, strangerCodes := f.signup(stranger, "stranger@example.com", "stranger-password-1")

	// Stranger's code with the owner's email fails uniformly, burns
	// nothing on either side, and leaves the owner's password unchanged.
	anon := f.client()
	code, body := f.reset(anon, "owner@example.com", strangerCodes[0], "hijacked-password")
	assert.Equal(t, http.StatusUnauthorized, code, string(body))
	assert.Equal(t, 10, f.remaining(owner))
	assert.Equal(t, 10, f.remaining(stranger))
	_, code, body = f.login("owner@example.com", "owner-password-1")
	require.Equal(t, http.StatusOK, code, string(body))

	// Stranger regenerating his own set does not touch the owner's.
	genBody, _ := json.Marshal(map[string]string{"password": "stranger-password-1"})
	code, body = stranger.do(http.MethodPost, "/api/v1/me/recovery-codes", string(genBody))
	require.Equal(t, http.StatusCreated, code, string(body))
	assert.Equal(t, 10, f.remaining(owner))

	// Wrong current password: 401 and old codes stay valid.
	genBody, _ = json.Marshal(map[string]string{"password": "not-the-password"})
	code, body = owner.do(http.MethodPost, "/api/v1/me/recovery-codes", string(genBody))
	assert.Equal(t, http.StatusUnauthorized, code, string(body))
	assert.Equal(t, 10, f.remaining(owner))

	// Correct password: new distinct set replaces the unused old set.
	genBody, _ = json.Marshal(map[string]string{"password": "owner-password-1"})
	code, body = owner.do(http.MethodPost, "/api/v1/me/recovery-codes", string(genBody))
	require.Equal(t, http.StatusCreated, code, string(body))
	var generated struct {
		RecoveryCodes []string `json:"recovery_codes"`
		Remaining     int      `json:"remaining"`
	}
	require.NoError(t, json.Unmarshal(body, &generated))
	require.Len(t, generated.RecoveryCodes, 10)
	assert.Equal(t, 10, generated.Remaining)
	for _, newCode := range generated.RecoveryCodes {
		assert.NotContains(t, ownerCodes, newCode)
	}

	// Old unused code no longer resets; a new code does.
	code, _ = f.reset(anon, "owner@example.com", ownerCodes[0], "owner-new-password")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, body = f.reset(anon, "owner@example.com", generated.RecoveryCodes[0], "owner-new-password")
	require.Equal(t, http.StatusNoContent, code, string(body))
}

func TestIntegrationRecoveryGenerateForUserWithoutCodes(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()
	userID, _ := f.signup(alice, "alpha@example.com", "alpha-password-1")
	// Simulate a pre-0.4 alpha user: no recovery-code rows at all.
	_, err := f.pool.Exec(f.ctx, "DELETE FROM recovery_codes WHERE user_id = $1", userUUID(t, userID))
	require.NoError(t, err)
	assert.Equal(t, 0, f.remaining(alice))

	body, _ := json.Marshal(map[string]string{"password": "wrong-password"})
	code, resp := alice.do(http.MethodPost, "/api/v1/me/recovery-codes", string(body))
	assert.Equal(t, http.StatusUnauthorized, code, string(resp))
	assert.Equal(t, 0, f.remaining(alice))

	body, _ = json.Marshal(map[string]string{"password": "alpha-password-1"})
	code, resp = alice.do(http.MethodPost, "/api/v1/me/recovery-codes", string(body))
	require.Equal(t, http.StatusCreated, code, string(resp))
	var generated struct {
		RecoveryCodes []string `json:"recovery_codes"`
		Remaining     int      `json:"remaining"`
	}
	require.NoError(t, json.Unmarshal(resp, &generated))
	require.Len(t, generated.RecoveryCodes, 10)
	assert.Equal(t, 10, f.remaining(alice))

	anon := f.client()
	code, resp = f.reset(anon, "alpha@example.com", generated.RecoveryCodes[0], "alpha-new-password")
	require.Equal(t, http.StatusNoContent, code, string(resp))
}

func TestIntegrationRecoveryResetRateLimit(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()
	_, codes := f.signup(alice, "alice@example.com", "alice-password-1")
	wrong := fakeCode(t, codes)

	tight := auth.NewAuthLimiter(auth.AuthLimiterConfig{
		RecoveryResetIPLimit:     2,
		RecoveryResetIPWindow:    15 * time.Minute,
		RecoveryResetEmailLimit:  100,
		RecoveryResetEmailWindow: time.Hour,
	})
	tightRouter := recoveryRouter(f.pool, tight)
	anon := &client{t: t, router: tightRouter}

	for i := 0; i < 2; i++ {
		code, body := f.reset(anon, "alice@example.com", wrong, "alice-new-password")
		require.Equal(t, http.StatusUnauthorized, code, "attempt %d: %s", i+1, body)
	}
	// Third attempt exceeds the tight IP bucket: 429 + Retry-After.
	payload, _ := json.Marshal(map[string]string{
		"email": "alice@example.com", "recovery_code": wrong, "new_password": "alice-new-password",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/reset-password", strings.NewReader(string(payload)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pagr-CSRF", "1")
	rec := httptest.NewRecorder()
	tightRouter.ServeHTTP(rec, req)
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	assert.NotEmpty(t, rec.Header().Get("Retry-After"))
}

func TestIntegrationRecoveryExportAndDeleteCascade(t *testing.T) {
	f := setupRecovery(t, nil)
	alice := f.client()
	userID, codes := f.signup(alice, "alice@example.com", "alice-old-password")

	// Burn one code so the export has both used and unused metadata.
	anon := f.client()
	code, body := f.reset(anon, "alice@example.com", codes[0], "alice-new-password")
	require.Equal(t, http.StatusNoContent, code, string(body))
	alice2, code, body := f.login("alice@example.com", "alice-new-password")
	require.Equal(t, http.StatusOK, code, string(body))

	hashes := make([]string, 0, len(codes))
	rows, err := f.pool.Query(f.ctx, "SELECT code_hash FROM recovery_codes WHERE user_id = $1", userUUID(t, userID))
	require.NoError(t, err)
	for rows.Next() {
		var h string
		require.NoError(t, rows.Scan(&h))
		hashes = append(hashes, h)
	}
	require.NoError(t, rows.Err())
	require.Len(t, hashes, 10)

	code, body = alice2.do(http.MethodGet, "/api/v1/me/export", "")
	require.Equal(t, http.StatusOK, code, string(body))
	var export struct {
		RecoveryCodes struct {
			Remaining int `json:"remaining"`
			Codes     []struct {
				CreatedAt string  `json:"created_at"`
				UsedAt    *string `json:"used_at"`
			} `json:"codes"`
		} `json:"recovery_codes"`
	}
	require.NoError(t, json.Unmarshal(body, &export))
	assert.Equal(t, 9, export.RecoveryCodes.Remaining)
	require.Len(t, export.RecoveryCodes.Codes, 10)
	used, unused := 0, 0
	for _, item := range export.RecoveryCodes.Codes {
		assert.NotEmpty(t, item.CreatedAt)
		if item.UsedAt != nil {
			used++
		} else {
			unused++
		}
	}
	assert.Equal(t, 1, used)
	assert.Equal(t, 9, unused)
	for _, plain := range codes {
		assert.NotContains(t, string(body), plain)
		if normalized, ok := auth.NormalizeRecoveryCode(plain); ok {
			assert.NotContains(t, string(body), normalized)
		}
	}
	for _, h := range hashes {
		assert.NotContains(t, string(body), h)
	}

	// Deletion cascades the rows away.
	delBody, _ := json.Marshal(map[string]string{"password": "alice-new-password"})
	code, body = alice2.do(http.MethodDelete, "/api/v1/me", string(delBody))
	require.Equal(t, http.StatusNoContent, code, string(body))
	var after int
	require.NoError(t, f.pool.QueryRow(f.ctx,
		"SELECT count(*) FROM recovery_codes WHERE user_id = $1", userUUID(t, userID)).Scan(&after))
	assert.Equal(t, 0, after, "recovery_codes must cascade with the user")

	// A formerly-valid code now fails uniformly (same body as unknown email).
	code, deletedBody := f.reset(anon, "alice@example.com", codes[1], "alice-whatever-password")
	require.Equal(t, http.StatusUnauthorized, code, string(deletedBody))
	code, unknownBody := f.reset(anon, "nobody@example.com", codes[1], "alice-whatever-password")
	require.Equal(t, http.StatusUnauthorized, code, string(unknownBody))
	assert.JSONEq(t, string(deletedBody), string(unknownBody))
}
