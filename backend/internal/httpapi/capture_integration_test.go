// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// Phase 1B integration: capture OCR (flags, authz, sniffing, fake
// OCR outcomes), save-as-note/source (quota, idempotent replay,
// page order, empty text), page-file authz matrix, worker ingest
// from the pre-written extracted blob, and account export/deletion
// coverage. Roles mirror authz_matrix_integration_test.go.

type fakeCaptureOCR struct {
	extracted ingest.Extracted
	err       error
	calls     int
}

func (f *fakeCaptureOCR) OCR(_ context.Context, _ string, _ []byte) (ingest.Extracted, error) {
	f.calls++
	return f.extracted, f.err
}

var (
	capJPEG = append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, []byte("fake-jpeg-page")...)
	capPNG  = append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("fake-png-page")...)
	capHEIC = []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c', 0, 0, 0, 0}
)

func (c *client) doCapture(path, clientID, saveAs, title string, pages [][]byte, texts, confidences []string) (int, []byte) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(c.t, mw.WriteField("client_id", clientID))
	require.NoError(c.t, mw.WriteField("save_as", saveAs))
	if title != "" {
		require.NoError(c.t, mw.WriteField("title", title))
	}
	for _, text := range texts {
		require.NoError(c.t, mw.WriteField("texts[]", text))
	}
	for _, conf := range confidences {
		require.NoError(c.t, mw.WriteField("confidences[]", conf))
	}
	for i, page := range pages {
		part, err := mw.CreateFormFile("files[]", fmt.Sprintf("page%d.jpg", i+1))
		require.NoError(c.t, err)
		_, err = part.Write(page)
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

type captureSetup struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	blobs blobstore.BlobStore
	enq   *fakeEnqueuer
	fake  *fakeCaptureOCR

	owner, member, recipient, foreign, anon *client
	ownerID                                 pgtype.UUID
	nbID                                    string
	nbUUID                                  pgtype.UUID
}

func (f *captureSetup) router(t *testing.T, pool *pgxpool.Pool, blobs blobstore.BlobStore, enq *fakeEnqueuer, fake *fakeCaptureOCR, captureOn, ocrOn bool, quota int64) http.Handler {
	t.Helper()
	return httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL:        time.Hour,
		Blobs:             blobs,
		Enqueuer:          enq,
		CaptureEnabled:    captureOn,
		OCREnabled:        ocrOn,
		CaptureQuotaBytes: quota,
		CaptureOCR:        fake,
		RateLimits:        httpapi.RateLimitConfig{IngestLimit: 10000, CaptureLimit: 10000},
	})
}

func setupCapture(t *testing.T) *captureSetup {
	t.Helper()
	dsn := testDSN(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()
	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond)
	_, err = sqlDB.ExecContext(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
	require.NoError(t, err)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool, err := db.NewPool(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	q := db.New(pool)
	blobs, err := blobstore.NewLocal(t.TempDir())
	require.NoError(t, err)
	enq := &fakeEnqueuer{}
	conf := 91.0
	fake := &fakeCaptureOCR{extracted: ingest.Extracted{
		Engine: "tesseract", PageCount: 1,
		Pages: []ingest.Page{{
			Page: 1, Text: "Mitochondria produce ATP", Confidence: &conf,
			Words: []ingest.Word{{Text: "Mitochondria", Confidence: 93.5, BBox: []int{10, 20, 30, 12}}},
		}},
	}}
	router := httpapi.NewRouter(httpapi.Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:            pool,
		Pool:          pool,
		AllowedOrigin: "http://localhost:5173",
		PasswordParams: auth.PasswordParams{
			MemoryKiB: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
		},
		SessionTTL:        time.Hour,
		Blobs:             blobs,
		Enqueuer:          enq,
		CaptureEnabled:    true,
		OCREnabled:        true,
		CaptureQuotaBytes: 524288000,
		CaptureOCR:        fake,
		RateLimits:        httpapi.RateLimitConfig{IngestLimit: 10000, CaptureLimit: 10000},
	})
	f := &captureSetup{
		pool: pool, q: q, blobs: blobs, enq: enq, fake: fake,
		owner:     &client{t: t, router: router},
		member:    &client{t: t, router: router},
		recipient: &client{t: t, router: router},
		foreign:   &client{t: t, router: router},
		anon:      &client{t: t, router: router},
	}
	signup := func(c *client, email string) pgtype.UUID {
		code, body := c.do(http.MethodPost, "/api/v1/auth/signup",
			fmt.Sprintf(`{"email":%q,"password":"capture-matrix-password-1"}`, email))
		require.Equal(t, http.StatusCreated, code, string(body))
		var u struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		}
		require.NoError(t, json.Unmarshal(body, &u))
		return authzUUID(t, u.User.ID)
	}
	f.ownerID = signup(f.owner, "owner-capture@example.com")
	memberID := signup(f.member, "member-capture@example.com")
	recipientID := signup(f.recipient, "recipient-capture@example.com")
	signup(f.foreign, "foreign-capture@example.com")

	code, body := f.owner.do(http.MethodPost, "/api/v1/notebooks", `{"title":"Capture notebook"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var nb struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &nb))
	f.nbID = nb.ID
	f.nbUUID = authzUUID(t, nb.ID)
	for userID, role := range map[pgtype.UUID]string{memberID: "member", recipientID: "recipient"} {
		_, err := q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
			NotebookID: f.nbUUID, UserID: userID, Role: role, AddedBy: f.ownerID,
		})
		require.NoError(t, err)
	}
	return f
}

func TestIntegrationCapture(t *testing.T) {
	f := setupCapture(t)
	ctx := context.Background()
	nb := "/api/v1/notebooks/" + f.nbID
	ocrPath := nb + "/captures/ocr"

	goodPage := func() ingest.Extracted { return f.fake.extracted }

	// --- AppConfig: camera_capture true only with both flags on.
	code, body := f.owner.do(http.MethodGet, "/api/v1/config", "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"camera_capture":true`)

	// --- OCR endpoint: flag-off routers answer 403 for the owner.
	for _, tc := range []struct {
		name      string
		captureOn bool
		ocrOn     bool
	}{
		{"capture off, ocr on", false, true},
		{"capture on, ocr off", true, false},
		{"both off", false, false},
	} {
		offRouter := f.router(t, f.pool, f.blobs, f.enq, f.fake, tc.captureOn, tc.ocrOn, 524288000)
		offOwner := &client{t: t, router: offRouter, cookie: f.owner.cookie}
		code, body = offOwner.do(http.MethodGet, "/api/v1/config", "")
		require.Equal(t, http.StatusOK, code, string(body))
		assert.Contains(t, string(body), `"camera_capture":false`, tc.name)
		code, body = offOwner.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
		assert.Equal(t, http.StatusForbidden, code, "%s OCR must be 403: %s", tc.name, string(body))
		// Create answers 403 too (before any body validation that
		// could leak state changes — nothing is stored).
		code, body = offOwner.doCapture(nb+"/captures", "cap-flagoff-1", "note", "x",
			[][]byte{capJPEG}, []string{"text"}, nil)
		assert.Equal(t, http.StatusForbidden, code, "%s create must be 403: %s", tc.name, string(body))
	}

	// --- OCR endpoint: authz matrix (add_source).
	f.fake.err = nil
	f.fake.extracted = goodPage()
	code, _ = f.owner.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusOK, code, "owner OCR")
	code, _ = f.member.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusOK, code, "member OCR")
	code, _ = f.recipient.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusForbidden, code, "recipient cannot add_source, so no OCR")
	code, _ = f.foreign.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusNotFound, code, "stranger learns nothing (404, no flag leak)")
	code, _ = f.anon.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusUnauthorized, code, "anon OCR")

	// PNG and WebP sniff OK.
	webp := append([]byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'W', 'E', 'B', 'P'}, []byte("vp8fake")...)
	for _, tc := range []struct {
		name string
		data []byte
	}{{"png", capPNG}, {"webp", webp}} {
		code, body = f.owner.doMultipart(ocrPath, nil, "page.img", tc.data)
		assert.Equal(t, http.StatusOK, code, "%s OCR: %s", tc.name, string(body))
	}

	// --- OCR endpoint: validation + fake-engine outcomes.
	code, body = f.owner.doMultipart(ocrPath, nil, "notes.pdf", []byte("%PDF-1.4 not an image"))
	assert.Equal(t, http.StatusBadRequest, code, "PDF bytes are not a page image: %s", string(body))

	code, body = f.owner.doMultipart(ocrPath, nil, "photo.heic", capHEIC)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Contains(t, string(body), "HEIC", "HEIC rejection says convert/screenshot")
	assert.Contains(t, string(body), "screenshot")

	oversize := append([]byte{0xff, 0xd8, 0xff}, bytes.Repeat([]byte("x"), (10<<20)+1)...)
	code, _ = f.owner.doMultipart(ocrPath, nil, "big.jpg", oversize)
	assert.Equal(t, http.StatusBadRequest, code, "oversize page must be rejected")

	f.fake.err = &ingest.SidecarError{Code: "ocr_no_text", Status: 422}
	code, body = f.owner.doMultipart(ocrPath, nil, "blank.jpg", capJPEG)
	assert.Equal(t, http.StatusUnprocessableEntity, code, "ocr_no_text is a readable 422: %s", string(body))
	assert.Contains(t, string(body), "could not read")

	f.fake.err = &ingest.SidecarError{Code: "ocr_busy", Status: 503, Retryable: true}
	code, _ = f.owner.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	assert.Equal(t, http.StatusServiceUnavailable, code, "ocr_busy is retryable 503")

	f.fake.err = nil
	f.fake.extracted = goodPage()
	code, body = f.owner.doMultipart(ocrPath, nil, "page.jpg", capJPEG)
	require.Equal(t, http.StatusOK, code, string(body))
	var ocrResp struct {
		Text       string  `json:"text"`
		Confidence float64 `json:"confidence"`
		Engine     string  `json:"engine"`
		Words      []struct {
			Text       string  `json:"text"`
			Confidence float64 `json:"confidence"`
			BBox       []int   `json:"bbox"`
		} `json:"words"`
	}
	require.NoError(t, json.Unmarshal(body, &ocrResp))
	assert.Equal(t, "Mitochondria produce ATP", ocrResp.Text)
	assert.Equal(t, "tesseract", ocrResp.Engine)
	assert.InDelta(t, 91.0, ocrResp.Confidence, 0.001)
	require.Len(t, ocrResp.Words, 1)
	assert.Equal(t, []int{10, 20, 30, 12}, ocrResp.Words[0].BBox)

	// --- Save as note: 201, page order, note content, blobs.
	code, body = f.owner.doCapture(nb+"/captures", "cap-note-1", "note", "Lecture capture",
		[][]byte{capJPEG, capPNG}, []string{"First page text", "Second page text"}, []string{"90", ""})
	require.Equal(t, http.StatusCreated, code, string(body))
	var capResp struct {
		CaptureID string  `json:"capture_id"`
		SaveAs    string  `json:"save_as"`
		SourceID  *string `json:"source_id"`
		NoteID    *string `json:"note_id"`
		PageCount int     `json:"page_count"`
	}
	require.NoError(t, json.Unmarshal(body, &capResp))
	assert.Equal(t, "note", capResp.SaveAs)
	assert.Equal(t, 2, capResp.PageCount)
	require.NotNil(t, capResp.NoteID)
	assert.Nil(t, capResp.SourceID)
	noteCaptureID := capResp.CaptureID

	code, body = f.owner.do(http.MethodGet, nb+"/notes", "")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), "--- Page 1 ---")
	assert.Contains(t, string(body), "First page text")
	assert.Contains(t, string(body), "--- Page 2 ---")
	assert.Contains(t, string(body), "Second page text")

	capUUID := authzUUID(t, noteCaptureID)
	storedPages, err := f.q.ListCapturePagesByCapture(ctx, capUUID)
	require.NoError(t, err)
	require.Len(t, storedPages, 2)
	assert.Equal(t, int32(1), storedPages[0].PageNumber)
	assert.Equal(t, "First page text", storedPages[0].OcrText)
	assert.Equal(t, int32(2), storedPages[1].PageNumber)
	assert.Equal(t, "Second page text", storedPages[1].OcrText)
	assert.Equal(t, "image/jpeg", storedPages[0].ContentType)
	assert.Equal(t, "image/png", storedPages[1].ContentType)
	require.True(t, storedPages[0].Confidence.Valid)
	assert.False(t, storedPages[1].Confidence.Valid, "empty confidences[] entry is unknown")
	ok, err := f.blobs.Exists(ctx, storedPages[0].BlobKey)
	require.NoError(t, err)
	assert.True(t, ok, "original page blob stored at captures/{id}/1.jpg")

	// --- Page file: owner/member/recipient 200, foreign 404, anon 401.
	pagePath := "/api/v1/captures/" + noteCaptureID + "/pages/1/file"
	for _, tc := range []struct {
		name string
		c    *client
		want int
	}{
		{"owner", f.owner, 200}, {"member", f.member, 200},
		{"recipient", f.recipient, 200}, {"foreign", f.foreign, 404}, {"anon", f.anon, 401},
	} {
		code, body = tc.c.do(http.MethodGet, pagePath, "")
		assert.Equal(t, tc.want, code, "page file as %s", tc.name)
		if tc.want == 200 {
			assert.Equal(t, capJPEG, body, "byte-exact original as %s", tc.name)
		}
	}
	code, _ = f.owner.do(http.MethodGet, "/api/v1/captures/"+noteCaptureID+"/pages/9/file", "")
	assert.Equal(t, http.StatusNotFound, code, "missing page is 404")

	// --- Idempotent replay: 200, same capture, no new rows/blobs.
	countPages := func() int {
		var n int
		require.NoError(t, f.pool.QueryRow(ctx,
			"SELECT count(*) FROM capture_pages WHERE owner_id = $1", f.ownerID).Scan(&n))
		return n
	}
	before := countPages()
	code, body = f.owner.doCapture(nb+"/captures", "cap-note-1", "note", "Lecture capture",
		[][]byte{capJPEG, capPNG}, []string{"First page text", "Second page text"}, []string{"90", ""})
	assert.Equal(t, http.StatusOK, code, "replay is 200: %s", string(body))
	var replay struct {
		CaptureID string `json:"capture_id"`
	}
	require.NoError(t, json.Unmarshal(body, &replay))
	assert.Equal(t, noteCaptureID, replay.CaptureID)
	assert.Equal(t, before, countPages(), "replay stores no new page rows")

	// --- Empty edited text everywhere is 400 and stores nothing.
	code, _ = f.owner.doCapture(nb+"/captures", "cap-empty-1", "note", "Empty",
		[][]byte{capJPEG}, []string{"  "}, nil)
	assert.Equal(t, http.StatusBadRequest, code, "all-empty edited text")
	assert.Equal(t, before, countPages())

	// --- Save as source: queued capture source + extracted blob,
	// then worker ingest (blob, not re-OCR) to ready.
	code, body = f.member.doCapture(nb+"/captures", "cap-src-1", "source", "Chapter capture",
		[][]byte{capJPEG}, []string{"Mitochondria produce ATP for the cell. " + strings.Repeat("More study text. ", 30)}, []string{"88.5"})
	require.Equal(t, http.StatusCreated, code, string(body))
	var srcResp struct {
		CaptureID string  `json:"capture_id"`
		SaveAs    string  `json:"save_as"`
		SourceID  *string `json:"source_id"`
		NoteID    *string `json:"note_id"`
		PageCount int     `json:"page_count"`
	}
	require.NoError(t, json.Unmarshal(body, &srcResp))
	require.NotNil(t, srcResp.SourceID, "member may save as source (add_source)")
	assert.Equal(t, 1, srcResp.PageCount)
	srcPath := "/api/v1/sources/" + *srcResp.SourceID
	code, body = f.owner.do(http.MethodGet, srcPath, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"type":"capture"`)
	assert.Contains(t, string(body), `"status":"queued"`)
	assert.Contains(t, f.enq.ingested, *srcResp.SourceID, "ingest job enqueued in the create tx")

	extractedKey := fmt.Sprintf("sources/%s/extracted.json", *srcResp.SourceID)
	rc, err := f.blobs.Get(ctx, extractedKey)
	require.NoError(t, err)
	rawExtracted, err := io.ReadAll(rc)
	_ = rc.Close()
	require.NoError(t, err)
	assert.Contains(t, string(rawExtracted), "tesseract-edited")
	assert.Contains(t, string(rawExtracted), "Mitochondria produce ATP")

	svc := &ingest.Service{Store: f.q, Blobs: f.blobs, Sidecar: fakeExtractor{}}
	require.NoError(t, svc.Ingest(ctx, authzUUID(t, *srcResp.SourceID), false))
	code, body = f.owner.do(http.MethodGet, srcPath, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"status":"ready"`, "capture source ready after worker ingest: %s", string(body))
	var chunkPages int
	require.NoError(t, f.pool.QueryRow(ctx,
		"SELECT count(*) FROM chunks WHERE source_id = $1 AND page = 1",
		authzUUID(t, *srcResp.SourceID)).Scan(&chunkPages))
	assert.GreaterOrEqual(t, chunkPages, 1, "citations anchor to captured page 1")

	// Recipient cannot create captures at all.
	code, _ = f.recipient.doCapture(nb+"/captures", "cap-recip-1", "note", "Nope",
		[][]byte{capJPEG}, []string{"text"}, nil)
	assert.Equal(t, http.StatusForbidden, code, "recipient create capture")
	code, _ = f.foreign.doCapture(nb+"/captures", "cap-foreign-1", "note", "Nope",
		[][]byte{capJPEG}, []string{"text"}, nil)
	assert.Equal(t, http.StatusNotFound, code, "stranger create capture")

	// --- Quota: a tiny-quota router answers 413 and stores nothing,
	// while an idempotent replay still succeeds (quota untouched).
	quotaRouter := f.router(t, f.pool, f.blobs, f.enq, f.fake, true, true, 10)
	quotaOwner := &client{t: t, router: quotaRouter, cookie: f.owner.cookie}
	before = countPages()
	code, body = quotaOwner.doCapture(nb+"/captures", "cap-quota-1", "note", "Too big for quota",
		[][]byte{capJPEG}, []string{"quota text"}, nil)
	assert.Equal(t, http.StatusRequestEntityTooLarge, code, "quota exceeded is 413: %s", string(body))
	assert.Contains(t, string(body), "quota")
	assert.Equal(t, before, countPages(), "413 stores nothing")
	code, body = quotaOwner.doCapture(nb+"/captures", "cap-note-1", "note", "Lecture capture",
		[][]byte{capJPEG, capPNG}, []string{"First page text", "Second page text"}, nil)
	assert.Equal(t, http.StatusOK, code, "replay bypasses quota (nothing new stored): %s", string(body))

	// --- Account export: captures + page metadata, no blob keys/bytes.
	code, body = f.owner.do(http.MethodGet, "/api/v1/me/export", "")
	require.Equal(t, http.StatusOK, code, string(body))
	export := string(body)
	assert.Contains(t, export, `"captures"`)
	assert.Contains(t, export, "cap-note-1")
	assert.Contains(t, export, "First page text")
	assert.NotContains(t, export, "blob_key", "export must not carry blob keys")
	assert.NotContains(t, export, "captures/"+noteCaptureID, "export must not carry blob key paths")

	// --- Account deletion: rows cascade, page blobs removed.
	// (A disposable user on the same notebook, cleaned up last.)
	deleter := &client{t: t, router: f.owner.router}
	code, body = deleter.do(http.MethodPost, "/api/v1/auth/signup",
		`{"email":"deleter-capture@example.com","password":"capture-deleter-password-1"}`)
	require.Equal(t, http.StatusCreated, code, string(body))
	var du struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	require.NoError(t, json.Unmarshal(body, &du))
	deleterID := authzUUID(t, du.User.ID)
	_, err = f.q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: f.nbUUID, UserID: deleterID, Role: "member", AddedBy: f.ownerID,
	})
	require.NoError(t, err)
	code, body = deleter.doCapture(nb+"/captures", "cap-delete-1", "note", "Delete me capture",
		[][]byte{capJPEG}, []string{"delete me text"}, nil)
	require.Equal(t, http.StatusCreated, code, string(body))
	delPages, err := f.q.ListCapturePagesByOwner(ctx, deleterID)
	require.NoError(t, err)
	require.Len(t, delPages, 1)
	delKey := delPages[0].BlobKey

	code, _ = deleter.do(http.MethodDelete, "/api/v1/me", `{"password":"wrong password"}`)
	assert.Equal(t, http.StatusUnauthorized, code, "wrong password deletes nothing")
	code, body = deleter.do(http.MethodDelete, "/api/v1/me", `{"password":"capture-deleter-password-1"}`)
	require.Equal(t, http.StatusNoContent, code, string(body))

	remaining, err := f.q.ListCapturesByOwner(ctx, deleterID)
	require.NoError(t, err)
	assert.Empty(t, remaining, "capture rows cascade with the user")
	exists, err := f.blobs.Exists(ctx, delKey)
	require.NoError(t, err)
	assert.False(t, exists, "capture page blob deleted with the account")
}
