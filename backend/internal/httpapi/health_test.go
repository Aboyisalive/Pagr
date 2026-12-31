// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHealthz(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	NewRouter(Options{}).ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	var body healthResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "ok", body.Status)
}

// getReadyz runs GET /readyz against opts (merged over a healthy fake
// database and the test logger) and returns the status, the decoded
// body, and the raw top-level keys so tests can assert a field is
// omitted rather than merely zero.
func getReadyz(t *testing.T, opts Options) (int, healthResponse, map[string]json.RawMessage) {
	t.Helper()
	if opts.DB == nil {
		opts.DB = fakePinger{}
	}
	if opts.Logger == nil {
		opts.Logger = testLogger()
	}
	router := NewRouter(opts)
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	var body healthResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	return rec.Code, body, raw
}

func TestReadyzConverter(t *testing.T) {
	t.Run("failed converter is not ready, like the sidecar", func(t *testing.T) {
		code, body, _ := getReadyz(t, Options{Converter: fakePinger{err: errors.New("connection refused")}})
		assert.Equal(t, http.StatusServiceUnavailable, code)
		assert.Equal(t, "not_ready", body.Status)
		assert.Equal(t, "failed", body.Checks["converter"])
		assert.NotContains(t, body.Checks["converter"], "refused")
	})

	t.Run("unconfigured converter does not fail readiness", func(t *testing.T) {
		code, body, _ := getReadyz(t, Options{})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Status)
		assert.Equal(t, "not_configured", body.Checks["converter"])
		assert.Equal(t, "not_configured", body.Checks["worker"])
	})

	t.Run("healthy converter reports ok", func(t *testing.T) {
		code, body, _ := getReadyz(t, Options{Converter: fakePinger{}})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Checks["converter"])
	})
}

func TestReadyzWorkerBacklog(t *testing.T) {
	backlog := func(oldest float64, has bool, err error) func(context.Context) (float64, bool, error) {
		return func(context.Context) (float64, bool, error) { return oldest, has, err }
	}

	t.Run("old backlog degrades but stays ready with seconds", func(t *testing.T) {
		code, body, raw := getReadyz(t, Options{WorkerBacklog: backlog(3723.9, true, nil)})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Status)
		assert.Equal(t, "degraded", body.Checks["worker"])
		require.NotNil(t, body.WorkerBacklogOldestSeconds)
		assert.Equal(t, int64(3723), *body.WorkerBacklogOldestSeconds)
		assert.Contains(t, raw, "worker_backlog_oldest_seconds")
	})

	t.Run("young backlog is ok and still reports seconds", func(t *testing.T) {
		code, body, _ := getReadyz(t, Options{WorkerBacklog: backlog(42, true, nil)})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Checks["worker"])
		require.NotNil(t, body.WorkerBacklogOldestSeconds)
		assert.Equal(t, int64(42), *body.WorkerBacklogOldestSeconds)
	})

	t.Run("query error degrades but stays ready without seconds", func(t *testing.T) {
		// e.g. river_job missing before migrations run.
		code, body, raw := getReadyz(t, Options{WorkerBacklog: backlog(0, false, errors.New("relation does not exist"))})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Status)
		assert.Equal(t, "degraded", body.Checks["worker"])
		assert.Nil(t, body.WorkerBacklogOldestSeconds)
		assert.NotContains(t, raw, "worker_backlog_oldest_seconds")
	})

	t.Run("no backlog is ok and omits seconds", func(t *testing.T) {
		code, body, raw := getReadyz(t, Options{WorkerBacklog: backlog(0, false, nil)})
		assert.Equal(t, http.StatusOK, code)
		assert.Equal(t, "ok", body.Checks["worker"])
		assert.Nil(t, body.WorkerBacklogOldestSeconds)
		assert.NotContains(t, raw, "worker_backlog_oldest_seconds")
	})
}
