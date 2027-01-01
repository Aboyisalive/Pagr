// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Phase 1C voice capture (docs/VOICE.md). Stored voice notes keep
// the reviewed transcript plus the original audio, capped and
// sniffed. Transcription itself now also has a cloud path
// (dictation.go, slice B): the user's chosen mode may forward
// audio to their own provider (never stored) or to their browser
// maker; on-device transcription never sends audio anywhere.
// Everything here is gated by PAGR_FEATURE_VOICE_ENABLED except
// playback of existing audio.

const (
	maxVoiceAudioBytes   = 15 << 20 // 15 MiB
	maxVoiceDurationMs   = 600_000  // 10 minutes
	maxVoiceTranscriptCh = 100_000
)

// voiceAudioExt maps an accepted audio mime type to its file
// extension. The mime must also match the magic bytes
// (sniffVoiceAudio): a renamed file is rejected, like documents.
var voiceAudioExt = map[string]string{
	"audio/webm":  ".webm",
	"audio/ogg":   ".ogg",
	"audio/mp4":   ".m4a",
	"audio/x-m4a": ".m4a",
	"audio/mpeg":  ".mp3",
	"audio/wav":   ".wav",
	"audio/x-wav": ".wav",
}

// sniffVoiceAudio reports whether data's magic bytes agree with the
// claimed mime type. Containers: WebM/Matroska EBML, Ogg, ISO-BMFF
// ftyp (mp4/m4a), MP3 ID3 or frame sync, RIFF/WAVE.
func sniffVoiceAudio(mimeType string, data []byte) bool {
	switch mimeType {
	case "audio/webm":
		return len(data) >= 4 && bytes.Equal(data[:4], []byte{0x1a, 0x45, 0xdf, 0xa3})
	case "audio/ogg":
		return len(data) >= 4 && string(data[:4]) == "OggS"
	case "audio/mp4", "audio/x-m4a":
		return len(data) >= 8 && string(data[4:8]) == "ftyp"
	case "audio/mpeg":
		if len(data) >= 3 && string(data[:3]) == "ID3" {
			return true
		}
		return len(data) >= 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0
	case "audio/wav", "audio/x-wav":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE"
	}
	return false
}

// normalizeVoiceMime strips parameters (audio/webm;codecs=opus) and
// lower-cases. "" means not an accepted voice mime type.
func normalizeVoiceMime(raw string) string {
	base, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		base = strings.ToLower(strings.TrimSpace(strings.Split(raw, ";")[0]))
	}
	if _, ok := voiceAudioExt[base]; !ok {
		return ""
	}
	return base
}

// validateVoiceCapture checks one capture's audio + duration +
// transcript against the Phase 1C caps. Pure, so the table test can
// cover every rejection. transcriptRequired is true for sources
// (citable text is the point) and false for notes.
func validateVoiceCapture(mimeType string, data []byte, durationMs int, transcript string, transcriptRequired bool) string {
	if mimeType == "" {
		return "audio must be webm, ogg, mp4/m4a, mp3 or wav"
	}
	if len(data) == 0 {
		return "audio file is empty"
	}
	if len(data) > maxVoiceAudioBytes {
		return "audio exceeds the 15 MiB limit"
	}
	if !sniffVoiceAudio(mimeType, data) {
		return "file does not look like " + mimeType + " audio"
	}
	if durationMs <= 0 || durationMs > maxVoiceDurationMs {
		return "duration_ms must be between 1 and 600000 (10 minutes)"
	}
	if transcriptRequired && strings.TrimSpace(transcript) == "" {
		return "voice sources need a transcript"
	}
	if utf8.RuneCountInString(transcript) > maxVoiceTranscriptCh {
		return "transcript exceeds 100000 characters"
	}
	return ""
}

// parseVoiceMultipart reads the shared voice form (file, title, text,
// duration_ms) with the body capped before parsing. It writes the
// 400 itself and reports ok=false.
func parseVoiceMultipart(w http.ResponseWriter, r *http.Request) (data []byte, mimeType, title, transcript string, durationMs int, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceAudioBytes+(2<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		WriteBadRequest(w, r, "expected multipart form data within size limits")
		return nil, "", "", "", 0, false
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		WriteBadRequest(w, r, "voice capture needs an audio file upload")
		return nil, "", "", "", 0, false
	}
	defer func() { _ = file.Close() }()
	data, err = io.ReadAll(io.LimitReader(file, maxVoiceAudioBytes+1))
	if err != nil {
		WriteBadRequest(w, r, "could not read the audio upload")
		return nil, "", "", "", 0, false
	}
	mimeType = normalizeVoiceMime(header.Header.Get("Content-Type"))
	title = strings.TrimSpace(r.FormValue("title"))
	transcript = r.FormValue("text")
	durationMs, err = strconv.Atoi(strings.TrimSpace(r.FormValue("duration_ms")))
	if err != nil {
		WriteBadRequest(w, r, "duration_ms must be a whole number of milliseconds")
		return nil, "", "", "", 0, false
	}
	return data, mimeType, title, transcript, durationMs, true
}

// requireVoiceEnabled answers 403 while the flag is off. Checked
// after authentication and notebook authorization so a stranger
// still gets the usual 404 and learns nothing about the flag.
func (s *Server) requireVoiceEnabled(w http.ResponseWriter, r *http.Request) bool {
	if s.voiceEnabled {
		return true
	}
	WriteForbidden(w, r, "voice capture is not enabled on this Pagr")
	return false
}

// transcriptToDoc builds a plain-paragraph TipTap document from a
// transcript. Transcripts are data, never markdown: no formatting
// is interpreted.
func transcriptToDoc(transcript string) map[string]any {
	paragraphs := []any{}
	for _, block := range strings.Split(transcript, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		paragraphs = append(paragraphs, map[string]any{
			"type":    "paragraph",
			"content": []any{map[string]any{"type": "text", "text": block}},
		})
	}
	if len(paragraphs) == 0 {
		paragraphs = append(paragraphs, map[string]any{"type": "paragraph"})
	}
	return map[string]any{"type": "doc", "content": paragraphs}
}

// CreateVoiceNote implements POST /api/v1/notebooks/{id}/voice-notes:
// the transcript becomes the note text, the audio stays attached.
// The blob is stored before the row (like source creation) and
// deleted again if the insert fails, so neither orphans.
func (s *Server) CreateVoiceNote(w http.ResponseWriter, r *http.Request, id NotebookID, _ CreateVoiceNoteParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionEditNotes); !ok {
		return
	}
	if !s.requireVoiceEnabled(w, r) {
		return
	}
	if s.blobs == nil || s.queries == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "voice capture is not configured"})
		return
	}
	data, mimeType, title, transcript, durationMs, ok := parseVoiceMultipart(w, r)
	if !ok {
		return
	}
	if detail := validateVoiceCapture(mimeType, data, durationMs, transcript, false); detail != "" {
		WriteBadRequest(w, r, detail)
		return
	}
	if utf8.RuneCountInString(title) > maxNoteTitleChars {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return
	}
	if title == "" {
		title = "Voice note " + time.Now().UTC().Format("2006-01-02 15:04")
	}
	raw, err := json.Marshal(transcriptToDoc(transcript))
	if err != nil || len(raw) > maxNoteContentBytes {
		WriteBadRequest(w, r, "transcript is too large to store as a note")
		return
	}
	randomID, err := randomUUIDString()
	if err != nil {
		s.internalError(w, r, "generate voice note audio key", err)
		return
	}
	blobKey := fmt.Sprintf("notes/%s/audio%s", randomID, voiceAudioExt[mimeType])
	if _, err := s.blobs.Put(r.Context(), blobKey, bytes.NewReader(data)); err != nil {
		s.internalError(w, r, "store voice note audio", err)
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	row, err := s.queries.CreateNote(r.Context(), db.CreateNoteParams{
		NotebookID:      notebookID,
		AuthorID:        user.ID,
		Title:           title,
		Content:         raw,
		PlainText:       transcript,
		AudioBlobKey:    pgtype.Text{String: blobKey, Valid: true},
		AudioMimeType:   pgtype.Text{String: mimeType, Valid: true},
		AudioDurationMs: pgtype.Int4{Int32: int32(durationMs), Valid: true},
		AudioSizeBytes:  pgtype.Int8{Int64: int64(len(data)), Valid: true},
	})
	if err != nil {
		_ = s.blobs.Delete(r.Context(), blobKey)
		s.internalError(w, r, "create voice note", err)
		return
	}
	logNoteEvent(r, s, user.ID, notebookID, "note_created", map[string]any{
		"note_id": row.ID.String(), "voice": true,
	})
	note, err := toAPINote(row)
	if err != nil {
		s.internalError(w, r, "encode note", err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

// GetNoteAudio implements GET /api/v1/notes/{id}/audio: the attached
// recording, view role, with its stored mime type. Not flag-gated:
// turning capture off must not strand existing recordings.
func (s *Server) GetNoteAudio(w http.ResponseWriter, r *http.Request, id openapi_types.UUID) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadNote(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	if !row.AudioBlobKey.Valid || row.AudioBlobKey.String == "" || s.blobs == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusConflict,
			Detail: "this note has no attached audio"})
		return
	}
	rc, err := s.blobs.Get(r.Context(), row.AudioBlobKey.String)
	if err != nil {
		s.internalError(w, r, "read note audio", err)
		return
	}
	defer func() { _ = rc.Close() }()
	contentType := row.AudioMimeType.String
	if normalizeVoiceMime(contentType) == "" {
		contentType = "application/octet-stream"
	}
	name := "voice-note" + voiceAudioExt[contentType]
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("inline", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}
