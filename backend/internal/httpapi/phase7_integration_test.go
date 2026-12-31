// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Phase 7: notes/highlights CRUD + permissions, source file download,
// server-side output generation/regenerate, default_model PATCH.
func TestIntegrationPhase7(t *testing.T) {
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
	q := db.New(pool)
	blobs, err := blobstore.NewLocal(t.TempDir())
	require.NoError(t, err)
	pdfBytes := []byte("%PDF-1.4 phase7 fixture")
	_, err = blobs.Put(ctx, "sources/fixture/original", bytes.NewReader(pdfBytes))
	require.NoError(t, err)

	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 7)
	}
	enq := &fakeEnqueuer{}
	mockFactory := func(providers.Config) (providers.Provider, error) {
		return &providers.MockProvider{Response: "## Overview\nCells make ATP [1]. Bogus [9]. " +
			"This summary keeps going with enough words to pass the Phase 10 schema check for a summary body.\n\n" +
			"## Key ideas\nMitochondria produce ATP for the cell [1], and that energy powers the work cells do every day.\n\n" +
			"## Conclusion\nATP is the point of the source [1]."}, nil
	}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL:      time.Hour,
		MasterKey:       masterKey,
		Blobs:           blobs,
		Enqueuer:        enq,
		ProviderFactory: mockFactory,
	})
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}   // recipient
	carol := &client{t: t, router: router} // no access
	signup := func(c *client, email string) string {
		code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
			fmt.Sprintf(`{"email":%q,"password":"not-a-real-password-test-fixture"}`, email))
		require.Equal(t, http.StatusCreated, code, string(body))
		var u struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		require.NoError(t, json.Unmarshal(body, &u))
		return u.User.ID
	}
	aliceID := signup(alice, "alice7@example.com")
	bobID := signup(bob, "bob7@example.com")
	signup(carol, "carol7@example.com")

	code, body := alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Bio"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	notebookID := pgtype.UUID{Valid: true}
	require.NoError(t, notebookID.Scan(nb.ID))
	bobUUID := pgtype.UUID{Valid: true}
	require.NoError(t, bobUUID.Scan(bobID))
	aliceUUID := pgtype.UUID{Valid: true}
	require.NoError(t, aliceUUID.Scan(aliceID))
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: notebookID, UserID: bobUUID, Role: "recipient", AddedBy: aliceUUID,
	})
	require.NoError(t, err)

	src, err := q.CreateSource(ctx, db.CreateSourceParams{
		NotebookID: notebookID, Type: "pdf", Title: "Cells",
		BlobKey: pgtype.Text{String: "sources/fixture/original", Valid: true},
		Status:  "ready", KeyTopics: []byte(`[]`), CreatedBy: aliceUUID,
	})
	require.NoError(t, err)
	_, err = q.CreateChunk(ctx, db.CreateChunkParams{
		SourceID: src.ID, Position: 0, Text: "Mitochondria produce ATP.",
		Page: pgtype.Int4{Int32: 1, Valid: true}, CharStart: 0, CharEnd: 25,
	})
	require.NoError(t, err)
	srcID := src.ID.String()

	// Notes: owner CRUD, recipient view-only (403 mutate), carol 404.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/notes", `{}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var note struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &note))
	code, body = alice.do(http.MethodPatch, "/api/v1/notes/"+note.ID,
		`{"title":"Revision","plain_text":"ATP","content":{"type":"doc","content":[]}}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Revision")
	code, body = bob.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/notes", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Revision")
	code, _ = bob.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/notes", `{}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = bob.do(http.MethodPatch, "/api/v1/notes/"+note.ID, `{"title":"Hijack"}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = carol.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/notes", "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/notes",
		`{"from_message_id":"00000000-0000-4000-8000-000000000001"}`)
	assert.Equal(t, http.StatusBadRequest, code)

	// CSRF: mutating without the header is 403 even with a session.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/notes", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: "pagr_session", Value: alice.cookie})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Highlights: personal list, recipient cannot create, foreign 404.
	code, body = alice.do(http.MethodPost, "/api/v1/sources/"+srcID+"/highlights",
		`{"anchor":{"quote":"Mitochondria","prefix":"","suffix":" produce","page":1}}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var hl struct {
		ID    string `json:"id"`
		Color string `json:"color"`
	}
	require.NoError(t, json.Unmarshal(body, &hl))
	assert.Equal(t, "crimson", hl.Color)
	code, body = alice.do(http.MethodGet, "/api/v1/sources/"+srcID+"/highlights", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Mitochondria")
	code, body = bob.do(http.MethodGet, "/api/v1/sources/"+srcID+"/highlights", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.NotContains(t, string(body), "Mitochondria", "highlights are personal")
	code, _ = bob.do(http.MethodPost, "/api/v1/sources/"+srcID+"/highlights",
		`{"anchor":{"quote":"x","page":1}}`)
	assert.Equal(t, http.StatusForbidden, code)
	code, _ = bob.do(http.MethodDelete, "/api/v1/highlights/"+hl.ID, "")
	assert.Equal(t, http.StatusNotFound, code)
	code, body = alice.do(http.MethodPatch, "/api/v1/highlights/"+hl.ID, `{"color":"amber","note":"exam"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "amber")

	// Source file: owner + recipient can download, carol 404.
	for _, c := range []*client{alice, bob} {
		code, body = c.do(http.MethodGet, "/api/v1/sources/"+srcID+"/file", "")
		require.Equal(t, http.StatusOK, code, string(body))
		assert.Equal(t, string(pdfBytes), string(body))
	}
	code, _ = carol.do(http.MethodGet, "/api/v1/sources/"+srcID+"/file", "")
	assert.Equal(t, http.StatusNotFound, code)

	// Generation: no connection -> honest 422, nothing persisted.
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_connection")
	// Connection without default model -> no_model; PATCH sets it.
	code, body = alice.do(http.MethodPost, "/api/v1/connections",
		`{"kind":"api_key","api_key":"sk-test-1234"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var conn struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &conn))
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	assert.Equal(t, http.StatusUnprocessableEntity, code, string(body))
	assert.Contains(t, string(body), "no_model")
	code, _ = bob.do(http.MethodPatch, "/api/v1/connections/"+conn.ID, `{"default_model":"evil"}`)
	assert.Equal(t, http.StatusNotFound, code)
	code, body = alice.do(http.MethodPatch, "/api/v1/connections/"+conn.ID, `{"default_model":"mock-1"}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "mock-1")

	ring, err := providers.NewSingleKeyCipher(masterKey)
	require.NoError(t, err)
	genSvc := &outputs.Service{Store: q, Connections: providers.NewConnectionService(
		q, ring, providers.ConnectionOptions{ProviderFactory: mockFactory})}
	runGen := func() {
		t.Helper()
		require.NotEmpty(t, enq.generated)
		require.NoError(t, genSvc.Run(ctx, enq.generated[len(enq.generated)-1], 1, 3))
	}
	code, body = alice.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"summary"}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var out struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		Status  string `json:"status"`
		Payload struct {
			Body      string `json:"body"`
			Citations []any  `json:"citations"`
		} `json:"payload"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, 1, out.Version)
	assert.Equal(t, "queued", out.Status)
	runGen()
	code, body = alice.do(http.MethodGet, "/api/v1/notebooks/"+nb.ID+"/outputs", "")
	require.Equal(t, http.StatusOK, code, string(body))
	var listed struct {
		Items []struct {
			ID      string `json:"id"`
			Status  string `json:"status"`
			Payload struct {
				Body      string `json:"body"`
				Citations []any  `json:"citations"`
			} `json:"payload"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	require.Len(t, listed.Items, 1)
	assert.Equal(t, "ready", listed.Items[0].Status)
	assert.Contains(t, listed.Items[0].Payload.Body, "[1]")
	assert.NotContains(t, listed.Items[0].Payload.Body, "[9]", "invalid markers stripped")
	assert.Len(t, listed.Items[0].Payload.Citations, 1)
	// Regenerate -> new queued version; recipient cannot generate.
	code, body = alice.do(http.MethodPost, "/api/v1/outputs/"+out.ID+"/regenerate", `{}`)
	require.Equal(t, http.StatusAccepted, code, string(body))
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, 2, out.Version)
	runGen()
	code, _ = bob.do(http.MethodPost, "/api/v1/notebooks/"+nb.ID+"/outputs", `{"kind":"faq"}`)
	assert.Equal(t, http.StatusForbidden, code)

	// Cleanup paths.
	code, _ = alice.do(http.MethodDelete, "/api/v1/highlights/"+hl.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = alice.do(http.MethodDelete, "/api/v1/notes/"+note.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
}
