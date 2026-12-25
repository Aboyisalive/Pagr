// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The statusRecorder must pass Flush through (Phase 5B SSE): a handler
// behind the logging/recovery middleware streams token by token.
func TestStatusRecorderFlushes(t *testing.T) {
	rec := httptest.NewRecorder()
	sr := &statusRecorder{ResponseWriter: rec}
	flusher, ok := any(sr).(http.Flusher)
	require.True(t, ok, "statusRecorder must implement http.Flusher")
	_, err := sr.Write([]byte("event: token\n\n"))
	require.NoError(t, err)
	flusher.Flush()
	assert.True(t, rec.Flushed)
	assert.Equal(t, http.StatusOK, sr.status)

	// Unwrap lets http.ResponseController reach the real writer.
	assert.Same(t, rec, sr.Unwrap())
	rc := http.NewResponseController(sr)
	require.NoError(t, rc.Flush())
}

// The chat streaming route gets the long budget; other routes keep the
// configured timeout.
func TestRequestTimeoutChatStreamExemption(t *testing.T) {
	deadlineIn := func(method, path string) time.Duration {
		var got time.Duration
		handler := requestTimeout(time.Second)(http.HandlerFunc(
			func(_ http.ResponseWriter, r *http.Request) {
				deadline, ok := r.Context().Deadline()
				require.True(t, ok)
				got = time.Until(deadline)
			}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
		return got
	}
	assert.Less(t, deadlineIn(http.MethodPost, "/api/v1/notebooks/x/retrieve"), 2*time.Second)
	assert.Greater(t, deadlineIn(http.MethodPost,
		"/api/v1/chats/123e4567-e89b-12d3-a456-426614174000/messages"), time.Minute)
	// Client-message save and reads are not streams.
	assert.Less(t, deadlineIn(http.MethodPost,
		"/api/v1/chats/123e4567-e89b-12d3-a456-426614174000/messages/client"), 2*time.Second)
	assert.Less(t, deadlineIn(http.MethodGet,
		"/api/v1/chats/123e4567-e89b-12d3-a456-426614174000/messages"), 2*time.Second)
}
