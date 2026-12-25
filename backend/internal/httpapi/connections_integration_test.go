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
// masking, ownership 404s, usage counting, and the 501 OAuth stubs.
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
		`{"email":"alice@example.com","password":"correct horse battery"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	code, body = bob.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"bob@example.com","password":"bob password 123"}`)
	require.Equal(t, http.StatusCreated, code, string(body))

	// OAuth stubs are authenticated 501s (Phase 3B).
	for _, path := range []string{
		"/api/v1/connections/openrouter/start",
		"/api/v1/connections/openrouter/callback",
		"/api/v1/connections/chatgpt/start",
		"/api/v1/connections/chatgpt/callback",
	} {
		code, _ = alice.do(http.MethodGet, path, "")
		assert.Equal(t, http.StatusNotImplemented, code, path)
	}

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
	code, body = bob.do(http.MethodGet, "/api/v1/connections/"+conn.ID+"/models", "")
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
