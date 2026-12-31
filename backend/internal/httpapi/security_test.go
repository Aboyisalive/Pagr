// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
)

func securityRouter(opts httpapi.Options) http.Handler {
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return httpapi.NewRouter(opts)
}

func TestSecurityHeaders(t *testing.T) {
	router := securityRouter(httpapi.Options{})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'none'")
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, "camera=(self), microphone=(self), geolocation=(), payment=()",
		rec.Header().Get("Permissions-Policy"),
		"Phase 1C microphone and Phase 1B camera, self origin only")
	assert.Empty(t, rec.Header().Get("Strict-Transport-Security"),
		"HSTS only behind HTTPS (SecureCookies)")

	prod := securityRouter(httpapi.Options{SecureCookies: true})
	rec = httptest.NewRecorder()
	prod.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	assert.Contains(t, rec.Header().Get("Strict-Transport-Security"), "max-age=31536000")
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

func TestGenerationRateLimit(t *testing.T) {
	router := securityRouter(httpapi.Options{
		RateLimits: httpapi.RateLimitConfig{GenerationLimit: 2, ChatLimit: 1, Window: time.Minute},
	})
	post := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`))
		req.Header.Set("X-Pagr-CSRF", "1")
		req.RemoteAddr = "203.0.113.9:1234"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// Unauthenticated handlers answer 401/503; the limiter counts
	// attempts regardless and trips on the third generation POST.
	for i := 0; i < 2; i++ {
		assert.NotEqual(t, http.StatusTooManyRequests,
			post("/api/v1/notebooks/00000000-0000-4000-8000-000000000001/outputs").Code)
	}
	rec := post("/api/v1/outputs/00000000-0000-4000-8000-000000000001/regenerate")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.NotEmpty(t, rec.Header().Get("Retry-After"))
	// Chat bucket is separate.
	assert.NotEqual(t, http.StatusTooManyRequests,
		post("/api/v1/chats/00000000-0000-4000-8000-000000000001/messages").Code)
	assert.Equal(t, http.StatusTooManyRequests,
		post("/api/v1/chats/00000000-0000-4000-8000-000000000001/messages").Code)
	// Reads are not limited by these buckets.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}
