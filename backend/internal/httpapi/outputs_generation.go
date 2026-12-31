// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/chat"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
)

// Server-side output generation (Phase 10). Generation is a River
// GenerateOutput job: these handlers validate everything up front
// (kind, language, focus, selected sources, ready chunks, and the
// caller's connection/model — honest 400/422s with nothing
// persisted), persist a queued output row, and enqueue the job,
// which runs on the triggering user's connection and flips the row
// queued -> running -> ready/failed for the UI to poll. Regenerate
// queues a new version linked by title+kind; retry re-queues a
// failed row. Permission is ActionGenerate (owner+member only).

const maxFocusChars = 500

// generationRequest is the validated shape queueOutput persists.
type generationRequest struct {
	kind         string
	title        string
	language     string // stored code
	focus        string
	sourceIDs    []pgtype.UUID
	connectionID *openapi_types.UUID
	model        string
	itemCount    int
	difficulty   string
}

// validateGenerationSources dedupes source ids, rejects foreign
// ids, and requires at least one ready chunk to generate from.
func (s *Server) validateGenerationSources(w http.ResponseWriter, r *http.Request, notebookID pgtype.UUID, sourceIDs []pgtype.UUID) ([]pgtype.UUID, bool) {
	if len(sourceIDs) > 100 {
		WriteBadRequest(w, r, "source_ids must contain at most 100 ids")
		return nil, false
	}
	seen := map[pgtype.UUID]bool{}
	unique := make([]pgtype.UUID, 0, len(sourceIDs))
	for _, sid := range sourceIDs {
		if !seen[sid] {
			seen[sid] = true
			unique = append(unique, sid)
		}
	}
	sourceIDs = unique
	if len(sourceIDs) > 0 {
		found, err := s.queries.CountSourcesInNotebook(r.Context(), db.CountSourcesInNotebookParams{
			NotebookID: notebookID, SourceIds: sourceIDs,
		})
		if err != nil {
			s.internalError(w, r, "validate generation sources", err)
			return nil, false
		}
		if int(found) != len(sourceIDs) {
			WriteBadRequest(w, r, "source_ids must belong to this notebook")
			return nil, false
		}
	}
	chunks, err := s.queries.CountGenerationChunks(r.Context(), db.CountGenerationChunksParams{
		NotebookID: notebookID, SourceIds: sourceIDs,
	})
	if err != nil {
		s.internalError(w, r, "count generation chunks", err)
		return nil, false
	}
	if chunks == 0 {
		WriteProblem(w, r, ProblemDetails{
			Type:   "urn:pagr:generation-error:no_ready_sources",
			Status: http.StatusUnprocessableEntity,
			Title:  "Unprocessable Entity",
			Detail: "add a ready source before generating (no_ready_sources)",
		})
		return nil, false
	}
	return sourceIDs, true
}

// resolveLanguage validates a language override, or falls back to
// the given default (notebook output_language, or the original
// output's language on regenerate/retry).
func resolveLanguage(w http.ResponseWriter, r *http.Request, override, fallback string) (string, bool) {
	if strings.TrimSpace(override) == "" {
		return chat.LanguageOrDefault(fallback), true
	}
	code, ok := chat.NormalizeLanguage(override)
	if !ok {
		WriteBadRequest(w, r, "language must be one of: en, fr, es, pt, de, ar, hi, zh, yo, ig, ha")
		return "", false
	}
	return code, true
}

// queueOutput validates, persists a queued row, and enqueues the
// GenerateOutput job. Nothing is persisted when validation fails.
func (s *Server) queueOutput(w http.ResponseWriter, r *http.Request, user db.User, notebookID pgtype.UUID, req generationRequest) {
	if !outputs.ValidKind(req.kind) {
		WriteBadRequest(w, r, "kind must be summary, study_guide, faq, briefing, flashcards, or quiz")
		return
	}
	if outputs.IsStudyKind(req.kind) {
		if !s.requireStudyEnabled(w, r) {
			return
		}
		def, max, _ := outputs.ItemCaps(req.kind)
		if req.itemCount == 0 {
			req.itemCount = def
		}
		if req.itemCount < 1 || req.itemCount > max {
			WriteBadRequest(w, r, "item_count is out of range for this kind")
			return
		}
		if !outputs.ValidDifficulty(req.difficulty) {
			WriteBadRequest(w, r, "difficulty must be easy, medium, or hard")
			return
		}
		if req.kind == "flashcards" {
			req.difficulty = ""
		}
	} else {
		req.itemCount = 0
		req.difficulty = ""
	}
	req.title = strings.TrimSpace(req.title)
	if req.title == "" {
		req.title = outputs.DefaultTitles[req.kind]
	}
	if utf8.RuneCountInString(req.title) > 200 {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return
	}
	req.focus = strings.TrimSpace(req.focus)
	if utf8.RuneCountInString(req.focus) > maxFocusChars {
		WriteBadRequest(w, r, "focus must be at most 500 characters")
		return
	}
	if utf8.RuneCountInString(req.model) > maxModelChars {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	if s.enqueuer == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "generation queue is unavailable on this deployment",
		})
		return
	}
	sourceIDs, ok := s.validateGenerationSources(w, r, notebookID, req.sourceIDs)
	if !ok {
		return
	}
	// Validate the caller's connection/model before enqueueing, so
	// no_connection/no_model stay honest 422s with nothing persisted.
	_, view, model, ok := s.resolveChatProvider(w, r, user, req.connectionID, req.model)
	if !ok {
		return
	}
	maxVersion, err := s.queries.MaxOutputVersion(r.Context(), db.MaxOutputVersionParams{
		NotebookID: notebookID, Kind: req.kind, Title: req.title,
	})
	if err != nil {
		s.internalError(w, r, "next output version", err)
		return
	}
	row, err := s.queries.CreateOutput(r.Context(), db.CreateOutputParams{
		NotebookID:   notebookID,
		CreatedBy:    user.ID,
		Kind:         req.kind,
		Title:        req.title,
		Language:     req.language,
		Payload:      []byte(`{"body":"","citations":[]}`),
		SourceIds:    sourceIDs,
		Model:        pgtype.Text{String: model, Valid: model != ""},
		Version:      maxVersion + 1,
		Status:       "queued",
		Focus:        req.focus,
		ConnectionID: view.ID,
		ItemCount:    int32(req.itemCount),
		Difficulty:   req.difficulty,
	})
	if err != nil {
		s.internalError(w, r, "queue generated output", err)
		return
	}
	s.enqueueGeneration(w, r, user, row, view.ID, model)
}

// enqueueGeneration enqueues the job for a queued row and answers
// 202; an enqueue failure marks the row failed (retryable in the
// UI) and answers 503 rather than stranding a queued row.
func (s *Server) enqueueGeneration(w http.ResponseWriter, r *http.Request, user db.User, row db.Output, connectionID pgtype.UUID, model string) {
	err := s.enqueuer.EnqueueGenerateOutput(r.Context(), outputs.Args{
		OutputID:     row.ID.String(),
		UserID:       user.ID.String(),
		ConnectionID: connectionID.String(),
		Model:        model,
	})
	if err != nil {
		_, _ = s.queries.SetOutputStatus(r.Context(), db.SetOutputStatusParams{
			ID:     row.ID,
			Status: "failed",
			Error:  pgtype.Text{String: "could not queue generation; retry", Valid: true},
		})
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "could not queue generation; the output is saved as failed and can be retried",
		})
		return
	}
	out, err := toAPIOutput(row)
	if err != nil {
		s.internalError(w, r, "encode queued output", err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

// GenerateOutput implements POST /api/v1/notebooks/{id}/outputs.
func (s *Server) GenerateOutput(w http.ResponseWriter, r *http.Request, id NotebookID, _ GenerateOutputParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionGenerate); !ok {
		return
	}
	var req GenerateOutputRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	nb, err := s.queries.GetNotebook(r.Context(), notebookID)
	if err != nil {
		s.internalError(w, r, "load generation notebook", err)
		return
	}
	language, ok := resolveLanguage(w, r, strOrEmpty(req.Language), nb.OutputLanguage)
	if !ok {
		return
	}
	var sourceIDs []pgtype.UUID
	if req.SourceIds != nil {
		for _, sid := range *req.SourceIds {
			sourceIDs = append(sourceIDs, pgtype.UUID{Bytes: sid, Valid: true})
		}
	}
	itemCount := 0
	if req.ItemCount != nil {
		itemCount = *req.ItemCount
	}
	difficulty := ""
	if req.Difficulty != nil {
		difficulty = string(*req.Difficulty)
	}
	s.queueOutput(w, r, user, notebookID, generationRequest{
		kind:         string(req.Kind),
		title:        strOrEmpty(req.Title),
		language:     language,
		focus:        strOrEmpty(req.Focus),
		sourceIDs:    sourceIDs,
		connectionID: req.ConnectionId,
		model:        strings.TrimSpace(strOrEmpty(req.Model)),
		itemCount:    itemCount,
		difficulty:   difficulty,
	})
}

// loadOutputForGenerate loads an output and authorizes generate on
// its notebook (404 missing/foreign, 403 recipient).
func (s *Server) loadOutputForGenerate(w http.ResponseWriter, r *http.Request, user db.User, id openapi_types.UUID) (db.Output, bool) {
	row, err := s.queries.GetOutput(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return db.Output{}, false
	}
	if err != nil {
		s.internalError(w, r, "load output", err)
		return db.Output{}, false
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(row.NotebookID.Bytes), access.ActionGenerate); !ok {
		return db.Output{}, false
	}
	return row, true
}

// RegenerateOutput implements POST /api/v1/outputs/{id}/regenerate:
// a new queued version of the same title+kind; the original is kept.
func (s *Server) RegenerateOutput(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ RegenerateOutputParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadOutputForGenerate(w, r, user, id)
	if !ok {
		return
	}
	var req RegenerateOutputRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	language, ok := resolveLanguage(w, r, strOrEmpty(req.Language), row.Language)
	if !ok {
		return
	}
	focus := row.Focus
	if req.Focus != nil {
		focus = *req.Focus
	}
	s.queueOutput(w, r, user, row.NotebookID, generationRequest{
		kind:         row.Kind,
		title:        row.Title,
		language:     language,
		focus:        focus,
		sourceIDs:    append([]pgtype.UUID(nil), row.SourceIds...),
		connectionID: req.ConnectionId,
		model:        strings.TrimSpace(strOrEmpty(req.Model)),
		itemCount:    int(row.ItemCount),
		difficulty:   row.Difficulty,
	})
}

// RetryOutput implements POST /api/v1/outputs/{id}/retry: re-queue
// a failed output (same row) on the caller's connection.
func (s *Server) RetryOutput(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ RetryOutputParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadOutputForGenerate(w, r, user, id)
	if !ok {
		return
	}
	if outputs.IsStudyKind(row.Kind) && !s.requireStudyEnabled(w, r) {
		return
	}
	if row.Status != "failed" {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusConflict,
			Title:  "Conflict",
			Detail: "only a failed output can be retried",
		})
		return
	}
	var req RegenerateOutputRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	language, ok := resolveLanguage(w, r, strOrEmpty(req.Language), row.Language)
	if !ok {
		return
	}
	focus := row.Focus
	if req.Focus != nil {
		focus = strings.TrimSpace(*req.Focus)
		if utf8.RuneCountInString(focus) > maxFocusChars {
			WriteBadRequest(w, r, "focus must be at most 500 characters")
			return
		}
	}
	if s.enqueuer == nil {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusServiceUnavailable,
			Title:  "Service Unavailable",
			Detail: "generation queue is unavailable on this deployment",
		})
		return
	}
	if _, ok := s.validateGenerationSources(w, r, row.NotebookID,
		append([]pgtype.UUID(nil), row.SourceIds...)); !ok {
		return
	}
	modelOverride := strings.TrimSpace(strOrEmpty(req.Model))
	if utf8.RuneCountInString(modelOverride) > maxModelChars {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	_, view, model, ok := s.resolveChatProvider(w, r, user, req.ConnectionId, modelOverride)
	if !ok {
		return
	}
	requeued, err := s.queries.RequeueOutput(r.Context(), db.RequeueOutputParams{
		ID:           row.ID,
		ConnectionID: view.ID,
		Model:        pgtype.Text{String: model, Valid: model != ""},
		Language:     language,
		Focus:        focus,
	})
	if err != nil {
		s.internalError(w, r, "requeue output", err)
		return
	}
	s.enqueueGeneration(w, r, user, requeued, view.ID, model)
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
