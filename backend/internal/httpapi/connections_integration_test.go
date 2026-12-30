// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Phase 3A integration: connection CRUD against a real database with a
// stub upstream (recorded shapes), credential encryption at rest,
// masking, ownership 404s, and usage counting; plus the Phase 3B OAuth
// start/callback handlers against the real service (provider token
// endpoints stay stubbed at the service layer in unit tests).
func TestIntegrationConnections(t *testing.T) {
	dsn := testDSN(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	_, err = sqlDB.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool, err := db.NewPool(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()

	var mu sync.Mutex
	var seenAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenAuth = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"test-model"}]}`))
	}))
	defer upstream.Close()

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 7)
	}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		MasterKey:  masterKey,
		SSRFGuard:  &providers.SSRFGuard{AllowPrivate: true, AllowHTTPToLoopback: true},
		// Phase 3B OAuth: callback URIs point back at this API (browser
		// mode); ChatGPT sign-in stays flag-off for the 403 assertions.
		BaseURL:               "http://localhost:5173",
		OpenRouterCallbackURL: "http://localhost:8080/api/v1/connections/openrouter/callback",
		ChatGPTCallbackURL:    "http://localhost:8080/api/v1/connections/chatgpt/callback",
		ChatGPTHostID:         "urn:uuid:123e4567-e89b-12d3-a456-426614174000",
	})

	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	anon := &client{t: t, router: router}

	// Unauthenticated connections and usage are rejected.
	code, _ := anon.do(http.MethodGet, "/api/v1/connections", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = anon.do(http.MethodGet, "/api/v1/usage/today", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = anon.do(http.MethodGet, "/api/v1/connections/openrouter/start", "")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, body := alice.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"alice@example.com","password":"not-a-real-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = bob.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"bob@example.com","password":"not-a-real-bob-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code, string(body))

	// OAuth (Phase 3B): OpenRouter start 302s to the provider with a
	// fresh state; a bogus callback state is 400 in JSON mode and a
	// coded redirect in browser mode; ChatGPT is flag-gated off (403).
	code, header, _ := alice.doRaw(http.MethodGet, "/api/v1/connections/openrouter/start", nil)
	require.Equal(t, http.StatusFound, code)
	startURL, err := url.Parse(header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "openrouter.ai", startURL.Host)
	assert.Equal(t, "/auth", startURL.Path)
	assert.Equal(t, "S256", startURL.Query().Get("code_challenge_method"))
	assert.Equal(t, "PAGR", startURL.Query().Get("key_label"))
	assert.NotEmpty(t, startURL.Query().Get("code_challenge"))
	assert.NotEmpty(t, startURL.Query().Get("state"))
	assert.Equal(t, "http://localhost:8080/api/v1/connections/openrouter/callback",
		startURL.Query().Get("callback_url"))

	code, _, body = alice.doRaw(http.MethodGet,
		"/api/v1/connections/openrouter/callback?code=bogus-code&state=bogus-state",
		map[string]string{"Accept": "application/json"})
	assert.Equal(t, http.StatusBadRequest, code, string(body))
	assert.NotContains(t, string(body), "bogus-code")

	code, header, _ = alice.doRaw(http.MethodGet,
		"/api/v1/connections/openrouter/callback?code=bogus-code&state=bogus-state", nil)
	require.Equal(t, http.StatusFound, code)
	assert.Equal(t,
		"http://localhost:5173/settings/connections/openrouter?connection_error=state_invalid",
		header.Get("Location"))

	code, body = alice.do(http.MethodGet, "/api/v1/connections/chatgpt/start", "")
	assert.Equal(t, http.StatusForbidden, code, string(body))
	assert.Contains(t, string(body), "coming soon")
	code, _ = alice.doRawJSON("/api/v1/connections/chatgpt/callback?code=c&state=s")
	assert.Equal(t, http.StatusForbidden, code)

	// Create a Meta connection against the stub upstream. The API key
	// must never come back, and only its last 4 chars are hinted.
	createBody := `{"kind":"meta","api_key":"meta-secret-key-9999","base_url":"` + upstream.URL + `","default_model":"muse-spark-1.3"}`
	code, body = alice.do(http.MethodPost, "/api/v1/connections", createBody)
	require.Equal(t, http.StatusCreated, code, string(body))
	assert.NotContains(t, string(body), "meta-secret-key-9999")
	assert.Contains(t, string(body), `"credential_last4":"9999"`)
	var conn struct {
		ID    string `json:"id"`
		Kind  string `json:"kind"`
		Label string `json:"label"`
	}
	require.NoError(t, json.Unmarshal(body, &conn))
	assert.Equal(t, "meta", conn.Kind)
	require.NotEmpty(t, conn.ID)

	// At rest the credential is ciphertext.
	var enc []byte
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT credential_enc FROM provider_connections WHERE id = $1", conn.ID).Scan(&enc))
	assert.NotContains(t, string(enc), "meta-secret-key-9999")

	// Bob cannot see, test, or delete Alice's connection (404s).
	code, _ = bob.do(http.MethodGet, "/api/v1/connections", "")
	require.Equal(t, http.StatusOK, code)
	code, _ = bob.do(http.MethodGet, "/api/v1/connections/"+conn.ID+"/models", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = bob.do(http.MethodPost, "/api/v1/connections/"+conn.ID+"/test", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = bob.do(http.MethodDelete, "/api/v1/connections/"+conn.ID, "")
	assert.Equal(t, http.StatusNotFound, code)

	// Test + models go through the real adapter to the stub upstream.
	code, body = alice.do(http.MethodPost, "/api/v1/connections/"+conn.ID+"/test", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"ok":true`)
	assert.Contains(t, string(body), "test-model")
	mu.Lock()
	assert.Equal(t, "Bearer meta-secret-key-9999", seenAuth)
	mu.Unlock()

	code, body = alice.do(http.MethodGet, "/api/v1/connections/"+conn.ID+"/models", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "test-model")

	// Usage meter counted the provider calls (test + models).
	code, body = alice.do(http.MethodGet, "/api/v1/usage/today", "")
	require.Equal(t, http.StatusOK, code, string(body))
	var usage struct {
		Day     string `json:"day"`
		Calls   int64  `json:"calls"`
		OkCalls int64  `json:"ok_calls"`
	}
	require.NoError(t, json.Unmarshal(body, &usage))
	assert.GreaterOrEqual(t, usage.Calls, int64(2))
	assert.GreaterOrEqual(t, usage.OkCalls, int64(2))
	assert.True(t, strings.HasPrefix(usage.Day, time.Now().UTC().Format("2006-01-02")))

	// List is masked; no secret anywhere in responses.
	code, body = alice.do(http.MethodGet, "/api/v1/connections", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.NotContains(t, string(body), "meta-secret-key-9999")
	assert.Contains(t, string(body), "9999")

	// Delete as owner; list empties.
	code, _ = alice.do(http.MethodDelete, "/api/v1/connections/"+conn.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
	code, body = alice.do(http.MethodGet, "/api/v1/connections", "")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), `"items":[]`)

	// Invalid create payloads are 400s (bad kind is rejected by the
	// generated enum binding; empty key by service validation).
	code, _ = alice.do(http.MethodPost, "/api/v1/connections", `{"kind":"meta","api_key":""}`)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"some-key-1234","base_url":"http://10.0.0.1/v1"}`)
	assert.Equal(t, http.StatusBadRequest, code)
}

// doRaw is client.do for bodiless requests where the test needs the
// response headers (OAuth redirects) and/or custom request headers.
func (c *client) doRaw(method, path string, headers map[string]string) (int, http.Header, []byte) {
	c.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Pagr-CSRF", "1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "pagr_session", Value: c.cookie})
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "pagr_session" {
			c.cookie = cookie.Value
		}
	}
	return rec.Code, rec.Header(), rec.Body.Bytes()
}

func (c *client) doRawJSON(path string) (int, []byte) {
	c.t.Helper()
	code, _, body := c.doRaw(http.MethodGet, path, map[string]string{"Accept": "application/json"})
	return code, body
}
