// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Without a database pool, auth/notebook endpoints report 503 (after the
// CSRF guard), never 501 stubs.
func TestEndpointsWithoutDatabaseReturn503(t *testing.T) {
	router := NewRouter(Options{Logger: testLogger()})
	id := "123e4567-e89b-12d3-a456-426614174000"
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/auth/signup"},
		{http.MethodPost, "/api/v1/auth/login"},
		{http.MethodPost, "/api/v1/auth/logout"},
		{http.MethodGet, "/api/v1/me"},
		{http.MethodPatch, "/api/v1/me"},
		{http.MethodGet, "/api/v1/me/export"},
		{http.MethodDelete, "/api/v1/me"},
		{http.MethodGet, "/api/v1/notebooks"},
		{http.MethodPost, "/api/v1/notebooks"},
		{http.MethodGet, "/api/v1/notebooks/" + id},
		{http.MethodPatch, "/api/v1/notebooks/" + id},
		{http.MethodDelete, "/api/v1/notebooks/" + id},
		{http.MethodGet, "/api/v1/connections"},
		{http.MethodPost, "/api/v1/connections"},
		{http.MethodDelete, "/api/v1/connections/" + id},
		{http.MethodPost, "/api/v1/connections/" + id + "/test"},
		{http.MethodGet, "/api/v1/connections/" + id + "/models"},
		{http.MethodGet, "/api/v1/connections/openrouter/start"},
		{http.MethodGet, "/api/v1/connections/openrouter/callback"},
		{http.MethodGet, "/api/v1/connections/chatgpt/start"},
		{http.MethodGet, "/api/v1/connections/chatgpt/callback"},
		{http.MethodGet, "/api/v1/usage/today"},
		{http.MethodGet, "/api/v1/config"},
		{http.MethodGet, "/api/v1/notebooks/" + id + "/generation-context"},
		{http.MethodPost, "/api/v1/notebooks/" + id + "/outputs/client"},
		{http.MethodPost, "/api/v1/sources/" + id + "/summary/client"},
		{http.MethodGet, "/api/v1/notebooks/" + id + "/outputs"},
		{http.MethodDelete, "/api/v1/outputs/" + id},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Pagr-CSRF", "1")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		})
	}
}

func TestCSRFGuard(t *testing.T) {
	router := NewRouter(Options{Logger: testLogger(), AllowedOrigin: "http://localhost:5173"})

	t.Run("mutating without header is 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		var problem ProblemDetails
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Contains(t, problem.Detail, "X-Pagr-CSRF")
	})

	t.Run("mutating with bad origin is 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{}`))
		req.Header.Set("X-Pagr-CSRF", "1")
		req.Header.Set("Origin", "https://evil.example")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("mutating with allowed origin passes guard", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{}`))
		req.Header.Set("X-Pagr-CSRF", "1")
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.NotEqual(t, http.StatusForbidden, rec.Code)
	})

	t.Run("GET needs no header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestInvalidNotebookIDIsProblem400(t *testing.T) {
	router := NewRouter(Options{Logger: testLogger()})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notebooks/not-a-uuid", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
}
