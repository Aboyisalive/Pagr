// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/chat"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

// Server-side output generation (Phase 7). Until now connected-model
// outputs were generated in the browser through a temporary chat and
// saved via outputs/client. These endpoints do the same work on the
// server: cited context from generation chunks, one provider
// Complete call on the caller's connection, persisted as a new
// version with citations rebuilt from the context (invalid [n]
// markers stripped, like chat). No usable connection/model is an
// honest 422 and nothing is persisted.

var outputPrompts = map[string]string{
	"summary":     "Write a clear summary of the sources in this notebook. Cover the main ideas in a logical order, keep it tight, and cite the sources with [n] markers.",
	"study_guide": "Write a study guide from the sources in this notebook: the key concepts with short definitions, how they connect, common traps, and a few practice questions with answers. Cite the sources with [n] markers.",
	"faq":         "Write a FAQ from the sources in this notebook: the questions a student is most likely to ask, each with a short, direct answer. Cite the sources with [n] markers.",
	"briefing":    "Write a briefing document from the sources in this notebook: what matters most, why it matters, the key evidence, and what to watch or do next. Cite the sources with [n] markers.",
}

var outputDefaultTitles = map[string]string{
	"summary": "Summary", "study_guide": "Study guide",
	"faq": "FAQ", "briefing": "Briefing",
}

// generateOutput runs one server-side generation and persists it.
func (s *Server) generateOutput(w http.ResponseWriter, r *http.Request, user db.User, notebookID pgtype.UUID, kind, title, language string, sourceIDs []pgtype.UUID, connectionID *openapi_types.UUID, modelOverride string) {
	if _, ok := outputPrompts[kind]; !ok {
		WriteBadRequest(w, r, "kind must be summary, study_guide, faq, or briefing")
		return
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = outputDefaultTitles[kind]
	}
	if utf8.RuneCountInString(title) > 200 {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return
	}
	language = strings.TrimSpace(language)
	if language == "" {
		language = "en"
	}
	if utf8.RuneCountInString(language) > 35 {
		WriteBadRequest(w, r, "language is too long")
		return
	}
	if utf8.RuneCountInString(modelOverride) > maxModelChars {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	if len(sourceIDs) > 100 {
		WriteBadRequest(w, r, "source_ids must contain at most 100 ids")
		return
	}
	// Dedupe + validate source membership (foreign ids reject).
	seen := map[pgtype.UUID]bool{}
	unique := sourceIDs[:0]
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
			return
		}
		if int(found) != len(sourceIDs) {
			WriteBadRequest(w, r, "source_ids must belong to this notebook")
			return
		}
	}

	rows, err := s.queries.ListGenerationChunks(r.Context(), db.ListGenerationChunksParams{
		NotebookID: notebookID, SourceIds: sourceIDs, LimitCount: 64,
	})
	if err != nil {
		s.internalError(w, r, "list generation chunks", err)
		return
	}
	if len(rows) == 0 {
		WriteProblem(w, r, ProblemDetails{
			Type:   "urn:pagr:generation-error:no_ready_sources",
			Status: http.StatusUnprocessableEntity,
			Title:  "Unprocessable Entity",
			Detail: "add a ready source before generating (no_ready_sources)",
		})
		return
	}
	sections, citations, _ := assembleGenerationContext(rows, maxGenerationTokens)

	provider, view, model, ok := s.resolveChatProvider(w, r, user, connectionID, modelOverride)
	if !ok {
		return
	}

	var contextText strings.Builder
	for _, sec := range sections {
		fmt.Fprintf(&contextText, "[%d] %s\n%s\n\n", sec.N, sec.SourceTitle, sec.Text)
	}
	nb, err := s.queries.GetNotebook(r.Context(), notebookID)
	if err != nil {
		s.internalError(w, r, "load generation notebook", err)
		return
	}
	system := "You are Pagr, a study assistant. Answer only from the numbered sources below, citing with [n] markers. " +
		"Write in language code " + language + "."
	if strings.TrimSpace(nb.Instructions) != "" {
		system += " Notebook instructions: " + strings.TrimSpace(nb.Instructions)
	}
	completion, err := provider.Complete(r.Context(), providers.ChatRequest{
		Model:  model,
		System: system,
		Messages: []providers.Message{
			{Role: providers.RoleUser, Content: outputPrompts[kind] + "\n\nSources:\n" + contextText.String()},
		},
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.writeProviderError(w, r, err)
		return
	}
	body := strings.TrimSpace(completion.Text)
	if body == "" {
		WriteProblem(w, r, ProblemDetails{
			Status: http.StatusBadGateway, Title: "Bad Gateway",
			Detail: "the provider returned an empty generation; try again",
		})
		return
	}
	if utf8.RuneCountInString(body) > 100000 {
		body = string([]rune(body)[:100000])
	}
	// Keep only citations actually cited; strip invalid markers.
	retrievalCitations := make([]retrieval.Citation, 0, len(citations))
	for _, c := range citations {
		rc := retrieval.Citation{
			N: int(c.N), SourceTitle: c.SourceTitle, Quote: c.Quote,
			ChunkID:  pgtype.UUID{Bytes: c.ChunkId, Valid: true},
			SourceID: pgtype.UUID{Bytes: c.SourceId, Valid: true},
		}
		if c.Page != nil {
			rc.Page = pgtype.Int4{Int32: *c.Page, Valid: true}
		}
		if c.CharStart != nil {
			rc.CharStart = *c.CharStart
		}
		if c.CharEnd != nil {
			rc.CharEnd = *c.CharEnd
		}
		retrievalCitations = append(retrievalCitations, rc)
	}
	cited, cleaned := chat.CitedItems(body, retrievalCitations)
	citedAPI := make([]Citation, 0, len(cited))
	byN := map[int]Citation{}
	for _, c := range citations {
		byN[int(c.N)] = c
	}
	for _, rc := range cited {
		citedAPI = append(citedAPI, byN[rc.N])
	}
	payload := OutputPayload{Body: strings.TrimSpace(cleaned), Citations: &citedAPI}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		s.internalError(w, r, "encode generated output", err)
		return
	}
	// Persist the sources actually used when caller named none.
	usedSources := sourceIDs
	if len(usedSources) == 0 {
		seenSrc := map[pgtype.UUID]bool{}
		for _, sec := range sections {
			sid := pgtype.UUID{Bytes: sec.SourceId, Valid: true}
			if !seenSrc[sid] {
				seenSrc[sid] = true
				usedSources = append(usedSources, sid)
			}
		}
	}
	maxVersion, err := s.queries.MaxOutputVersion(r.Context(), db.MaxOutputVersionParams{
		NotebookID: notebookID, Kind: kind,
	})
	if err != nil {
		s.internalError(w, r, "next output version", err)
		return
	}
	usedModel := model
	if completion.Model != "" {
		usedModel = completion.Model
	}
	row, err := s.queries.CreateOutput(r.Context(), db.CreateOutputParams{
		NotebookID: notebookID, CreatedBy: user.ID, Kind: kind,
		Title: title, Language: language, Payload: payloadJSON,
		SourceIds: usedSources,
		Model:     pgtype.Text{String: usedModel, Valid: usedModel != ""},
		Version:   maxVersion + 1, Status: "ready",
	})
	if err != nil {
		s.internalError(w, r, "save generated output", err)
		return
	}
	_ = view
	out, err := toAPIOutput(row)
	if err != nil {
		s.internalError(w, r, "encode generated output", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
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
	var sourceIDs []pgtype.UUID
	if req.SourceIds != nil {
		for _, sid := range *req.SourceIds {
			sourceIDs = append(sourceIDs, pgtype.UUID{Bytes: sid, Valid: true})
		}
	}
	title, language, model := "", "", ""
	if req.Title != nil {
		title = *req.Title
	}
	if req.Language != nil {
		language = *req.Language
	}
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	s.generateOutput(w, r, user, pgtype.UUID{Bytes: id, Valid: true},
		string(req.Kind), title, language, sourceIDs, req.ConnectionId, model)
}

// RegenerateOutput implements POST /api/v1/outputs/{id}/regenerate:
// a new version of the same kind/title/language/sources.
func (s *Server) RegenerateOutput(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ RegenerateOutputParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, err := s.queries.GetOutput(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "load output", err)
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(row.NotebookID.Bytes), access.ActionGenerate); !ok {
		return
	}
	var req RegenerateOutputRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	model := ""
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	s.generateOutput(w, r, user, row.NotebookID, row.Kind, row.Title,
		row.Language, append([]pgtype.UUID(nil), row.SourceIds...),
		req.ConnectionId, model)
}
