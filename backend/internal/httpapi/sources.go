// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
)

const (
	maxTextChars  = 500_000
	defaultMaxPDF = 25 << 20
)

func toAPISource(src db.Source) Source {
	out := Source{
		Id:         openapi_types.UUID(src.ID.Bytes),
		NotebookId: openapi_types.UUID(src.NotebookID.Bytes),
		Type:       SourceType(src.Type),
		Title:      src.Title,
		Status:     SourceStatus(src.Status),
		Enabled:    src.Enabled,
		PageCount:  src.PageCount,
		CharCount:  src.CharCount,
		CreatedAt:  src.CreatedAt.Time,
		UpdatedAt:  src.UpdatedAt.Time,
	}
	if src.OriginalRef.Valid {
		out.OriginalRef = &src.OriginalRef.String
	}
	if src.Error.Valid {
		out.Error = &src.Error.String
	}
	if src.Summary.Valid {
		out.Summary = &src.Summary.String
	}
	if src.SummaryModel.Valid {
		out.SummaryModel = &src.SummaryModel.String
	}
	if src.EmbeddingModel.Valid {
		out.EmbeddingModel = &src.EmbeddingModel.String
	}
	if src.AudioDurationMs.Valid {
		out.AudioDurationMs = &src.AudioDurationMs.Int32
	}
	if src.AudioMimeType.Valid {
		out.AudioMimeType = &src.AudioMimeType.String
	}
	if src.AudioSizeBytes.Valid {
		out.AudioSizeBytes = &src.AudioSizeBytes.Int64
	}
	out.KeyTopics = []string{}
	if len(src.KeyTopics) > 0 {
		_ = json.Unmarshal(src.KeyTopics, &out.KeyTopics)
	}
	return out
}

func (s *Server) requireIngest(w http.ResponseWriter, r *http.Request) bool {
	if s.queries == nil || s.blobs == nil || s.enqueuer == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "ingestion is not configured"})
		return false
	}
	return true
}

// loadSource fetches a source and authorizes action on its notebook.
// Missing source / no notebook access is 404; insufficient role is 403.
func (s *Server) loadSource(w http.ResponseWriter, r *http.Request, user db.User, id SourceID, action access.Action) (db.Source, bool) {
	src, err := s.queries.GetSource(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return db.Source{}, false
	}
	if err != nil {
		s.internalError(w, r, "load source", err)
		return db.Source{}, false
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(src.NotebookID.Bytes), action); !ok {
		return db.Source{}, false
	}
	return src, true
}

// ListSources implements GET /api/v1/notebooks/{id}/sources.
func (s *Server) ListSources(w http.ResponseWriter, r *http.Request, id NotebookID, params ListSourcesParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionView); !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListSourcesByNotebookPage(r.Context(), db.ListSourcesByNotebookPageParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true}, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list sources", err)
		return
	}
	items := make([]Source, 0, len(rows))
	for _, row := range rows {
		items = append(items, toAPISource(row))
	}
	writeJSON(w, http.StatusOK, SourceListResponse{Items: items})
}

func validSourceURL(raw string, youtube bool) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if youtube {
		host := strings.ToLower(u.Hostname())
		return host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") ||
			host == "youtu.be" || host == "youtube-nocookie.com" ||
			strings.HasSuffix(host, ".youtube-nocookie.com")
	}
	return true
}

// randomUUIDString returns a random RFC 4122 version-4 UUID string. It
// keys uploaded blobs before the source row (and its database-generated
// id) exists; nothing depends on the blob key matching the source id —
// the worker reads the key from the source row.
func randomUUIDString() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// CreateSource implements POST /api/v1/notebooks/{id}/sources (multipart).
func (s *Server) CreateSource(w http.ResponseWriter, r *http.Request, id NotebookID, _ CreateSourceParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if !s.requireIngest(w, r) {
		return
	}
	if s.pool == nil {
		// Atomic create needs to begin a transaction on the pool.
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "ingestion is not configured"})
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionAddSource); !ok {
		return
	}
	maxPDF := s.maxPDFBytes
	if maxPDF <= 0 || maxPDF > defaultMaxPDF {
		// The sidecar hard-caps uploads at 25 MiB; accepting more here
		// would only fail ingestion later.
		maxPDF = defaultMaxPDF
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPDF+(2<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		WriteBadRequest(w, r, "expected multipart form data within size limits")
		return
	}
	typ := strings.TrimSpace(r.FormValue("type"))
	title := strings.TrimSpace(r.FormValue("title"))
	if len(title) > 300 {
		WriteBadRequest(w, r, "title is too long")
		return
	}

	var blobData []byte
	var originalRef string
	// Phase 1C voice fields, set only by the voice case below.
	var voiceTranscript pgtype.Text
	var voiceDuration pgtype.Int4
	var voiceMime pgtype.Text
	var voiceSize pgtype.Int8
	switch typ {
	case "pdf", "document":
		file, header, err := r.FormFile("file")
		if err != nil {
			WriteBadRequest(w, r, typ+" sources need a file upload")
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, maxPDF+1))
		if err != nil || int64(len(data)) > maxPDF {
			WriteBadRequest(w, r, "file exceeds the size limit")
			return
		}
		if typ == "pdf" {
			if len(data) < 5 || string(data[:5]) != "%PDF-" {
				WriteBadRequest(w, r, "file is not a PDF")
				return
			}
		} else {
			ext := documentExtension(header.Filename)
			if ext == "" {
				WriteBadRequest(w, r, "unsupported document format (Word, LibreOffice, Markdown, text, HTML, EPUB and XPS files are supported)")
				return
			}
			if !validDocumentBytes(ext, data) {
				WriteBadRequest(w, r, "file does not look like a "+ext+" document")
				return
			}
			// The filename carries the format for the worker and the
			// download endpoint; the title may be user-chosen.
			originalRef = header.Filename
		}
		blobData = data
		if title == "" {
			title = header.Filename
			if len(title) > 300 {
				title = title[:300]
			}
		}
	case "text":
		text := r.FormValue("text")
		if strings.TrimSpace(text) == "" {
			WriteBadRequest(w, r, "text sources need text")
			return
		}
		if utf8.RuneCountInString(text) > maxTextChars {
			WriteBadRequest(w, r, "text exceeds 500k characters")
			return
		}
		blobData = []byte(text)
		if title == "" {
			title = "Pasted text"
		}
	case "url", "youtube":
		originalRef = strings.TrimSpace(r.FormValue("url"))
		if !validSourceURL(originalRef, typ == "youtube") {
			WriteBadRequest(w, r, "a valid http(s) URL is required")
			return
		}
	case "voice":
		// Flag first: while off, voice creates are 403 regardless
		// of payload (authorization already happened above).
		if !s.requireVoiceEnabled(w, r) {
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			WriteBadRequest(w, r, "voice sources need an audio file upload")
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, maxVoiceAudioBytes+1))
		if err != nil {
			WriteBadRequest(w, r, "could not read the audio upload")
			return
		}
		mimeType := normalizeVoiceMime(header.Header.Get("Content-Type"))
		transcript := r.FormValue("text")
		durationMs, err := strconv.Atoi(strings.TrimSpace(r.FormValue("duration_ms")))
		if err != nil {
			WriteBadRequest(w, r, "duration_ms must be a whole number of milliseconds")
			return
		}
		if detail := validateVoiceCapture(mimeType, data, durationMs, transcript, true); detail != "" {
			WriteBadRequest(w, r, detail)
			return
		}
		blobData = data
		voiceTranscript = pgtype.Text{String: transcript, Valid: true}
		voiceDuration = pgtype.Int4{Int32: int32(durationMs), Valid: true}
		voiceMime = pgtype.Text{String: mimeType, Valid: true}
		voiceSize = pgtype.Int8{Int64: int64(len(data)), Valid: true}
		if title == "" {
			title = "Voice note"
		}
	default:
		WriteBadRequest(w, r, "type must be pdf, document, url, text, youtube, or voice")
		return
	}

	// Atomic create: the blob is stored first (under a random key, so
	// it exists before the row), then the source row and its ingest job
	// are inserted in one transaction. A blob-store failure therefore
	// creates no row at all, and any later failure rolls the row back
	// and deletes the blob as compensation — never an orphaned queued
	// source with no file, or a job for a source that does not exist.
	var blobKey string
	if blobData != nil {
		randomID, err := randomUUIDString()
		if err != nil {
			s.internalError(w, r, "generate source file key", err)
			return
		}
		blobKey = fmt.Sprintf("sources/%s/original", randomID)
		if _, err := s.blobs.Put(r.Context(), blobKey, bytes.NewReader(blobData)); err != nil {
			s.internalError(w, r, "store source file", err)
			return
		}
	}
	cleanupBlob := func() {
		if blobKey != "" {
			_ = s.blobs.Delete(r.Context(), blobKey)
		}
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		cleanupBlob()
		s.internalError(w, r, "begin create source", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	blobKeyParam := pgtype.Text{}
	if blobKey != "" {
		blobKeyParam = pgtype.Text{String: blobKey, Valid: true}
	}
	src, err := s.queries.WithTx(tx).CreateSource(r.Context(), db.CreateSourceParams{
		NotebookID:      notebookID,
		Type:            typ,
		Title:           title,
		OriginalRef:     pgtype.Text{String: originalRef, Valid: originalRef != ""},
		BlobKey:         blobKeyParam,
		Status:          "queued",
		KeyTopics:       []byte("[]"),
		CreatedBy:       user.ID,
		Transcript:      voiceTranscript,
		AudioDurationMs: voiceDuration,
		AudioMimeType:   voiceMime,
		AudioSizeBytes:  voiceSize,
	})
	if err != nil {
		cleanupBlob()
		s.internalError(w, r, "create source", err)
		return
	}
	if err := s.enqueuer.EnqueueIngestTx(r.Context(), tx, src.ID); err != nil {
		cleanupBlob()
		s.internalError(w, r, "enqueue ingestion", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		cleanupBlob()
		s.internalError(w, r, "commit create source", err)
		return
	}
	payload, _ := json.Marshal(map[string]any{"source_id": src.ID.String(), "type": typ})
	_ = events.Log(r.Context(), s.queries, user.ID, notebookID, "source_added", payload)
	writeJSON(w, http.StatusAccepted, toAPISource(src))
}

// GetSource implements GET /api/v1/sources/{id}.
func (s *Server) GetSource(w http.ResponseWriter, r *http.Request, id SourceID) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, toAPISource(src))
}

// UpdateSource implements PATCH /api/v1/sources/{id} (toggle/rename).
func (s *Server) UpdateSource(w http.ResponseWriter, r *http.Request, id SourceID, _ UpdateSourceParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionAddSource)
	if !ok {
		return
	}
	var req UpdateSourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Enabled != nil {
		var err error
		src, err = s.queries.SetSourceEnabled(r.Context(), db.SetSourceEnabledParams{
			ID: src.ID, Enabled: *req.Enabled,
		})
		if err != nil {
			s.internalError(w, r, "toggle source", err)
			return
		}
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" || len(title) > 300 {
			WriteBadRequest(w, r, "title must be 1-300 characters")
			return
		}
		var err error
		src, err = s.queries.UpdateSource(r.Context(), db.UpdateSourceParams{
			ID: src.ID, Title: title, OriginalRef: src.OriginalRef, BlobKey: src.BlobKey,
			Status: src.Status, Error: src.Error, Summary: src.Summary,
			KeyTopics: src.KeyTopics, PageCount: src.PageCount,
			CharCount: src.CharCount, EmbeddingModel: src.EmbeddingModel,
		})
		if err != nil {
			s.internalError(w, r, "rename source", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, toAPISource(src))
}

// DeleteSource implements DELETE /api/v1/sources/{id}. Chunks and
// highlights cascade in Postgres; blobs are removed here.
func (s *Server) DeleteSource(w http.ResponseWriter, r *http.Request, id SourceID, _ DeleteSourceParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionAddSource)
	if !ok {
		return
	}
	if err := s.queries.DeleteSource(r.Context(), src.ID); err != nil {
		s.internalError(w, r, "delete source", err)
		return
	}
	if s.blobs != nil {
		for _, key := range []string{src.BlobKey.String, src.ExtractedBlobKey.String} {
			if key != "" {
				_ = s.blobs.Delete(r.Context(), key)
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetSourceContent implements GET /api/v1/sources/{id}/content.
func (s *Server) GetSourceContent(w http.ResponseWriter, r *http.Request, id SourceID) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	if src.Status != "ready" || !src.ExtractedBlobKey.Valid || s.blobs == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusConflict,
			Detail: "source content is not ready yet"})
		return
	}
	rc, err := s.blobs.Get(r.Context(), src.ExtractedBlobKey.String)
	if err != nil {
		s.internalError(w, r, "read extracted text", err)
		return
	}
	defer func() { _ = rc.Close() }()
	var extracted ingest.Extracted
	if err := json.NewDecoder(rc).Decode(&extracted); err != nil {
		s.internalError(w, r, "decode extracted text", err)
		return
	}
	resp := SourceContentResponse{
		SourceId:  openapi_types.UUID(src.ID.Bytes),
		PageCount: int32(extracted.PageCount),
	}
	for _, p := range extracted.Pages {
		resp.Pages = append(resp.Pages, struct {
			Page int32  `json:"page"`
			Text string `json:"text"`
		}{Page: int32(p.Page), Text: p.Text})
	}
	writeJSON(w, http.StatusOK, resp)
}

// SummarizeSource implements POST /api/v1/sources/{id}/summarize.
func (s *Server) SummarizeSource(w http.ResponseWriter, r *http.Request, id SourceID, _ SummarizeSourceParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if !s.requireIngest(w, r) {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionGenerate)
	if !ok {
		return
	}
	if src.Status != "ready" {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusConflict,
			Detail: "source is not ready yet"})
		return
	}
	if err := s.enqueuer.EnqueueSummarize(r.Context(), src.ID, user.ID); err != nil {
		s.internalError(w, r, "enqueue summarize", err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPISource(src))
}

// GetSourceFile implements GET /api/v1/sources/{id}/file: the
// original uploaded bytes, permission-checked (view role).
// URL/YouTube sources have no original file (409). The filename is
// derived from the title but always sanitised into a safe
// Content-Disposition; nosniff comes from securityHeaders.
func (s *Server) GetSourceFile(w http.ResponseWriter, r *http.Request, id SourceID) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	if !src.BlobKey.Valid || src.BlobKey.String == "" || s.blobs == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusConflict,
			Detail: "this source has no original file"})
		return
	}
	rc, err := s.blobs.Get(r.Context(), src.BlobKey.String)
	if err != nil {
		s.internalError(w, r, "read source file", err)
		return
	}
	defer func() { _ = rc.Close() }()
	contentType, ext := "application/octet-stream", ""
	switch src.Type {
	case "pdf":
		contentType, ext = "application/pdf", ".pdf"
	case "document":
		contentType, ext = documentContentType(src.OriginalRef.String)
	case "text":
		contentType, ext = "text/plain; charset=utf-8", ".txt"
	case "voice":
		if normalizeVoiceMime(src.AudioMimeType.String) != "" {
			contentType = src.AudioMimeType.String
			ext = voiceAudioExt[contentType]
		}
	}
	name := strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, strings.TrimSpace(src.Title))
	if name == "" {
		name = "source"
	}
	if ext != "" && !strings.HasSuffix(strings.ToLower(name), ext) {
		name += ext
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}
