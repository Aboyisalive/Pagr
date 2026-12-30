// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// Phase 2 integration: full auth flow, notebook CRUD, cross-user isolation
// (404), session expiry, events. Same DSN resolution as the db harness:
// PAGR_TEST_DATABASE_URL (disposable *_test DB) or testcontainers;
// PAGR_SKIP_INTEGRATION_TESTS=1 skips.
func testDSN(t *testing.T) string {
	t.Helper()
	if os.Getenv("PAGR_SKIP_INTEGRATION_TESTS") == "1" {
		t.Skip("PAGR_SKIP_INTEGRATION_TESTS=1")
	}
	for _, name := range []string{"PAGR_TEST_DATABASE_URL", "TEST_DATABASE_URL"} {
		if dsn := os.Getenv(name); dsn != "" {
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			require.Contains(t, strings.TrimPrefix(parsed.Path, "/"), "test")
			return dsn
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: "pgvector/pgvector:pg16",
			Env: map[string]string{
				"POSTGRES_USER": "pagr", "POSTGRES_PASSWORD": "pagr", "POSTGRES_DB": "pagr_test",
			},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor: wait.ForAll(
				wait.ForListeningPort("5432/tcp").WithStartupTimeout(120*time.Second),
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).WithStartupTimeout(120*time.Second),
			),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("testcontainers unavailable (%v); set PAGR_TEST_DATABASE_URL", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = container.Terminate(ctx)
	})
	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	return fmt.Sprintf("postgres://pagr:pagr@%s:%s/pagr_test?sslmode=disable", host, port.Port())
}

// integrationLockKey serialises integration tests that share one database.
// It must match the key in internal/db/integration_test.go: `go test ./...`
// runs the db and httpapi test binaries concurrently, so with
// PAGR_TEST_DATABASE_URL set (one shared *_test database) they otherwise
// race their DROP SCHEMA public CASCADE resets and deadlock (SQLSTATE
// 40P01) — removing t.Parallel would not help, as there is none and the
// parallelism is across packages. The lock is session-scoped on a pinned
// connection, so it blocks until the holder's test finishes and Postgres
// releases it automatically if that session dies. With testcontainers
// each test has its own database, so the lock is uncontended there.
// Call exactly once per integration test, before any schema reset.
const integrationLockKey int64 = 0x5041_4752_5453_5454 // "PAGRTEST"

func lockIntegrationDB(t *testing.T, dsn string) {
	t.Helper()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	ctx := context.Background()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond, "database should become pingable before acquiring integration lock")
	conn, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", integrationLockKey)
	require.NoError(t, err, "acquire integration test lock")
	t.Cleanup(func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockKey)
		_ = conn.Close()
		_ = sqlDB.Close()
	})
}

type client struct {
	t      *testing.T
	router http.Handler
	cookie string
}

func (c *client) do(method, path, body string) (int, []byte) {
	c.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pagr-CSRF", "1")
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "pagr_session", Value: c.cookie})
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "pagr_session" {
			c.cookie = cookie.Value
			assert.True(c.t, cookie.HttpOnly, "session cookie must be HttpOnly")
		}
	}
	return rec.Code, rec.Body.Bytes()
}

func TestIntegrationAuthAndNotebooks(t *testing.T) {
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

	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
	})
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	anon := &client{t: t, router: router}

	// Unauthenticated is rejected everywhere protected.
	code, _ := anon.do(http.MethodGet, "/api/v1/notebooks", "")
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = anon.do(http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusUnauthorized, code)

	// Signup (email normalized), duplicate signup is a generic 409.
	code, body := alice.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"Alice@Example.com","password":"not-a-real-password-test-fixture","display_name":"Alice"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	assert.NotContains(t, string(body), "password")
	assert.NotEmpty(t, alice.cookie)
	code, _ = anon.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"alice@example.com","password":"another password"}`)
	assert.Equal(t, http.StatusConflict, code)

	// Login: wrong password and unknown email are indistinguishable.
	code, wrongBody := anon.do(http.MethodPost, "/api/v1/auth/login",
		`{"email":"alice@example.com","password":"wrong password"}`)
	assert.Equal(t, http.StatusUnauthorized, code)
	code, unknownBody := anon.do(http.MethodPost, "/api/v1/auth/login",
		`{"email":"nobody@example.com","password":"wrong password"}`)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.JSONEq(t, string(wrongBody), string(unknownBody))

	code, body = alice.do(http.MethodGet, "/api/v1/me", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "alice@example.com")

	// Notebook CRUD as owner.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Biology"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	assert.Equal(t, "owner", nb.Role)
	code, body = alice.do(http.MethodGet, "/api/v1/notebooks", "")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), "Biology")
	code, body = alice.do(http.MethodPatch, "/api/v1/notebooks/"+nb.ID, `{"title":"Biology 101"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Biology 101")

	// Bob cannot see or touch Alice's notebook: 404, never 403.
	code, _ = bob.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"bob@example.com","password":"not-a-real-bob-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code)
	for _, tc := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPatch, `{"title":"Hijack"}`},
		{http.MethodDelete, ""},
	} {
		code, _ = bob.do(tc.method, "/api/v1/notebooks/"+nb.ID, tc.body)
		assert.Equal(t, http.StatusNotFound, code, tc.method)
	}
	code, body = bob.do(http.MethodGet, "/api/v1/notebooks", "")
	require.Equal(t, http.StatusOK, code)
	assert.NotContains(t, string(body), "Biology")

	// Events were logged for signup/login/notebook create.
	var eventCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM events WHERE type IN ('user.signup','notebook.created')").Scan(&eventCount))
	assert.GreaterOrEqual(t, eventCount, 3)

	// Session expiry: force-expire Alice's session, /me is 401.
	_, err = pool.Exec(ctx, "UPDATE sessions SET expires_at = now() - interval '1 minute' WHERE token_hash = $1",
		auth.HashSessionToken(alice.cookie))
	require.NoError(t, err)
	code, _ = alice.do(http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusUnauthorized, code)

	// Login again (rotation), delete notebook, logout.
	code, _ = alice.do(http.MethodPost, "/api/v1/auth/login",
		`{"email":"alice@example.com","password":"not-a-real-password-test-fixture"}`)
	require.Equal(t, http.StatusOK, code)
	code, _ = alice.do(http.MethodDelete, "/api/v1/notebooks/"+nb.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = alice.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID, "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = alice.do(http.MethodPost, "/api/v1/auth/logout", "")
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = alice.do(http.MethodGet, "/api/v1/me", "")
	assert.Equal(t, http.StatusUnauthorized, code)
}
