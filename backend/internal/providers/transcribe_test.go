// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

func TestDictationTargetForMapping(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		adapter   string
		baseURL   string
		wantLabel string
		wantModel string
		wantOK    bool
	}{
		{"openrouter kind", "openrouter", "openai_chat", "https://public.example/v1", "OpenRouter", "openai/whisper-large-v3", true},
		{"openrouter host", "api_key", "openai_chat", "https://openrouter.ai/api/v1", "OpenRouter", "openai/whisper-large-v3", true},
		{"openai host", "api_key", "openai_chat", "https://api.openai.com/v1", "OpenAI", "gpt-transcribe", true},
		{"groq host", "api_key", "openai_chat", "https://api.groq.com/openai/v1", "Groq", "whisper-large-v3", true},
		{"custom chat", "api_key", "openai_chat", "https://public.example/v1", "Custom endpoint", "whisper-1", true},
		{"custom responses", "api_key", "openai_responses", "https://public.example/v1", "Custom endpoint", "whisper-1", true},
		{"anthropic adapter", "api_key", "anthropic", "https://public.example/v1", "", "", false},
		{"anthropic host", "api_key", "openai_chat", "https://api.anthropic.com/v1", "", "", false},
		{"meta kind", "meta", "openai_chat", "https://api.openai.com/v1", "", "", false},
		{"meta host", "api_key", "openai_chat", "https://api.meta.ai/v1", "", "", false},
		{"chatgpt plan kind", "chatgpt_plan", "openai_responses", "https://api.openai.com/v1", "", "", false},
		{"local kind", "local_endpoint", "openai_chat", "https://public.example/v1", "", "", false},
		{"google host", "api_key", "openai_chat", "https://generativelanguage.googleapis.com/v1beta/openai", "", "", false},
		{"nvidia host", "api_key", "openai_chat", "https://integrate.api.nvidia.com/v1", "", "", false},
		{"deepseek host", "api_key", "openai_chat", "https://api.deepseek.com", "", "", false},
		{"unknown adapter", "api_key", "bogus", "https://public.example/v1", "", "", false},
		{"lookalike host is custom not openai", "api_key", "openai_chat", "https://api.openai.com.evil.example/v1", "Custom endpoint", "whisper-1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			label, model, ok := DictationTargetFor(tc.kind, tc.adapter, tc.baseURL)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantLabel, label)
			assert.Equal(t, tc.wantModel, model)
		})
	}
}

type transcribeCapture struct {
	mu           sync.Mutex
	auth         string
	xTitle       string
	contentType  string
	model        string
	language     string
	hasLanguage  bool
	responseFmt  string
	filename     string
	fileCT       string
	fileBody     string
	path         string
	status       int
	responseBody string
}

func newTranscribeServer(cap *transcribeCapture) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.mu.Lock()
		cap.auth = r.Header.Get("Authorization")
		cap.xTitle = r.Header.Get("X-Title")
		cap.contentType = r.Header.Get("Content-Type")
		cap.path = r.URL.Path
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			cap.mu.Unlock()
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		cap.model = r.FormValue("model")
		cap.responseFmt = r.FormValue("response_format")
		if _, present := r.Form["language"]; present {
			cap.hasLanguage = true
			cap.language = r.FormValue("language")
		}
		file, header, err := r.FormFile("file")
		if err == nil {
			defer func() { _ = file.Close() }()
			raw, _ := io.ReadAll(file)
			cap.filename = header.Filename
			cap.fileCT = header.Header.Get("Content-Type")
			cap.fileBody = string(raw)
		}
		status := cap.status
		if status == 0 {
			status = http.StatusOK
		}
		body := cap.responseBody
		cap.mu.Unlock()
		if body == "" {
			body = `{"text":"hello dictation"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

func newTranscribeTestService(t *testing.T, client *http.Client) (*ConnectionService, *fakeConnectionQuerier, *Keyring) {
	t.Helper()
	ring, err := NewSingleKeyCipher(testMasterKey())
	require.NoError(t, err)
	fake := newFakeConnectionQuerier()
	svc := NewConnectionService(fake, ring, ConnectionOptions{TranscribeHTTPClient: client})
	return svc, fake, ring
}

type transcribeRowOpts struct {
	id        byte
	user      pgtype.UUID
	kind      string
	adapter   string
	baseURL   string
	key       string
	status    string
	createdAt time.Time
	lastUsed  *time.Time
}

func insertTranscribeRow(t *testing.T, svc *ConnectionService, fake *fakeConnectionQuerier, ring *Keyring, opts transcribeRowOpts) db.ProviderConnection {
	t.Helper()
	enc, nonce, keyID, err := ring.EncryptString(opts.key)
	require.NoError(t, err)
	status := opts.status
	if status == "" {
		status = "active"
	}
	row := db.ProviderConnection{
		ID:            testUUID(opts.id),
		UserID:        opts.user,
		Kind:          opts.kind,
		Adapter:       opts.adapter,
		BaseUrl:       pgtype.Text{String: opts.baseURL, Valid: opts.baseURL != ""},
		CredentialEnc: enc,
		Nonce:         nonce,
		KeyID:         keyID,
		Label:         "test",
		Status:        status,
		CreatedAt:     pgtype.Timestamptz{Time: opts.createdAt, Valid: true},
		UpdatedAt:     pgtype.Timestamptz{Time: opts.createdAt, Valid: true},
	}
	if opts.lastUsed != nil {
		row.LastUsedAt = pgtype.Timestamptz{Time: *opts.lastUsed, Valid: true}
	}
	fake.mu.Lock()
	fake.rows[row.ID.String()] = row
	fake.mu.Unlock()
	return row
}

func TestTranscribeAudioMultipartAndAuth(t *testing.T) {
	cap := &transcribeCapture{}
	server := newTranscribeServer(cap)
	defer server.Close()
	svc, fake, ring := newTranscribeTestService(t, server.Client())
	user := testUUID(31)
	row := insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 71, user: user, kind: "api_key", adapter: "openai_chat",
		baseURL: server.URL + "/v1", key: "sk-test-secret-9999",
		createdAt: time.Now().Add(-time.Hour),
	})

	result, err := svc.TranscribeAudio(context.Background(), user, pgtype.UUID{}, TranscribeInput{
		Audio:    []byte("fake-webm-bytes"),
		MimeType: "audio/webm",
		Language: "en",
	})
	require.NoError(t, err)
	assert.Equal(t, "hello dictation", result.Text)
	assert.Equal(t, "Custom endpoint", result.ProviderLabel)
	assert.Equal(t, "whisper-1", result.Model)
	assert.Equal(t, row.ID, result.ConnectionID)

	cap.mu.Lock()
	defer cap.mu.Unlock()
	assert.Equal(t, "/v1/audio/transcriptions", cap.path)
	assert.Equal(t, "Bearer sk-test-secret-9999", cap.auth)
	assert.Equal(t, "", cap.xTitle)
	assert.Equal(t, "whisper-1", cap.model)
	assert.Equal(t, "json", cap.responseFmt)
	assert.True(t, cap.hasLanguage)
	assert.Equal(t, "en", cap.language)
	assert.Equal(t, "dictation.webm", cap.filename)
	assert.Equal(t, "audio/webm", cap.fileCT)
	assert.Equal(t, "fake-webm-bytes", cap.fileBody)
	assert.True(t, strings.HasPrefix(cap.contentType, "multipart/form-data;"))

	// last_used_at touched, and the usage event carries no secrets,
	// transcript or audio.
	fake.mu.Lock()
	updated := fake.rows[row.ID.String()]
	fake.mu.Unlock()
	assert.True(t, updated.LastUsedAt.Valid)
	payloads := fake.eventPayloads("provider_call")
	require.Len(t, payloads, 1)
	assert.Contains(t, payloads[0], `"operation":"transcribe"`)
	assert.Contains(t, payloads[0], `"status":"ok"`)
	assert.Contains(t, payloads[0], `"model":"whisper-1"`)
	assert.NotContains(t, payloads[0], "sk-test-secret-9999")
	assert.NotContains(t, payloads[0], "hello dictation")
	assert.NotContains(t, payloads[0], "fake-webm-bytes")
}

func TestTranscribeAudioOmitsEmptyLanguageAndSendsOpenRouterTitle(t *testing.T) {
	cap := &transcribeCapture{}
	server := newTranscribeServer(cap)
	defer server.Close()
	svc, fake, ring := newTranscribeTestService(t, server.Client())
	user := testUUID(32)
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 72, user: user, kind: "openrouter", adapter: "openai_chat",
		baseURL: server.URL + "/api/v1", key: "or-key-5555",
		createdAt: time.Now(),
	})

	result, err := svc.TranscribeAudio(context.Background(), user, pgtype.UUID{}, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/ogg", Filename: "note.ogg",
	})
	require.NoError(t, err)
	assert.Equal(t, "OpenRouter", result.ProviderLabel)
	assert.Equal(t, "openai/whisper-large-v3", result.Model)

	cap.mu.Lock()
	defer cap.mu.Unlock()
	assert.Equal(t, "Pagr", cap.xTitle)
	assert.Equal(t, "openai/whisper-large-v3", cap.model)
	assert.False(t, cap.hasLanguage, "empty language must not be sent")
	assert.Equal(t, "note.ogg", cap.filename)
	assert.Equal(t, "/api/v1/audio/transcriptions", cap.path)
}

func TestTranscribeAudioAutoPickPrefersRecentCapable(t *testing.T) {
	cap := &transcribeCapture{}
	server := newTranscribeServer(cap)
	defer server.Close()
	svc, fake, ring := newTranscribeTestService(t, server.Client())
	user := testUUID(33)
	now := time.Now()
	recent := now.Add(-time.Minute)
	older := now.Add(-time.Hour)
	// Incapable but most recently used: must be skipped.
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 73, user: user, kind: "api_key", adapter: "anthropic",
		baseURL: server.URL, key: "anthropic-key-1111", createdAt: now, lastUsed: &recent,
	})
	// Capable but disabled and most recent: must be skipped.
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 74, user: user, kind: "api_key", adapter: "openai_chat",
		baseURL: server.URL, key: "disabled-key-2222", status: "disabled",
		createdAt: now, lastUsed: &recent,
	})
	// Capable, used an hour ago: beats the never-used capable row.
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 75, user: user, kind: "api_key", adapter: "openai_chat",
		baseURL: server.URL, key: "recent-key-3333", createdAt: now, lastUsed: &older,
	})
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 76, user: user, kind: "api_key", adapter: "openai_chat",
		baseURL: server.URL, key: "never-key-4444", createdAt: now,
	})

	result, err := svc.TranscribeAudio(context.Background(), user, pgtype.UUID{}, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	require.NoError(t, err)
	assert.Equal(t, testUUID(75), result.ConnectionID)
	cap.mu.Lock()
	assert.Equal(t, "Bearer recent-key-3333", cap.auth)
	cap.mu.Unlock()
}

func TestTranscribeAudioNoCapableConnection(t *testing.T) {
	svc, fake, ring := newTranscribeTestService(t, http.DefaultClient)
	user := testUUID(34)
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 77, user: user, kind: "api_key", adapter: "anthropic",
		baseURL: "https://api.anthropic.com/v1", key: "k-1111", createdAt: time.Now(),
	})
	insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 78, user: user, kind: "meta", adapter: "openai_chat",
		baseURL: MetaBaseURL, key: "k-2222", createdAt: time.Now(),
	})

	_, err := svc.TranscribeAudio(context.Background(), user, pgtype.UUID{}, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	assert.True(t, errors.Is(err, ErrNoDictationConnection))
}

func TestTranscribeAudioExplicitForeignAndIncapable(t *testing.T) {
	svc, fake, ring := newTranscribeTestService(t, http.DefaultClient)
	owner, other := testUUID(35), testUUID(36)
	foreign := insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 79, user: other, kind: "api_key", adapter: "openai_chat",
		baseURL: "https://public.example/v1", key: "k-1111", createdAt: time.Now(),
	})
	_, err := svc.TranscribeAudio(context.Background(), owner, foreign.ID, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	assert.True(t, errors.Is(err, ErrConnectionNotFound), "foreign id must look missing: %v", err)

	incapable := insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 80, user: owner, kind: "api_key", adapter: "anthropic",
		baseURL: "https://public.example/v1", key: "k-2222", createdAt: time.Now(),
	})
	_, err = svc.TranscribeAudio(context.Background(), owner, incapable.ID, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	assert.Equal(t, ErrUnsupportedRequest, CodeOf(err))

	disabled := insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 81, user: owner, kind: "api_key", adapter: "openai_chat",
		baseURL: "https://public.example/v1", key: "k-3333", status: "disabled", createdAt: time.Now(),
	})
	_, err = svc.TranscribeAudio(context.Background(), owner, disabled.ID, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	assert.Equal(t, ErrUnsupportedRequest, CodeOf(err))
}

func TestTranscribeAudioUpstream401ScrubsKey(t *testing.T) {
	const key = "sk-leaky-secret-4242"
	cap := &transcribeCapture{
		status:       http.StatusUnauthorized,
		responseBody: `{"error":{"message":"bad key ` + key + ` rejected"}}`,
	}
	server := newTranscribeServer(cap)
	defer server.Close()
	svc, fake, ring := newTranscribeTestService(t, server.Client())
	user := testUUID(37)
	row := insertTranscribeRow(t, svc, fake, ring, transcribeRowOpts{
		id: 82, user: user, kind: "api_key", adapter: "openai_chat",
		baseURL: server.URL, key: key, createdAt: time.Now(),
	})

	_, err := svc.TranscribeAudio(context.Background(), user, row.ID, TranscribeInput{
		Audio: []byte("bytes"), MimeType: "audio/webm",
	})
	require.Error(t, err)
	assert.Equal(t, ErrAuthFailed, CodeOf(err))
	assert.NotContains(t, err.Error(), key)

	payloads := fake.eventPayloads("provider_call")
	require.Len(t, payloads, 1)
	assert.Contains(t, payloads[0], `"operation":"transcribe"`)
	assert.Contains(t, payloads[0], `"status":"error"`)
	assert.Contains(t, payloads[0], `"error_code":"auth_failed"`)
	assert.NotContains(t, payloads[0], key)
}
