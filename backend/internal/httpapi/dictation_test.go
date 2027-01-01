// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

func dictationTestRouter(svc connectionService, voiceEnabled bool) http.Handler {
	srv := NewServer(Options{Logger: testLogger(), VoiceEnabled: voiceEnabled})
	srv.connSvc = svc
	srv.userResolver = func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
		return db.User{ID: oauthUserID}, db.Session{ID: oauthSessionID}, true
	}
	return srv.Router()
}

func dictationRequest(t *testing.T, fileBytes []byte, fileMime, duration, language, connectionID string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	// Explicit part header: CreateFormFile cannot set the file's
	// Content-Type, which this endpoint sniffs against the mime.
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="dictation.webm"`)
	partHeader.Set("Content-Type", fileMime)
	filePart, err := writer.CreatePart(partHeader)
	require.NoError(t, err)
	_, err = filePart.Write(fileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("duration_ms", duration))
	if language != "" {
		require.NoError(t, writer.WriteField("language", language))
	}
	if connectionID != "" {
		require.NoError(t, writer.WriteField("connection_id", connectionID))
	}
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/api/v1/dictation/transcribe", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Pagr-CSRF", "1")
	return req
}

func doDictation(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestDictationTranscribeFlagOff403(t *testing.T) {
	router := dictationTestRouter(&stubConnService{}, false)
	rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm", "1000", "en", ""))
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

func TestDictationTranscribeNotConfigured503(t *testing.T) {
	srv := NewServer(Options{Logger: testLogger(), VoiceEnabled: true})
	srv.userResolver = func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool) {
		return db.User{ID: oauthUserID}, db.Session{ID: oauthSessionID}, true
	}
	rec := doDictation(srv.Router(), dictationRequest(t, webmBytes, "audio/webm", "1000", "en", ""))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
}

func TestDictationTranscribeBadMimeAndSniff400(t *testing.T) {
	router := dictationTestRouter(&stubConnService{}, true)

	rec := doDictation(router, dictationRequest(t, []byte("%PDF-1.7 nope"), "application/pdf", "1000", "", ""))
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// Declared webm but the bytes are mp4: magic sniff rejects it.
	rec = doDictation(router, dictationRequest(t, mp4Bytes, "audio/webm", "1000", "", ""))
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "does not look like")
}

func TestDictationTranscribeOversizeAndDuration400(t *testing.T) {
	router := dictationTestRouter(&stubConnService{}, true)

	oversize := make([]byte, maxVoiceAudioBytes+1)
	copy(oversize, webmBytes)
	rec := doDictation(router, dictationRequest(t, oversize, "audio/webm", "1000", "", ""))
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "15 MiB")

	for _, duration := range []string{"0", "600001", "-5", "not-a-number"} {
		rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm", duration, "", ""))
		assert.Equal(t, http.StatusBadRequest, rec.Code, "duration %q: %s", duration, rec.Body.String())
	}

	// Exactly at both caps is fine (duration only; size already covered).
	rec = doDictation(router, dictationRequest(t, webmBytes, "audio/webm", "600000", "", ""))
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestDictationTranscribeBadConnectionID400(t *testing.T) {
	router := dictationTestRouter(&stubConnService{}, true)
	rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm", "1000", "", "not-a-uuid"))
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}

func TestDictationTranscribeNoConnection422(t *testing.T) {
	stub := &stubConnService{transcribeErr: providers.ErrNoDictationConnection}
	router := dictationTestRouter(stub, true)
	rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm", "1000", "", ""))
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	var problem ProblemDetails
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Contains(t, problem.Detail, "OpenRouter")
	assert.Contains(t, problem.Detail, "Groq")
}

func TestDictationTranscribeForeignConnection404(t *testing.T) {
	stub := &stubConnService{transcribeErr: providers.ErrConnectionNotFound}
	router := dictationTestRouter(stub, true)
	rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm", "1000", "", "123e4567-e89b-12d3-a456-426614174000"))
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assert.True(t, stub.transcribeConnID.Valid)
}

func TestDictationTranscribeSuccess(t *testing.T) {
	stub := &stubConnService{}
	router := dictationTestRouter(stub, true)
	rec := doDictation(router, dictationRequest(t, webmBytes, "audio/webm;codecs=opus", "2500", "en-US", ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp DictationTranscribeResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "transcribed words", resp.Text)
	assert.Equal(t, "Groq", resp.ProviderLabel)
	assert.Equal(t, "whisper-large-v3", resp.Model)

	assert.Equal(t, oauthUserID, stub.transcribeUser)
	assert.False(t, stub.transcribeConnID.Valid, "omitted connection_id auto-picks")
	assert.Equal(t, "audio/webm", stub.transcribeIn.MimeType)
	assert.Equal(t, "dictation.webm", stub.transcribeIn.Filename)
	assert.Equal(t, "en", stub.transcribeIn.Language, "primary subtag only")
	assert.Equal(t, webmBytes, stub.transcribeIn.Audio)
}

func TestDictationRateLimitBucket(t *testing.T) {
	limiter := newClientLimiter(RateLimitConfig{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/dictation/transcribe", nil)
	bucket, limit := limiter.bucketFor(req)
	assert.Equal(t, "dictation", bucket)
	assert.Equal(t, 20, limit)

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/dictation/transcribe", nil)
	bucket, _ = limiter.bucketFor(getReq)
	assert.Empty(t, bucket)
}

func TestSanitizeDictationLanguage(t *testing.T) {
	assert.Equal(t, "en", sanitizeDictationLanguage("en"))
	assert.Equal(t, "en", sanitizeDictationLanguage("en-US"))
	assert.Equal(t, "fr", sanitizeDictationLanguage("FR_fr"))
	assert.Equal(t, "yo", sanitizeDictationLanguage("yo"))
	assert.Empty(t, sanitizeDictationLanguage(""))
	assert.Empty(t, sanitizeDictationLanguage("english"))
	assert.Empty(t, sanitizeDictationLanguage("e1!"))
	assert.Empty(t, sanitizeDictationLanguage("en<script>"))
}
