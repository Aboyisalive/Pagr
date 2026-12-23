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

func TestStubHandlersReturn501(t *testing.T) {
	router := NewRouter(Options{Logger: testLogger()})
	id := "123e4567-e89b-12d3-a456-426614174000"
	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/v1/auth/signup"},
		{http.MethodPost, "/api/v1/auth/login"},
		{http.MethodPost, "/api/v1/auth/logout"},
		{http.MethodGet, "/api/v1/me"},
		{http.MethodPatch, "/api/v1/me"},
		{http.MethodGet, "/api/v1/notebooks"},
		{http.MethodPost, "/api/v1/notebooks"},
		{http.MethodGet, "/api/v1/notebooks/" + id},
		{http.MethodPatch, "/api/v1/notebooks/" + id},
		{http.MethodDelete, "/api/v1/notebooks/" + id},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, http.StatusNotImplemented, rec.Code)
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			var problem ProblemDetails
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusNotImplemented, problem.Status)
			assert.Contains(t, problem.Detail, "not implemented")
		})
	}
}

func TestInvalidNotebookIDIsProblem400(t *testing.T) {
	router := NewRouter(Options{Logger: testLogger()})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notebooks/not-a-uuid", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
}
