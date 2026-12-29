// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

const (
	maxRetrieveSourceIDs    = 100
	maxSelectionTextChars   = 10000
	retrievalUnavailableMsg = "retrieval is not configured"
)

// RetrieveChunks implements POST /api/v1/notebooks/{id}/retrieve
// (Phase 5A): hybrid retrieval + assembled prompt context + citation
// map, for the on-device model path. Recipients may use it
// (access.ActionUse). 503 when no embedder is configured; a sidecar
// failure while embedding is also 503 (retryable dependency), with
// the detail logged, not leaked.
func (s *Server) RetrieveChunks(w http.ResponseWriter, r *http.Request, id NotebookID, _ RetrieveChunksParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.retriever == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: retrievalUnavailableMsg})
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionUse); !ok {
		return
	}
	var req RetrieveRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" || utf8.RuneCountInString(query) > retrieval.MaxQueryChars {
		WriteBadRequest(w, r, "query must be 1-2000 characters")
		return
	}
	limit := retrieval.DefaultLimit
	if req.Limit != nil {
		if *req.Limit < 1 || *req.Limit > retrieval.MaxLimit {
			WriteBadRequest(w, r, "limit must be between 1 and 20")
			return
		}
		limit = int(*req.Limit)
	}
	budget := retrieval.DefaultContextBudgetChars
	maxChunks := 0
	if req.OnDevice != nil && *req.OnDevice {
		budget = retrieval.OnDeviceContextBudgetChars
		maxChunks = retrieval.OnDeviceMaxChunks
	}
	if req.ContextBudgetChars != nil {
		if *req.ContextBudgetChars < retrieval.MinContextBudgetChars ||
			*req.ContextBudgetChars > retrieval.MaxContextBudgetChars {
			WriteBadRequest(w, r, "context_budget_chars must be between 500 and 50000")
			return
		}
		budget = int(*req.ContextBudgetChars)
	}
	var sourceIDs []pgtype.UUID
	if req.SourceIds != nil {
		if len(*req.SourceIds) > maxRetrieveSourceIDs {
			WriteBadRequest(w, r, "source_ids must contain at most 100 ids")
			return
		}
		for _, sid := range *req.SourceIds {
			sourceIDs = append(sourceIDs, pgtype.UUID{Bytes: sid, Valid: true})
		}
	}
	var boostChunks, boostSources []pgtype.UUID
	selectionText := ""
	var selectionCitation *retrieval.SelectionCitation
	if req.Selection != nil {
		if req.Selection.Text != nil {
			selectionText = strings.TrimSpace(*req.Selection.Text)
			if utf8.RuneCountInString(selectionText) > maxSelectionTextChars {
				WriteBadRequest(w, r, "selection text must be at most 10000 characters")
				return
			}
		}
		if !validSelectionAnchor(w, r, req.Selection.Anchor) {
			return
		}
		if req.Selection.ChunkId != nil {
			boostChunks = append(boostChunks, pgtype.UUID{Bytes: *req.Selection.ChunkId, Valid: true})
		}
		if req.Selection.SourceId != nil {
			boostSources = append(boostSources, pgtype.UUID{Bytes: *req.Selection.SourceId, Valid: true})
		}
		var ok bool
		selectionCitation, ok = s.selectionCitationFor(w, r, req.Selection, pgtype.UUID{Bytes: id, Valid: true})
		if !ok {
			return
		}
	}

	hits, err := s.retriever.Search(r.Context(), retrieval.Params{
		NotebookID:     pgtype.UUID{Bytes: id, Valid: true},
		Query:          query,
		SourceIDs:      sourceIDs,
		Limit:          limit,
		BoostChunkIDs:  boostChunks,
		BoostSourceIDs: boostSources,
	})
	if err != nil {
		var sidecarErr *ingest.SidecarError
		if errors.As(err, &sidecarErr) {
			s.logger.Warn("retrieve: embedding sidecar failed",
				"code", sidecarErr.Code, "status", sidecarErr.Status)
			WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
				Detail: "embedding service unavailable; try again shortly"})
			return
		}
		s.internalError(w, r, "retrieve chunks", err)
		return
	}

	contextText, citations := retrieval.AssembleContext(hits, retrieval.ContextOptions{
		BudgetChars:       budget,
		MaxChunks:         maxChunks,
		SelectionText:     selectionText,
		SelectionCitation: selectionCitation,
	})

	chunks := make([]RetrievedChunk, 0, len(hits))
	for _, h := range hits {
		chunk := RetrievedChunk{
			ChunkId:     openapi_types.UUID(h.ChunkID.Bytes),
			SourceId:    openapi_types.UUID(h.SourceID.Bytes),
			SourceTitle: h.SourceTitle,
			Text:        h.Text,
			CharStart:   h.CharStart,
			CharEnd:     h.CharEnd,
			Score:       h.Score,
		}
		if h.Page.Valid {
			page := h.Page.Int32
			chunk.Page = &page
		}
		if h.VectorRank > 0 {
			rank := int32(h.VectorRank)
			chunk.VectorRank = &rank
		}
		if h.FTSRank > 0 {
			rank := int32(h.FTSRank)
			chunk.FtsRank = &rank
		}
		chunks = append(chunks, chunk)
	}
	items := make([]Citation, 0, len(citations))
	for _, c := range citations {
		item := Citation{
			N:           int32(c.N),
			ChunkId:     openapi_types.UUID(c.ChunkID.Bytes),
			SourceId:    openapi_types.UUID(c.SourceID.Bytes),
			SourceTitle: c.SourceTitle,
			Quote:       c.Quote,
			CharStart:   &c.CharStart,
			CharEnd:     &c.CharEnd,
		}
		if c.Page.Valid {
			page := c.Page.Int32
			item.Page = &page
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, RetrieveResponse{
		Query:     query,
		Chunks:    chunks,
		Context:   contextText,
		Citations: CitationMap{Items: items},
	})
}
