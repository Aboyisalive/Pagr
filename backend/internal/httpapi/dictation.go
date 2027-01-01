// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Cloud dictation (slice B): audio is forwarded to the user's OWN
// connected provider (OpenRouter/OpenAI/Groq/custom endpoint) using
// their encrypted credential server-side. Pagr never pays, never
// stores the audio, and never logs it or the credential. Gated by
// PAGR_FEATURE_VOICE_ENABLED like the rest of voice capture.

var dictationLanguageRe = regexp.MustCompile(`^[a-z]{2,3}$`)

// sanitizeDictationLanguage keeps only a 2-3 letter primary language
// subtag ("en", "fr"); anything else is dropped (the provider then
// auto-detects) rather than forwarded raw.
func sanitizeDictationLanguage(raw string) string {
	primary := strings.ToLower(strings.TrimSpace(raw))
	if i := strings.IndexAny(primary, "-_"); i >= 0 {
		primary = primary[:i]
	}
	if !dictationLanguageRe.MatchString(primary) {
		return ""
	}
	return primary
}

type dictationUpload struct {
	data         []byte
	mimeType     string
	filename     string
	durationMs   int
	language     string
	connectionID pgtype.UUID
}

// parseDictationMultipart reads the dictation form (file, duration_ms,
// optional language, optional connection_id) with the body capped
// before parsing. It writes the 400 itself and reports ok=false.
// Unlike parseVoiceMultipart it reads no title/transcript: dictation
// audio is never stored, so there is nothing to attach it to.
func parseDictationMultipart(w http.ResponseWriter, r *http.Request) (dictationUpload, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceAudioBytes+(2<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		WriteBadRequest(w, r, "expected multipart form data within size limits")
		return dictationUpload{}, false
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		WriteBadRequest(w, r, "dictation needs an audio file upload")
		return dictationUpload{}, false
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxVoiceAudioBytes+1))
	if err != nil {
		WriteBadRequest(w, r, "could not read the audio upload")
		return dictationUpload{}, false
	}
	durationMs, err := strconv.Atoi(strings.TrimSpace(r.FormValue("duration_ms")))
	if err != nil {
		WriteBadRequest(w, r, "duration_ms must be a whole number of milliseconds")
		return dictationUpload{}, false
	}
	upload := dictationUpload{
		data:       data,
		mimeType:   normalizeVoiceMime(header.Header.Get("Content-Type")),
		filename:   header.Filename,
		durationMs: durationMs,
		language:   sanitizeDictationLanguage(r.FormValue("language")),
	}
	if raw := strings.TrimSpace(r.FormValue("connection_id")); raw != "" {
		var parsed openapi_types.UUID
		if err := parsed.UnmarshalText([]byte(raw)); err != nil {
			WriteBadRequest(w, r, "connection_id must be a UUID")
			return dictationUpload{}, false
		}
		upload.connectionID = pgtype.UUID{Bytes: parsed, Valid: true}
	}
	return upload, true
}

// TranscribeDictation implements POST /api/v1/dictation/transcribe.
// The audio is forwarded to the user's own provider and discarded;
// only the transcript text comes back.
func (s *Server) TranscribeDictation(w http.ResponseWriter, r *http.Request, _ TranscribeDictationParams) {
	// Auth via requireUser; the userResolver seam (tests only, nil
	// in production) mirrors requireOAuthUser so handler tests can
	// stub the session without a database.
	var user db.User
	var ok bool
	if s.userResolver != nil {
		user, _, ok = s.userResolver(w, r)
	} else {
		user, _, ok = s.requireUser(w, r)
	}
	if !ok {
		return
	}
	if !s.requireVoiceEnabled(w, r) {
		return
	}
	if s.connSvc == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "provider connections are not configured",
		})
		return
	}
	upload, ok := parseDictationMultipart(w, r)
	if !ok {
		return
	}
	// Same caps and checks as voice capture: mime allowlist + magic
	// sniff, 15 MiB, duration 1..600000. No transcript is involved.
	if detail := validateVoiceCapture(upload.mimeType, upload.data, upload.durationMs, "", false); detail != "" {
		WriteBadRequest(w, r, detail)
		return
	}
	result, err := s.connSvc.TranscribeAudio(r.Context(), user.ID, upload.connectionID, providers.TranscribeInput{
		Audio:    upload.data,
		MimeType: upload.mimeType,
		Filename: upload.filename,
		Language: upload.language,
	})
	if err != nil {
		if errors.Is(err, providers.ErrNoDictationConnection) {
			WriteProblem(w, r, ProblemDetails{
				Status: http.StatusUnprocessableEntity,
				Title:  "Unprocessable Entity",
				Detail: "No dictation-capable connection is connected. Connect OpenRouter, OpenAI or Groq (or a custom endpoint with a transcription model), or choose browser or on-device dictation instead.",
			})
			return
		}
		s.writeProviderError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, DictationTranscribeResponse{
		Text:          result.Text,
		ProviderLabel: result.ProviderLabel,
		Model:         result.Model,
	})
}
