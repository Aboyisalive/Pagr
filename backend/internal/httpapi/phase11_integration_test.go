// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
)

// Phase 11: auto_summarize round-trips through PATCH/GET /me, and
// notebook instructions reach the generation prompt.
func TestIntegrationPhase11(t *testing.T) {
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
	blobs, err := blobstore.NewLocal(t.TempDir())
	require.NoError(t, err)
	masterKey := make([]byte, 32)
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
		Blobs:      blobs,
	})

	alice := &client{t: t, router: router}
	code, body := alice.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"alice11@example.com","password":"not-a-real-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var signupResp struct {
		User struct {
			AutoSummarize bool `json:"auto_summarize"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(body, &signupResp))
	assert.False(t, signupResp.User.AutoSummarize, "auto_summarize defaults off")
	var me struct {
		AutoSummarize bool `json:"auto_summarize"`
	}

	code, body = alice.do(http.MethodPatch, "/api/v1/me", `{"auto_summarize":true}`)
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &me))
	assert.True(t, me.AutoSummarize)

	code, body = alice.do(http.MethodGet, "/api/v1/me", "")
	require.Equal(t, http.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &me))
	assert.True(t, me.AutoSummarize, "persisted")

	// Instructions appear in the generation prompt (chat prompt is
	// covered in internal/chat).
	system, _ := outputs.BuildPrompt("summary", "en", "", "Explain like a tutor.", "[1] text")
	assert.Contains(t, system, "Explain like a tutor.")
}
