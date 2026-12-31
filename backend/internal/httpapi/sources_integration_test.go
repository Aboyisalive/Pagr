// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
)

type fakeEnqueuer struct {
	ingested, summarized []string
	generated            []outputs.Args
}

func (f *fakeEnqueuer) EnqueueIngest(_ context.Context, id pgtype.UUID) error {
	f.ingested = append(f.ingested, id.String())
	return nil
}
func (f *fakeEnqueuer) EnqueueIngestTx(_ context.Context, _ pgx.Tx, id pgtype.UUID) error {
	f.ingested = append(f.ingested, id.String())
	return nil
}

// failingBlobstore fails every Put, to prove source creation leaves no
// orphaned queued row when the blob store fails.
type failingBlobstore struct{}

func (failingBlobstore) Put(context.Context, string, io.Reader) (int64, error) {
	return 0, io.ErrClosedPipe
}
func (failingBlobstore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, io.ErrClosedPipe
}
func (failingBlobstore) Delete(context.Context, string) error { return nil }
func (failingBlobstore) Exists(context.Context, string) (bool, error) {
	return false, io.ErrClosedPipe
}
func (f *fakeEnqueuer) EnqueueOCR(_ context.Context, id pgtype.UUID) error {
	f.ingested = append(f.ingested, id.String())
	return nil
}
func (f *fakeEnqueuer) EnqueueSummarize(_ context.Context, id, _ pgtype.UUID) error {
	f.summarized = append(f.summarized, id.String())
	return nil
}
func (f *fakeEnqueuer) EnqueueGenerateOutput(_ context.Context, args outputs.Args) error {
	f.generated = append(f.generated, args)
	return nil
}

type fakeExtractor struct{}

func (fakeExtractor) ExtractPDF(context.Context, string, []byte) (ingest.Extracted, error) {
	return ingest.Extracted{PageCount: 1, Pages: []ingest.Page{{Page: 1, Text: "PDF text about cells."}}}, nil
}
func (fakeExtractor) ExtractDocument(context.Context, string, []byte) (ingest.Extracted, error) {
	return ingest.Extracted{PageCount: 1, Pages: []ingest.Page{{Page: 1, Text: "Document text about cells."}}}, nil
}
func (fakeExtractor) OCR(context.Context, string, []byte) (ingest.Extracted, error) {
	return ingest.Extracted{PageCount: 1, Pages: []ingest.Page{{Page: 1, Text: "OCR text about cells."}}}, nil
}
func (fakeExtractor) ExtractURL(context.Context, string) (ingest.Extracted, error) {
	return ingest.Extracted{Title: "Web", PageCount: 1, Pages: []ingest.Page{{Page: 1, Text: "Web text."}}}, nil
}
func (fakeExtractor) ExtractYouTube(context.Context, string) (ingest.Extracted, error) {
	return ingest.Extracted{}, &ingest.SidecarError{Code: "no_captions", Status: 422}
}
func (fakeExtractor) Embed(_ context.Context, texts []string) (string, [][]float32, error) {
	vecs := make([][]float32, len(texts))
	for i := range vecs {
		vecs[i] = make([]float32, 384)
		vecs[i][0] = 1
	}
	return "fake-model", vecs, nil
}

func (c *client) doMultipart(path string, fields map[string]string, fileName string, fileData []byte) (int, []byte) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(c.t, mw.WriteField(k, v))
	}
	if fileName != "" {
		part, err := mw.CreateFormFile("file", fileName)
		require.NoError(c.t, err)
		_, err = part.Write(fileData)
		require.NoError(c.t, err)
	}
	require.NoError(c.t, mw.Close())
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Pagr-CSRF", "1")
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "pagr_session", Value: c.cookie})
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// Phase 4B integration: source create (text/pdf/url/youtube), validation,
// cross-user 404, worker ingest to ready with chunks, content, toggle,
// delete cleanup.
func TestIntegrationSources(t *testing.T) {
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
	enq := &fakeEnqueuer{}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		Blobs:      blobs,
		Enqueuer:   enq,
	})
	alice := &client{t: t, router: router}
	bob := &client{t: t, router: router}
	code, _ := alice.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"alice@example.com","password":"not-a-real-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code)
	code, body := alice.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Bio"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	sourcesPath := "/api/v1/notebooks/" + nb.ID + "/sources"

	// Validation failures.
	code, _ = alice.doMultipart(sourcesPath, map[string]string{"type": "bogus"}, "", nil)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.doMultipart(sourcesPath, map[string]string{"type": "url", "url": "ftp://x"}, "", nil)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.doMultipart(sourcesPath, map[string]string{"type": "youtube", "url": "https://example.com/v"}, "", nil)
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.doMultipart(sourcesPath, map[string]string{"type": "pdf"}, "x.pdf", []byte("not a pdf"))
	assert.Equal(t, http.StatusBadRequest, code)
	code, _ = alice.doMultipart(sourcesPath,
		map[string]string{"type": "text", "text": strings.Repeat("a", 500_001)}, "", nil)
	assert.Equal(t, http.StatusBadRequest, code)

	// Create text + pdf + youtube sources.
	code, body = alice.doMultipart(sourcesPath,
		map[string]string{"type": "text", "title": "Notes", "text": strings.Repeat("Mitosis divides cells. ", 50)}, "", nil)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var src struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(body, &src))
	assert.Equal(t, "queued", src.Status)

	code, body = alice.doMultipart(sourcesPath, map[string]string{"type": "pdf"},
		"cells.pdf", []byte("%PDF-1.4 fake"))
	require.Equal(t, http.StatusAccepted, code, string(body))
	var pdfSrc struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &pdfSrc))

	code, body = alice.doMultipart(sourcesPath,
		map[string]string{"type": "youtube", "url": "https://www.youtube.com/watch?v=abc"}, "", nil)
	require.Equal(t, http.StatusAccepted, code, string(body))
	var ytSrc struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &ytSrc))
	assert.Len(t, enq.ingested, 3)

	// Atomic create: a blob-store failure must leave no orphaned
	// queued source row (and enqueue nothing).
	badRouter := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL: time.Hour,
		Blobs:      failingBlobstore{},
		Enqueuer:   enq,
	})
	badAlice := &client{t: t, router: badRouter, cookie: alice.cookie}
	var sourceCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM sources WHERE notebook_id=$1::uuid", nb.ID).Scan(&sourceCount))
	code, _ = badAlice.doMultipart(sourcesPath,
		map[string]string{"type": "text", "title": "Doomed", "text": "never stored"}, "", nil)
	assert.Equal(t, http.StatusInternalServerError, code)
	var sourceCountAfter int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM sources WHERE notebook_id=$1::uuid", nb.ID).Scan(&sourceCountAfter))
	assert.Equal(t, sourceCount, sourceCountAfter, "blob failure must not leave an orphaned queued row")
	assert.Len(t, enq.ingested, 3, "blob failure must not enqueue ingestion")

	// Bob: 404 everywhere.
	code, _ = bob.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"bob@example.com","password":"not-a-real-bob-password-test-fixture"}`)
	require.Equal(t, http.StatusCreated, code)
	code, _ = bob.do(http.MethodGet, sourcesPath, "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = bob.do(http.MethodGet, "/api/v1/sources/"+src.ID, "")
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = bob.do(http.MethodDelete, "/api/v1/sources/"+src.ID, "")
	assert.Equal(t, http.StatusNotFound, code)

	// Run the worker logic directly (fake sidecar) for all three.
	svc := &ingest.Service{Store: db.New(pool), Blobs: blobs, Sidecar: fakeExtractor{}}
	for _, idStr := range []string{src.ID, pdfSrc.ID, ytSrc.ID} {
		var id pgtype.UUID
		require.NoError(t, id.Scan(idStr))
		_ = svc.Ingest(ctx, id, false)
	}
	code, body = alice.do(http.MethodGet, "/api/v1/sources/"+src.ID, "")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), `"status":"ready"`)
	assert.Contains(t, string(body), "fake-model")
	code, body = alice.do(http.MethodGet, "/api/v1/sources/"+ytSrc.ID, "")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), `"status":"failed"`)
	assert.Contains(t, string(body), "no captions")

	var chunkCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM chunks").Scan(&chunkCount))
	assert.GreaterOrEqual(t, chunkCount, 2)
	// Children carry the embeddings now (parents are not embedded).
	var childCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM chunk_embeddings WHERE embedding IS NOT NULL").Scan(&childCount))
	assert.GreaterOrEqual(t, childCount, 2)

	// Content, toggle, summarize enqueue, delete cleanup.
	code, body = alice.do(http.MethodGet, "/api/v1/sources/"+src.ID+"/content", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), "Mitosis")
	code, body = alice.do(http.MethodPatch, "/api/v1/sources/"+src.ID, `{"enabled":false}`)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"enabled":false`)
	code, _ = alice.do(http.MethodPost, "/api/v1/sources/"+src.ID+"/summarize", "")
	assert.Equal(t, http.StatusAccepted, code)
	assert.Len(t, enq.summarized, 1)

	code, _ = alice.do(http.MethodDelete, "/api/v1/sources/"+src.ID, "")
	assert.Equal(t, http.StatusNoContent, code)
	code, _ = alice.do(http.MethodGet, "/api/v1/sources/"+src.ID, "")
	assert.Equal(t, http.StatusNotFound, code)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM chunks c JOIN sources s ON s.id=c.source_id WHERE s.id=$1::uuid",
		src.ID).Scan(&chunkCount))
	assert.Equal(t, 0, chunkCount)
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM chunk_embeddings ce JOIN sources s ON s.id=ce.source_id WHERE s.id=$1::uuid",
		src.ID).Scan(&childCount))
	assert.Equal(t, 0, childCount, "child embeddings cascade with the deleted source")

	// Events.
	var eventCount int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM events WHERE type IN ('source_added','source_ready','source_failed')").Scan(&eventCount))
	assert.GreaterOrEqual(t, eventCount, 5)
}
