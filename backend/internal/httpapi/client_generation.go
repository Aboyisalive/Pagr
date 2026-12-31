// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

// Feature flags (plan 6.2) and saving on-device work (plan 6.1).
//
// On-device and local-endpoint generation runs in the browser; these
// endpoints only hand out source text and persist finished results.
// None of them calls a provider. Permission and CSRF checks are the
// usual ones: session + access.Can (generate role), X-Pagr-CSRF via
// middleware on the POSTs.

const (
	// generationSectionTokens caps one section near 500 tokens so a
	// small on-device context (4,096) holds 3-4 sections plus the
	// prompt and answer (plan 6.2).
	generationSectionTokens = 500
	defaultGenerationTokens = 1800
	maxGenerationTokens     = 8000
	minGenerationTokens     = 100
	// charsPerToken is the rough budgeting ratio used across the
	// on-device path; exact tokenisation is model-specific.
	charsPerToken      = 4
	maxClientOutputLen = 256 << 10
)

// GetAppConfig implements GET /api/v1/config. One name for the
// ChatGPT flag: chatgpt_sign_in is "coming_soon" while the deployment
// flag is off and "preview" when enabled (hosted approval pending).
func (s *Server) GetAppConfig(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.requireUser(w, r); !ok {
		return
	}
	chatgpt := AppConfigChatgptSignInComingSoon
	if s.chatgptEnabled {
		chatgpt = AppConfigChatgptSignInPreview
	}
	writeJSON(w, http.StatusOK, AppConfig{
		ChatgptSignIn:     chatgpt,
		OpenrouterSignIn:  true,
		Meta:              AppConfigMetaPreview,
		OnDevice:          true,
		AdvancedEndpoints: true,
		VoiceCapture:      s.voiceEnabled,
		CameraCapture:     s.captureEnabled && s.ocrEnabled,
		StudyGeneration:   s.studyEnabled,
	})
}

func approxTokens(runes int) int {
	return (runes + charsPerToken - 1) / charsPerToken
}

// assembleGenerationContext trims chunk rows into numbered sections
// within the token cap. Pure, so the budgeting is unit-testable.
func assembleGenerationContext(rows []db.ListGenerationChunksRow, maxTokens int) ([]GenerationSection, []Citation, int) {
	sections := []GenerationSection{}
	citations := []Citation{}
	used := 0
	for _, row := range rows {
		remaining := maxTokens - used
		if remaining < minGenerationTokens && len(sections) > 0 {
			break
		}
		allowance := generationSectionTokens
		if remaining < allowance {
			allowance = remaining
		}
		text := strings.TrimSpace(row.Text)
		if runes := []rune(text); len(runes) > allowance*charsPerToken {
			text = strings.TrimSpace(string(runes[:allowance*charsPerToken])) + "…"
		}
		if text == "" {
			continue
		}
		n := int32(len(sections) + 1)
		section := GenerationSection{
			N:           n,
			ChunkId:     openapi_types.UUID(row.ID.Bytes),
			SourceId:    openapi_types.UUID(row.SourceID.Bytes),
			SourceTitle: row.SourceTitle,
			Text:        text,
			CharStart:   row.CharStart,
			CharEnd:     row.CharEnd,
		}
		if row.Page.Valid {
			page := row.Page.Int32
			section.Page = &page
		}
		quote := []rune(row.Text)
		if len(quote) > retrieval.QuoteChars {
			quote = append(quote[:retrieval.QuoteChars-1], '…')
		}
		citation := Citation{
			N:           n,
			ChunkId:     section.ChunkId,
			SourceId:    section.SourceId,
			SourceTitle: row.SourceTitle,
			Quote:       string(quote),
			CharStart:   &row.CharStart,
			CharEnd:     &row.CharEnd,
		}
		if row.Page.Valid {
			page := row.Page.Int32
			citation.Page = &page
		}
		sections = append(sections, section)
		citations = append(citations, citation)
		used += approxTokens(utf8.RuneCountInString(text))
		if used >= maxTokens {
			break
		}
	}
	return sections, citations, used
}

// GetGenerationContext implements
// GET /api/v1/notebooks/{id}/generation-context.
func (s *Server) GetGenerationContext(w http.ResponseWriter, r *http.Request, id NotebookID, params GetGenerationContextParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionGenerate); !ok {
		return
	}
	maxTokens := defaultGenerationTokens
	if params.MaxTokens != nil {
		if *params.MaxTokens < minGenerationTokens || *params.MaxTokens > maxGenerationTokens {
			WriteBadRequest(w, r, "max_tokens must be between 100 and 8000")
			return
		}
		maxTokens = int(*params.MaxTokens)
	}
	var sourceIDs []pgtype.UUID
	if params.SourceIds != nil && strings.TrimSpace(*params.SourceIds) != "" {
		parts := strings.Split(*params.SourceIds, ",")
		if len(parts) > 100 {
			WriteBadRequest(w, r, "source_ids must contain at most 100 ids")
			return
		}
		for _, part := range parts {
			var parsed openapi_types.UUID
			if err := parsed.UnmarshalText([]byte(strings.TrimSpace(part))); err != nil {
				WriteBadRequest(w, r, "source_ids must be comma-separated UUIDs")
				return
			}
			sourceIDs = append(sourceIDs, pgtype.UUID{Bytes: parsed, Valid: true})
		}
	}
	rows, err := s.queries.ListGenerationChunks(r.Context(), db.ListGenerationChunksParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true},
		SourceIds:  sourceIDs,
		LimitCount: 64,
	})
	if err != nil {
		s.internalError(w, r, "list generation chunks", err)
		return
	}
	sections, citations, used := assembleGenerationContext(rows, maxTokens)
	writeJSON(w, http.StatusOK, GenerationContext{
		Sections:     sections,
		Citations:    CitationMap{Items: citations},
		ApproxTokens: int32(used),
	})
}

func toAPIOutput(row db.Output) (NotebookOutput, error) {
	var payload OutputPayload
	if len(row.Payload) > 0 {
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return NotebookOutput{}, err
		}
	}
	sourceIDs := make([]openapi_types.UUID, 0, len(row.SourceIds))
	for _, sid := range row.SourceIds {
		sourceIDs = append(sourceIDs, openapi_types.UUID(sid.Bytes))
	}
	if payload.Citations == nil {
		empty := []Citation{}
		payload.Citations = &empty
	}
	out := NotebookOutput{
		Id:         openapi_types.UUID(row.ID.Bytes),
		NotebookId: openapi_types.UUID(row.NotebookID.Bytes),
		Kind:       NotebookOutputKind(row.Kind),
		Title:      row.Title,
		Language:   row.Language,
		Focus:      row.Focus,
		ItemCount:  int(row.ItemCount),
		Difficulty: row.Difficulty,
		Payload:    payload,
		SourceIds:  sourceIDs,
		Version:    row.Version,
		Status:     NotebookOutputStatus(row.Status),
		CreatedAt:  row.CreatedAt.Time,
		UpdatedAt:  row.UpdatedAt.Time,
	}
	if row.Model.Valid {
		out.Model = &row.Model.String
	}
	if row.Error.Valid {
		out.Error = &row.Error.String
	}
	return out, nil
}

// SaveClientOutput implements POST /api/v1/notebooks/{id}/outputs/client.
func (s *Server) SaveClientOutput(w http.ResponseWriter, r *http.Request, id NotebookID, _ SaveClientOutputParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionGenerate); !ok {
		return
	}
	var req ClientOutputRequest
	if !decodeJSONLimit(w, r, &req, maxClientOutputLen) {
		return
	}
	title := strings.TrimSpace(req.Title)
	body := strings.TrimSpace(req.Payload.Body)
	if title == "" || utf8.RuneCountInString(title) > 200 {
		WriteBadRequest(w, r, "title must be 1-200 characters")
		return
	}
	// Study kinds carry validated items instead of a Markdown
	// body (Stage 2A on-device path, smaller caps, flag-gated).
	isStudy := outputs.IsStudyKind(string(req.Kind))
	if isStudy && !s.requireStudyEnabled(w, r) {
		return
	}
	if !isStudy && req.StudyItems != nil && len(*req.StudyItems) > 0 {
		WriteBadRequest(w, r, "study_items are only for flashcards and quiz")
		return
	}
	if isStudy && (req.StudyItems == nil || len(*req.StudyItems) == 0) {
		WriteBadRequest(w, r, "study_items are required for flashcards and quiz")
		return
	}
	if utf8.RuneCountInString(body) > 100000 || (body == "" && !isStudy) {
		WriteBadRequest(w, r, "payload.body must be 1-100000 characters")
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	nb, err := s.queries.GetNotebook(r.Context(), notebookID)
	if err != nil {
		s.internalError(w, r, "load output notebook", err)
		return
	}
	language, ok := resolveLanguage(w, r, strOrEmpty(req.Language), nb.OutputLanguage)
	if !ok {
		return
	}
	focus := strings.TrimSpace(strOrEmpty(req.Focus))
	if utf8.RuneCountInString(focus) > maxFocusChars {
		WriteBadRequest(w, r, "focus must be at most 500 characters")
		return
	}
	model := ""
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	if utf8.RuneCountInString(model) > 200 {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	// Empty (not nil): outputs.source_ids is NOT NULL, and the web
	// client omits source_ids when empty - a nil slice inserts NULL
	// and 500s (found by the Phase 12 authorization matrix).
	sourceIDs := []pgtype.UUID{}
	if req.SourceIds != nil {
		if len(*req.SourceIds) > 100 {
			WriteBadRequest(w, r, "source_ids must contain at most 100 ids")
			return
		}
		seen := map[pgtype.UUID]bool{}
		for _, sid := range *req.SourceIds {
			uuid := pgtype.UUID{Bytes: sid, Valid: true}
			if !seen[uuid] {
				seen[uuid] = true
				sourceIDs = append(sourceIDs, uuid)
			}
		}
		if len(sourceIDs) > 0 {
			found, err := s.queries.CountSourcesInNotebook(r.Context(), db.CountSourcesInNotebookParams{
				NotebookID: notebookID,
				SourceIds:  sourceIDs,
			})
			if err != nil {
				s.internalError(w, r, "validate output sources", err)
				return
			}
			if int(found) != len(sourceIDs) {
				WriteBadRequest(w, r, "source_ids must belong to this notebook")
				return
			}
		}
	}

	// Citation fields are rebuilt from the database, like client
	// chat messages: a chunk outside this notebook rejects the save.
	payload := OutputPayload{Body: body}
	if req.Payload.Citations != nil {
		if len(*req.Payload.Citations) > 512 {
			WriteBadRequest(w, r, "payload.citations must contain at most 512 items")
			return
		}
		seenN := map[int32]bool{}
		citations := []Citation{}
		for _, item := range *req.Payload.Citations {
			if item.N < 1 || seenN[item.N] {
				WriteBadRequest(w, r, "citation n values must be positive and unique")
				return
			}
			seenN[item.N] = true
			row, err := s.queries.GetChunkInNotebook(r.Context(), db.GetChunkInNotebookParams{
				ChunkID:    pgtype.UUID{Bytes: item.ChunkId, Valid: true},
				NotebookID: notebookID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				WriteBadRequest(w, r, "citation chunk is not in this notebook")
				return
			}
			if err != nil {
				s.internalError(w, r, "validate output citation", err)
				return
			}
			quote := []rune(row.Text)
			if len(quote) > retrieval.QuoteChars {
				quote = append(quote[:retrieval.QuoteChars-1], '…')
			}
			citation := Citation{
				N:           item.N,
				ChunkId:     openapi_types.UUID(row.ID.Bytes),
				SourceId:    openapi_types.UUID(row.SourceID.Bytes),
				SourceTitle: row.SourceTitle,
				Quote:       string(quote),
				CharStart:   &row.CharStart,
				CharEnd:     &row.CharEnd,
			}
			if row.Page.Valid {
				page := row.Page.Int32
				citation.Page = &page
			}
			citations = append(citations, citation)
		}
		payload.Citations = &citations
	}
	var studyItems []outputs.StudyItem
	if isStudy {
		if len(*req.StudyItems) > outputs.OnDeviceItemCap(string(req.Kind)) {
			WriteBadRequest(w, r, "on-device study generation is capped at fewer items")
			return
		}
		citedNs := map[int]bool{}
		if payload.Citations != nil {
			for _, c := range *payload.Citations {
				citedNs[int(c.N)] = true
			}
		}
		raw := make([]outputs.StudyItem, 0, len(*req.StudyItems))
		for _, in := range *req.StudyItems {
			item := outputs.StudyItem{
				Type:        string(in.Type),
				Prompt:      in.Prompt,
				Answer:      strOrEmpty(in.Answer),
				Explanation: strOrEmpty(in.Explanation),
				Citations:   in.CitationNs,
			}
			if in.Choices != nil {
				item.Choices = *in.Choices
			}
			if in.CorrectIndex != nil {
				item.CorrectIndex = in.CorrectIndex
			}
			for _, n := range item.Citations {
				if !citedNs[n] {
					WriteBadRequest(w, r, "study item citation_ns must reference payload.citations")
					return
				}
			}
			raw = append(raw, item)
		}
		validated, err := outputs.ValidateStudyItems(string(req.Kind), raw, len(raw), 0)
		if err != nil {
			WriteBadRequest(w, r, strings.TrimPrefix(err.Error(), "outputs: "))
			return
		}
		studyItems = validated
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		s.internalError(w, r, "encode output payload", err)
		return
	}
	maxVersion, err := s.queries.MaxOutputVersion(r.Context(), db.MaxOutputVersionParams{
		NotebookID: notebookID,
		Kind:       string(req.Kind),
		Title:      title,
	})
	if err != nil {
		s.internalError(w, r, "next output version", err)
		return
	}
	row, err := s.queries.CreateOutput(r.Context(), db.CreateOutputParams{
		NotebookID: notebookID,
		CreatedBy:  user.ID,
		Kind:       string(req.Kind),
		Title:      title,
		Language:   language,
		Payload:    payloadJSON,
		SourceIds:  sourceIDs,
		Model:      pgtype.Text{String: model, Valid: model != ""},
		Version:    maxVersion + 1,
		Status:     "ready",
		Focus:      focus,
		ItemCount:  int32(len(studyItems)),
	})
	if err != nil {
		s.internalError(w, r, "save client output", err)
		return
	}
	if isStudy {
		byN := map[int32]Citation{}
		if payload.Citations != nil {
			for _, c := range *payload.Citations {
				byN[c.N] = c
			}
		}
		for i, item := range studyItems {
			itemCitations := make([]Citation, 0, len(item.Citations))
			for _, n := range item.Citations {
				itemCitations = append(itemCitations, byN[int32(n)])
			}
			choices, err := json.Marshal(item.Choices)
			if err != nil {
				s.internalError(w, r, "encode study choices", err)
				return
			}
			if item.Choices == nil {
				choices = []byte("[]")
			}
			cites, err := json.Marshal(itemCitations)
			if err != nil {
				s.internalError(w, r, "encode study citations", err)
				return
			}
			var correct pgtype.Int4
			if item.CorrectIndex != nil {
				correct = pgtype.Int4{Int32: int32(*item.CorrectIndex), Valid: true}
			}
			if _, err := s.queries.CreateStudyItem(r.Context(), db.CreateStudyItemParams{
				OutputID:     row.ID,
				NotebookID:   notebookID,
				Position:     int32(i),
				ItemType:     item.Type,
				Prompt:       item.Prompt,
				Answer:       item.Answer,
				Choices:      choices,
				CorrectIndex: correct,
				Explanation:  item.Explanation,
				Citations:    cites,
			}); err != nil {
				s.internalError(w, r, "save client study item", err)
				return
			}
		}
	}
	eventPayload, _ := json.Marshal(map[string]any{
		"output_id": row.ID.String(),
		"kind":      row.Kind,
		"language":  row.Language,
		"version":   row.Version,
		"client":    true,
	})
	_ = events.Log(r.Context(), s.queries, user.ID, notebookID, "output_generated", eventPayload)
	out, err := toAPIOutput(row)
	if err != nil {
		s.internalError(w, r, "encode client output", err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// SaveClientSummary implements POST /api/v1/sources/{id}/summary/client.
func (s *Server) SaveClientSummary(w http.ResponseWriter, r *http.Request, id SourceID, _ SaveClientSummaryParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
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
	var req ClientSummaryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	summary := strings.TrimSpace(req.Summary)
	if summary == "" || utf8.RuneCountInString(summary) > 20000 {
		WriteBadRequest(w, r, "summary must be 1-20000 characters")
		return
	}
	if len(req.KeyTopics) > 20 {
		WriteBadRequest(w, r, "key_topics must contain at most 20 items")
		return
	}
	topics := []string{}
	seen := map[string]bool{}
	for _, topic := range req.KeyTopics {
		topic = strings.TrimSpace(topic)
		if topic == "" || utf8.RuneCountInString(topic) > 200 {
			WriteBadRequest(w, r, "key_topics items must be 1-200 characters")
			return
		}
		if !seen[topic] {
			seen[topic] = true
			topics = append(topics, topic)
		}
	}
	model := ""
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	if utf8.RuneCountInString(model) > 200 {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	topicsJSON, err := json.Marshal(topics)
	if err != nil {
		s.internalError(w, r, "encode key topics", err)
		return
	}
	updated, err := s.queries.SetSourceSummary(r.Context(), db.SetSourceSummaryParams{
		ID:           src.ID,
		Summary:      pgtype.Text{String: summary, Valid: true},
		KeyTopics:    topicsJSON,
		SummaryModel: pgtype.Text{String: model, Valid: model != ""},
	})
	if err != nil {
		s.internalError(w, r, "save client summary", err)
		return
	}
	writeJSON(w, http.StatusOK, toAPISource(updated))
}

// ListOutputs implements GET /api/v1/notebooks/{id}/outputs.
func (s *Server) ListOutputs(w http.ResponseWriter, r *http.Request, id NotebookID, params ListOutputsParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionView); !ok {
		return
	}
	// SQL-paged; payloads stay whole (see ListOutputsByNotebookPage:
	// the panel opens outputs from this list, no GET single output).
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListOutputsByNotebookPage(r.Context(), db.ListOutputsByNotebookPageParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true}, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list outputs", err)
		return
	}
	items := make([]NotebookOutput, 0, len(rows))
	for _, row := range rows {
		out, err := toAPIOutput(row)
		if err != nil {
			s.internalError(w, r, "encode output", err)
			return
		}
		items = append(items, out)
	}
	writeJSON(w, http.StatusOK, NotebookOutputListResponse{Items: items})
}

// DeleteOutput implements DELETE /api/v1/outputs/{id}.
func (s *Server) DeleteOutput(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ DeleteOutputParams) {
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
	if err := s.queries.DeleteOutput(r.Context(), row.ID); err != nil {
		s.internalError(w, r, "delete output", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
