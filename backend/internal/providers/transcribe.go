// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// ErrNoDictationConnection means the user has no active connection
// that can transcribe audio (HTTP layer maps it to 422).
var ErrNoDictationConnection = errors.New("providers: no dictation-capable connection")

// dictationTranscribeTimeout bounds one upstream transcription call.
// A 10-minute recording can take a while to transcribe upstream, but
// the call must still end.
const dictationTranscribeTimeout = 90 * time.Second

// DictationTargetFor maps a connection's kind/adapter/base URL to the
// (provider label, transcription model) it would use for cloud
// dictation, or ok=false when the connection cannot transcribe.
//
// Only OpenAI-compatible surfaces expose an /audio/transcriptions
// endpoint: OpenRouter, OpenAI, Groq, and any other openai_chat or
// openai_responses endpoint (treated as a custom endpoint using
// whisper-1). The Anthropic adapter, Meta/ChatGPT-plan/local kinds,
// and the known chat-only hosts (Meta, Google, NVIDIA, DeepSeek,
// Anthropic) are never dictation-capable. Host comparison is exact
// (via net/url), so a lookalike host cannot borrow another
// provider's model.
func DictationTargetFor(kind, adapter, baseURL string) (label, model string, ok bool) {
	kind = strings.TrimSpace(kind)
	adapter = strings.TrimSpace(adapter)
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
		host = strings.ToLower(parsed.Hostname())
	}

	// Incapable by adapter or kind, whatever the host claims.
	if adapter == string(KindAnthropic) {
		return "", "", false
	}
	switch kind {
	case string(ConnectionMeta), string(ConnectionChatGPTPlan), string(ConnectionLocal):
		return "", "", false
	}
	switch host {
	case "api.meta.ai", "generativelanguage.googleapis.com",
		"integrate.api.nvidia.com", "api.deepseek.com", "api.anthropic.com":
		return "", "", false
	}

	if kind == string(ConnectionOpenRouter) || host == "openrouter.ai" {
		return "OpenRouter", "openai/whisper-large-v3", true
	}
	if host == "api.openai.com" {
		return "OpenAI", "gpt-transcribe", true
	}
	if host == "api.groq.com" {
		return "Groq", "whisper-large-v3", true
	}
	if adapter == string(KindOpenAIChat) || adapter == string(KindOpenAIResponses) {
		return "Custom endpoint", "whisper-1", true
	}
	return "", "", false
}

// TranscribeInput is one dictation upload. Audio is forwarded to the
// user's provider and never stored by Pagr.
type TranscribeInput struct {
	Audio    []byte
	MimeType string
	Filename string
	Language string
}

// TranscribeResult is the upstream transcript plus attribution.
type TranscribeResult struct {
	Text          string
	ProviderLabel string
	Model         string
	ConnectionID  pgtype.UUID
}

func dictationAudioFilename(mimeType, filename string) string {
	if cleaned := strings.TrimSpace(filename); cleaned != "" {
		// The filename comes from the client upload; keep it a
		// plain quoted token for the upstream part header.
		cleaned = strings.Map(func(r rune) rune {
			if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, cleaned)
		if cleaned != "" {
			return cleaned
		}
	}
	switch mimeType {
	case "audio/webm":
		return "dictation.webm"
	case "audio/ogg":
		return "dictation.ogg"
	case "audio/mp4", "audio/x-m4a":
		return "dictation.m4a"
	case "audio/mpeg":
		return "dictation.mp3"
	case "audio/wav", "audio/x-wav":
		return "dictation.wav"
	default:
		return "dictation.webm"
	}
}

// orderActiveDictationRows mirrors orderActiveConnections (httpapi)
// on raw rows: active only is applied by the caller, most recently
// used first (never-used last), then most recently created first.
func orderActiveDictationRows(rows []db.ProviderConnection) []db.ProviderConnection {
	ordered := make([]db.ProviderConnection, 0, len(rows))
	for _, row := range rows {
		if row.Status == "active" {
			ordered = append(ordered, row)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.LastUsedAt.Valid != b.LastUsedAt.Valid {
			return a.LastUsedAt.Valid
		}
		if a.LastUsedAt.Valid && b.LastUsedAt.Valid && !a.LastUsedAt.Time.Equal(b.LastUsedAt.Time) {
			return a.LastUsedAt.Time.After(b.LastUsedAt.Time)
		}
		if !a.CreatedAt.Time.Equal(b.CreatedAt.Time) {
			return a.CreatedAt.Time.After(b.CreatedAt.Time)
		}
		return a.ID.String() < b.ID.String()
	})
	return ordered
}

// TranscribeAudio transcribes one recording with the user's own
// connected provider. An invalid connectionID auto-picks the best
// active dictation-capable connection (most recently used first,
// then newest); an explicit id must be owned (foreign ids are
// ErrConnectionNotFound) and capable. The decrypted credential is
// used only for the Authorization header: it is never logged,
// returned, or recorded. The audio is forwarded once and never
// stored by Pagr, and no transcript is written to event payloads.
func (s *ConnectionService) TranscribeAudio(ctx context.Context, userID, connectionID pgtype.UUID, in TranscribeInput) (TranscribeResult, error) {
	if err := s.requireConfigured(); err != nil {
		return TranscribeResult{}, err
	}
	if !userID.Valid {
		return TranscribeResult{}, ErrConnectionNotFound
	}

	var row db.ProviderConnection
	if connectionID.Valid {
		owned, err := s.ownedRow(ctx, userID, connectionID)
		if err != nil {
			return TranscribeResult{}, err
		}
		row = owned
		if row.Status == "disabled" {
			return TranscribeResult{}, &ProviderError{
				Code:    ErrUnsupportedRequest,
				Message: "connection is disabled",
			}
		}
	} else {
		rows, err := s.q.ListProviderConnectionsByUser(ctx, userID)
		if err != nil {
			return TranscribeResult{}, fmt.Errorf("providers: list connections: %w", err)
		}
		found := false
		for _, candidate := range orderActiveDictationRows(rows) {
			if _, _, ok := DictationTargetFor(candidate.Kind, candidate.Adapter, textValue(candidate.BaseUrl)); ok {
				row = candidate
				found = true
				break
			}
		}
		if !found {
			return TranscribeResult{}, ErrNoDictationConnection
		}
	}

	baseURL := textValue(row.BaseUrl)
	label, model, capable := DictationTargetFor(row.Kind, row.Adapter, baseURL)
	if !capable {
		return TranscribeResult{}, &ProviderError{
			Code:    ErrUnsupportedRequest,
			Message: "this connection cannot transcribe audio",
		}
	}
	if strings.TrimSpace(baseURL) == "" && ConnectionKind(row.Kind) == ConnectionOpenRouter {
		baseURL = OpenRouterBaseURL
	}

	plain, err := s.cipher.DecryptString(row.KeyID, row.CredentialEnc, row.Nonce)
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: decrypt credential: %w", err)
	}

	mimeType := strings.TrimSpace(in.MimeType)
	if mimeType == "" {
		mimeType = "audio/webm"
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("model", model); err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
	}
	if err := writer.WriteField("response_format", "json"); err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
	}
	if language := strings.TrimSpace(in.Language); language != "" {
		if err := writer.WriteField("language", language); err != nil {
			return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
		}
	}
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", fmt.Sprintf(
		`form-data; name="file"; filename="%s"`, dictationAudioFilename(mimeType, in.Filename)))
	partHeader.Set("Content-Type", mimeType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
	}
	if _, err := part.Write(in.Audio); err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
	}
	if err := writer.Close(); err != nil {
		return TranscribeResult{}, fmt.Errorf("providers: build transcription request: %w", err)
	}

	callCtx, cancel := context.WithTimeout(ctx, dictationTranscribeTimeout)
	defer cancel()
	endpoint := strings.TrimSuffix(strings.TrimSpace(baseURL), "/") + "/audio/transcriptions"
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, &body)
	if err != nil {
		return TranscribeResult{}, &ProviderError{
			Code:    ErrUpstreamError,
			Message: "cannot build provider request",
			Err:     err,
		}
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if plain != "" {
		req.Header.Set("Authorization", "Bearer "+plain)
	}
	if label == "OpenRouter" {
		req.Header.Set("X-Title", "Pagr")
	}
	req.Header.Set("Accept", "application/json")

	client := s.transcribeHTTPClient
	if client == nil {
		client = SafeHTTPClient(s.guard)
	}
	resp, err := client.Do(req)
	if err != nil {
		providerErr := transportError(err, plain)
		s.recordCall(userID, row.ID, row.Adapter, model, "transcribe", "error", string(providerErr.Code), Usage{})
		return TranscribeResult{}, providerErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		raw, _ := readLimited(resp.Body, maxErrorBodyBytes)
		scrubbed := scrubString(string(raw), plain)
		providerErr := MapHTTPError(resp.StatusCode, resp.Header.Get("Retry-After"), scrubbed)
		s.recordCall(userID, row.ID, row.Adapter, model, "transcribe", "error", string(providerErr.Code), Usage{})
		return TranscribeResult{}, providerErr
	}

	var decoded struct {
		Text string `json:"text"`
	}
	if err := decodeJSONBody(resp, &decoded, plain); err != nil {
		s.recordCall(userID, row.ID, row.Adapter, model, "transcribe", "error", string(CodeOf(err)), Usage{})
		return TranscribeResult{}, err
	}
	s.recordCall(userID, row.ID, row.Adapter, model, "transcribe", "ok", "", Usage{})
	if _, err := s.q.TouchProviderConnection(ctx, row.ID); err != nil && s.logger != nil {
		s.logger.WarnContext(ctx, "touch connection failed", "connection_id", row.ID.String())
	}
	return TranscribeResult{
		Text:          decoded.Text,
		ProviderLabel: label,
		Model:         model,
		ConnectionID:  row.ID,
	}, nil
}
