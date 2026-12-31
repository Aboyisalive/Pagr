// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/chat"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
	"github.com/Aboyisalive/Pagr/backend/internal/websearch"
)

// Phase 5B cited chat. Decisions worth knowing:
//
//   - Error shape: failures detectable before streaming (no usable
//     connection/model, retrieval sidecar down, validation, access)
//     are RFC 7807 problems and nothing is persisted, so the client
//     can fix and retry without duplicating the user message.
//     Provider failures once streaming has started are SSE `error`
//     events with a typed code; the user message stays persisted, the
//     assistant message is not (no partial answers in history).
//   - Sources first, web cross-reference second (Phase 5, on unless
//     PAGR_WEB_CROSS_REFERENCE=false): relevant source chunks ground
//     the answer with [n] citations and web search cross-checks it
//     with [Wn] citations, conflicts flagged explicitly, sources
//     primary. Only the question text goes to the search provider.
//   - No relevant source info (zero enabled/ready selected sources,
//     or below-threshold retrieval) answers from web search,
//     labelled from_web / not_from_sources. If web search fails or
//     returns nothing, the answer degrades honestly: grounded
//     answers stay sources-only (web_unavailable in `done`),
//     no-source answers are general knowledge labelled unverified,
//     and no web citation is ever fabricated.
//   - With web cross-reference disabled, below-threshold retrieval
//     keeps the deterministic refusal streamed without a provider
//     call (chat.RefusalText) and zero sources answer from general
//     knowledge labelled not_from_sources.
//   - The relevance floor is cosine similarity, not RRF score
//     (chat.Relevant).

const (
	maxChatContentChars  = 10000
	maxClientAnswerChars = 50000
	maxModelChars        = 200
	emptyCitationsJSON   = `{"items":[]}`
)

// citationItemJSON is the stored/emitted Appendix C item shape.
type citationItemJSON struct {
	N           int    `json:"n"`
	ChunkID     string `json:"chunk_id"`
	SourceID    string `json:"source_id"`
	SourceTitle string `json:"source_title"`
	Page        *int32 `json:"page,omitempty"`
	Quote       string `json:"quote"`
	CharStart   int32  `json:"char_start"`
	CharEnd     int32  `json:"char_end"`
}

func toCitationItems(items []retrieval.Citation) []citationItemJSON {
	out := make([]citationItemJSON, 0, len(items))
	for _, c := range items {
		item := citationItemJSON{
			N:           c.N,
			ChunkID:     c.ChunkID.String(),
			SourceID:    c.SourceID.String(),
			SourceTitle: c.SourceTitle,
			Quote:       c.Quote,
			CharStart:   c.CharStart,
			CharEnd:     c.CharEnd,
		}
		if c.Page.Valid {
			page := c.Page.Int32
			item.Page = &page
		}
		out = append(out, item)
	}
	return out
}

// storedCitations is the messages.citations JSONB shape: Appendix C
// source items plus [Wn] web items and the answer-basis label, so
// web-checked / from-web labelling survives reload. Rows persisted
// before web cross-reference have only "items".
type storedCitations struct {
	Items          []citationItemJSON `json:"items"`
	WebItems       []websearch.Result `json:"web_items,omitempty"`
	AnswerBasis    string             `json:"answer_basis,omitempty"`
	WebUnavailable bool               `json:"web_unavailable,omitempty"`
}

func citationsJSON(items []retrieval.Citation, webItems []websearch.Result, basis AnswerBasis, webUnavailable bool) []byte {
	raw, err := json.Marshal(storedCitations{
		Items:          toCitationItems(items),
		WebItems:       webItems,
		AnswerBasis:    string(basis),
		WebUnavailable: webUnavailable,
	})
	if err != nil {
		return []byte(emptyCitationsJSON)
	}
	return raw
}

func toAPIChat(c db.Chat) Chat {
	return Chat{
		Id:         openapi_types.UUID(c.ID.Bytes),
		NotebookId: openapi_types.UUID(c.NotebookID.Bytes),
		Title:      c.Title,
		CreatedAt:  c.CreatedAt.Time,
		UpdatedAt:  c.UpdatedAt.Time,
	}
}

func toAPIMessage(m db.Message) Message {
	out := Message{
		Id:        openapi_types.UUID(m.ID.Bytes),
		ChatId:    openapi_types.UUID(m.ChatID.Bytes),
		Role:      MessageRole(m.Role),
		Content:   m.Content,
		Citations: CitationMap{Items: []Citation{}},
		TokensIn:  m.TokensIn,
		TokensOut: m.TokensOut,
		CreatedAt: m.CreatedAt.Time,
	}
	var stored storedCitations
	if len(m.Citations) > 0 && json.Unmarshal(m.Citations, &stored) == nil {
		for _, item := range stored.Items {
			c := Citation{
				N:           int32(item.N),
				SourceTitle: item.SourceTitle,
				Page:        item.Page,
				Quote:       item.Quote,
				CharStart:   &item.CharStart,
				CharEnd:     &item.CharEnd,
			}
			var chunkID, sourceID pgtype.UUID
			if chunkID.Scan(item.ChunkID) == nil {
				c.ChunkId = openapi_types.UUID(chunkID.Bytes)
			}
			if sourceID.Scan(item.SourceID) == nil {
				c.SourceId = openapi_types.UUID(sourceID.Bytes)
			}
			out.Citations.Items = append(out.Citations.Items, c)
		}
		if len(stored.WebItems) > 0 {
			webMap := WebCitationMap{Items: make([]WebCitation, 0, len(stored.WebItems))}
			for _, item := range stored.WebItems {
				snippet := item.Snippet
				webMap.Items = append(webMap.Items, WebCitation{
					N: int32(item.N), Title: item.Title, Url: item.URL, Snippet: &snippet,
				})
			}
			out.WebCitations = &webMap
		}
		if basis := AnswerBasis(stored.AnswerBasis); basis.Valid() {
			out.AnswerBasis = &basis
		}
		if stored.WebUnavailable {
			out.WebUnavailable = &stored.WebUnavailable
		}
	}
	if len(m.Selection) > 0 {
		var sel RetrieveSelection
		if json.Unmarshal(m.Selection, &sel) == nil {
			out.Selection = &sel
		}
	}
	if m.Model.Valid {
		model := m.Model.String
		out.Model = &model
	}
	if m.ConnectionID.Valid {
		id := openapi_types.UUID(m.ConnectionID.Bytes)
		out.ConnectionId = &id
	}
	return out
}

// loadOwnChat resolves a chat the caller owns plus its notebook,
// rechecking notebook ActionUse. A foreign/missing chat is 404 (chats
// are per-user; existence never leaks), as is lost notebook access.
func (s *Server) loadOwnChat(w http.ResponseWriter, r *http.Request, user db.User, id ChatID) (db.Chat, db.Notebook, bool) {
	chatRow, err := s.queries.GetChat(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && chatRow.UserID != user.ID) {
		WriteNotFound(w, r)
		return db.Chat{}, db.Notebook{}, false
	}
	if err != nil {
		s.internalError(w, r, "load chat", err)
		return db.Chat{}, db.Notebook{}, false
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(chatRow.NotebookID.Bytes), access.ActionUse); !ok {
		return db.Chat{}, db.Notebook{}, false
	}
	nb, err := s.queries.GetNotebook(r.Context(), chatRow.NotebookID)
	if err != nil {
		s.internalError(w, r, "load chat notebook", err)
		return db.Chat{}, db.Notebook{}, false
	}
	return chatRow, nb, true
}

// ListChats implements GET /api/v1/notebooks/{id}/chats (own chats only).
func (s *Server) ListChats(w http.ResponseWriter, r *http.Request, id NotebookID, params ListChatsParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionUse); !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListChatsByNotebookAndUserPage(r.Context(), db.ListChatsByNotebookAndUserPageParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true},
		UserID:     user.ID,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		s.internalError(w, r, "list chats", err)
		return
	}
	items := make([]Chat, 0, len(rows))
	for _, row := range rows {
		items = append(items, toAPIChat(row))
	}
	writeJSON(w, http.StatusOK, ChatListResponse{Items: items})
}

// CreateChat implements POST /api/v1/notebooks/{id}/chats.
func (s *Server) CreateChat(w http.ResponseWriter, r *http.Request, id NotebookID, _ CreateChatParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionUse); !ok {
		return
	}
	title := ""
	if r.ContentLength != 0 {
		var req CreateChatRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Title != nil {
			title = strings.TrimSpace(*req.Title)
		}
	}
	if utf8.RuneCountInString(title) > 200 {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return
	}
	row, err := s.queries.CreateChat(r.Context(), db.CreateChatParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true},
		UserID:     user.ID,
		Title:      title,
	})
	if err != nil {
		s.internalError(w, r, "create chat", err)
		return
	}
	writeJSON(w, http.StatusCreated, toAPIChat(row))
}

// DeleteChat implements DELETE /api/v1/chats/{id} (owner only).
func (s *Server) DeleteChat(w http.ResponseWriter, r *http.Request, id ChatID, _ DeleteChatParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	chatRow, _, ok := s.loadOwnChat(w, r, user, id)
	if !ok {
		return
	}
	if err := s.queries.DeleteChat(r.Context(), chatRow.ID); err != nil {
		s.internalError(w, r, "delete chat", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListMessages implements GET /api/v1/chats/{id}/messages.
func (s *Server) ListMessages(w http.ResponseWriter, r *http.Request, id ChatID, params ListMessagesParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	chatRow, _, ok := s.loadOwnChat(w, r, user, id)
	if !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListMessagesByChatPage(r.Context(), db.ListMessagesByChatPageParams{
		ChatID: chatRow.ID, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list messages", err)
		return
	}
	items := make([]Message, 0, len(rows))
	for _, row := range rows {
		items = append(items, toAPIMessage(row))
	}
	writeJSON(w, http.StatusOK, MessageListResponse{Items: items})
}

// validSelectionAnchor validates an optional selection anchor
// (Phase 9): quote 1-10000 chars, page 0-100000, prefix/suffix at
// most 1000 chars, start/end sane (>= 0, end >= start when both
// present). Anything else is a 400.
func validSelectionAnchor(w http.ResponseWriter, r *http.Request, anchor *HighlightAnchor) bool {
	if anchor == nil {
		return true
	}
	if strings.TrimSpace(anchor.Quote) == "" || utf8.RuneCountInString(anchor.Quote) > 10000 {
		WriteBadRequest(w, r, "anchor.quote must be 1-10000 characters")
		return false
	}
	if anchor.Page < 0 || anchor.Page > 100000 {
		WriteBadRequest(w, r, "anchor.page is out of range")
		return false
	}
	if anchor.Prefix != nil && utf8.RuneCountInString(*anchor.Prefix) > 1000 {
		WriteBadRequest(w, r, "anchor.prefix must be at most 1000 characters")
		return false
	}
	if anchor.Suffix != nil && utf8.RuneCountInString(*anchor.Suffix) > 1000 {
		WriteBadRequest(w, r, "anchor.suffix must be at most 1000 characters")
		return false
	}
	if anchor.Start != nil && *anchor.Start < 0 {
		WriteBadRequest(w, r, "anchor.start must be >= 0")
		return false
	}
	if anchor.End != nil && *anchor.End < 0 {
		WriteBadRequest(w, r, "anchor.end must be >= 0")
		return false
	}
	if anchor.Start != nil && anchor.End != nil && *anchor.End < *anchor.Start {
		WriteBadRequest(w, r, "anchor.end must be >= anchor.start")
		return false
	}
	return true
}

// selectionCitationFor resolves a selection's source_id to a
// retrieval.SelectionCitation (Phase 9: the selection as citation
// target [1]). The source must belong to the given notebook: a
// missing or foreign source is a plain 400 (the title is never
// leaked). No source_id means no citation identity (legacy
// unnumbered priority context).
func (s *Server) selectionCitationFor(w http.ResponseWriter, r *http.Request, sel *RetrieveSelection, notebookID pgtype.UUID) (*retrieval.SelectionCitation, bool) {
	if sel == nil || sel.SourceId == nil {
		return nil, true
	}
	src, err := s.queries.GetSource(r.Context(), pgtype.UUID{Bytes: *sel.SourceId, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && src.NotebookID != notebookID) {
		WriteBadRequest(w, r, "selection source is not in this notebook")
		return nil, false
	}
	if err != nil {
		s.internalError(w, r, "load selection source", err)
		return nil, false
	}
	citation := &retrieval.SelectionCitation{
		SourceID:    src.ID,
		SourceTitle: src.Title,
	}
	if sel.Anchor != nil {
		citation.Page = pgtype.Int4{Int32: sel.Anchor.Page, Valid: true}
		if sel.Anchor.Start != nil {
			citation.CharStart = *sel.Anchor.Start
		}
		if sel.Anchor.End != nil {
			citation.CharEnd = *sel.Anchor.End
		}
	}
	return citation, true
}

// selectionJSON validates and serialises an optional selection for
// storage on the user message.
func selectionJSON(w http.ResponseWriter, r *http.Request, sel *RetrieveSelection) ([]byte, bool) {
	if sel == nil {
		return nil, true
	}
	if sel.Text != nil && utf8.RuneCountInString(*sel.Text) > maxSelectionTextChars {
		WriteBadRequest(w, r, "selection text must be at most 10000 characters")
		return nil, false
	}
	if !validSelectionAnchor(w, r, sel.Anchor) {
		return nil, false
	}
	raw, err := json.Marshal(sel)
	if err != nil {
		WriteBadRequest(w, r, "selection is invalid")
		return nil, false
	}
	return raw, true
}

// persistUserMessage stores the user turn, derives the chat title from
// it when the chat is still untitled, and logs chat_message_sent.
func (s *Server) persistUserMessage(ctx context.Context, user db.User, chatRow db.Chat, content string, selection []byte) (db.Message, error) {
	msg, err := s.queries.CreateMessage(ctx, db.CreateMessageParams{
		ChatID:    chatRow.ID,
		Role:      providers.RoleUser,
		Content:   content,
		Citations: []byte(emptyCitationsJSON),
		Selection: selection,
	})
	if err != nil {
		return db.Message{}, err
	}
	if strings.TrimSpace(chatRow.Title) == "" {
		if title := chat.DeriveTitle(content); title != "" {
			if _, err := s.queries.UpdateChatTitle(ctx, db.UpdateChatTitleParams{
				ID: chatRow.ID, Title: title,
			}); err != nil {
				s.logger.WarnContext(ctx, "derive chat title failed", "chat_id", chatRow.ID.String(), "error", err)
			}
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"chat_id": chatRow.ID.String(), "message_id": msg.ID.String(),
	})
	if err := events.Log(ctx, s.queries, user.ID, chatRow.NotebookID, "chat_message_sent", payload); err != nil {
		s.logger.WarnContext(ctx, "log chat_message_sent failed", "error", err)
	}
	return msg, nil
}

// persistAssistantMessage stores the assistant turn and logs
// chat_answered.
func (s *Server) persistAssistantMessage(ctx context.Context, user db.User, chatRow db.Chat, content string, citations []retrieval.Citation, webCitations []websearch.Result, basis AnswerBasis, webUnavailable bool, model string, connectionID pgtype.UUID, usage providers.Usage, grounded bool) (db.Message, error) {
	params := db.CreateMessageParams{
		ChatID:       chatRow.ID,
		Role:         providers.RoleAssistant,
		Content:      content,
		Citations:    citationsJSON(citations, webCitations, basis, webUnavailable),
		ConnectionID: connectionID,
		TokensIn:     int32(usage.InputTokens),
		TokensOut:    int32(usage.OutputTokens),
	}
	if model != "" {
		params.Model = pgtype.Text{String: model, Valid: true}
	}
	msg, err := s.queries.CreateMessage(ctx, params)
	if err != nil {
		return db.Message{}, err
	}
	payload, _ := json.Marshal(map[string]any{
		"chat_id": chatRow.ID.String(), "message_id": msg.ID.String(),
		"model": model, "grounded": grounded, "citations": len(citations),
		"web_citations": len(webCitations), "answer_basis": string(basis),
		"tokens_in": usage.InputTokens, "tokens_out": usage.OutputTokens,
	})
	if err := events.Log(ctx, s.queries, user.ID, chatRow.NotebookID, "chat_answered", payload); err != nil {
		s.logger.WarnContext(ctx, "log chat_answered failed", "error", err)
	}
	return msg, nil
}

// sseWriter emits Server-Sent Events with a flush per event.
type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func startSSE(w http.ResponseWriter) *sseWriter {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	sse := &sseWriter{w: w, flusher: flusher}
	sse.flush()
	return sse
}

func (s *sseWriter) flush() {
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

// event writes one SSE frame; false means the client is gone.
func (s *sseWriter) event(name string, payload any) bool {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, raw); err != nil {
		return false
	}
	s.flush()
	return true
}

// friendlyChatError maps a provider failure to the SSE error payload:
// typed code + friendly message (never credentials; ProviderError
// messages are scrubbed at construction).
func friendlyChatError(err error) (string, string) {
	var pe *providers.ProviderError
	if errors.As(err, &pe) {
		return string(pe.Code), friendlyProviderDetail(pe)
	}
	return string(providers.ErrUpstreamError), "the provider failed upstream; try again later"
}

// resolveChatProvider picks the caller's connection (explicit, else
// most-recently-used active — the summarize pattern in
// ingest.ConnectionResolver) and model (explicit, else the
// connection's default_model). Failures are written as problems
// (404 foreign connection, 422 no_connection/no_model) before any
// streaming or persistence.
func (s *Server) resolveChatProvider(w http.ResponseWriter, r *http.Request, user db.User, connectionID *openapi_types.UUID, modelOverride string) (providers.Provider, providers.ConnectionView, string, bool) {
	if s.connSvc == nil {
		WriteProblem(w, r, ProblemDetails{
			Type:   "urn:pagr:chat-error:no_connection",
			Status: http.StatusUnprocessableEntity,
			Title:  "Unprocessable Entity",
			Detail: "no provider connection is available; connect a model first (no_connection)",
		})
		return nil, providers.ConnectionView{}, "", false
	}
	// Pick the target from the list first so model validation happens
	// before Resolve touches last_used_at (a rejected no-model request
	// must not become the most-recently-used connection).
	views, err := s.connSvc.List(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list connections for chat", err)
		return nil, providers.ConnectionView{}, "", false
	}
	var target *providers.ConnectionView
	if connectionID != nil {
		targetID := pgtype.UUID{Bytes: *connectionID, Valid: true}
		for i := range views {
			if views[i].ID == targetID {
				target = &views[i]
				break
			}
		}
		if target == nil {
			WriteNotFound(w, r) // missing or foreign: no existence leak
			return nil, providers.ConnectionView{}, "", false
		}
	} else {
		ordered := orderActiveConnections(views)
		if len(ordered) == 0 {
			WriteProblem(w, r, ProblemDetails{
				Type:   "urn:pagr:chat-error:no_connection",
				Status: http.StatusUnprocessableEntity,
				Title:  "Unprocessable Entity",
				Detail: "connect a model first (no_connection)",
			})
			return nil, providers.ConnectionView{}, "", false
		}
		target = &ordered[0]
	}
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = strings.TrimSpace(target.DefaultModel)
	}
	if model == "" {
		WriteProblem(w, r, ProblemDetails{
			Type:   "urn:pagr:chat-error:no_model",
			Status: http.StatusUnprocessableEntity,
			Title:  "Unprocessable Entity",
			Detail: "this connection has no default model; choose a model for the chat (no_model)",
		})
		return nil, providers.ConnectionView{}, "", false
	}
	provider, view, err := s.connSvc.Resolve(r.Context(), user.ID, target.ID)
	if err != nil {
		if errors.Is(err, providers.ErrConnectionNotFound) {
			WriteNotFound(w, r)
			return nil, providers.ConnectionView{}, "", false
		}
		s.writeProviderError(w, r, err)
		return nil, providers.ConnectionView{}, "", false
	}
	return provider, view, model, true
}

// orderActiveConnections mirrors ingest.orderConnectionViews: active
// only, most recently used first (never-used last), then most recently
// created first.
func orderActiveConnections(views []providers.ConnectionView) []providers.ConnectionView {
	ordered := make([]providers.ConnectionView, 0, len(views))
	for _, v := range views {
		if v.Status == "active" {
			ordered = append(ordered, v)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if (a.LastUsedAt == nil) != (b.LastUsedAt == nil) {
			return a.LastUsedAt != nil
		}
		if a.LastUsedAt != nil && b.LastUsedAt != nil && !a.LastUsedAt.Equal(*b.LastUsedAt) {
			return a.LastUsedAt.After(*b.LastUsedAt)
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID.String() < b.ID.String()
	})
	return ordered
}

// SendMessage implements POST /api/v1/chats/{id}/messages (SSE).
func (s *Server) SendMessage(w http.ResponseWriter, r *http.Request, id ChatID, _ SendMessageParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	chatRow, nb, ok := s.loadOwnChat(w, r, user, id)
	if !ok {
		return
	}
	var req SendMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" || utf8.RuneCountInString(content) > maxChatContentChars {
		WriteBadRequest(w, r, "content must be 1-10000 characters")
		return
	}
	modelOverride := ""
	if req.Model != nil {
		modelOverride = strings.TrimSpace(*req.Model)
	}
	// Phase 10: per-chat language override; empty means the
	// notebook output_language. Validated before any provider call.
	languageOverride := ""
	if req.Language != nil && strings.TrimSpace(*req.Language) != "" {
		code, ok := chat.NormalizeLanguage(*req.Language)
		if !ok {
			WriteBadRequest(w, r, "language must be one of: en, fr, es, pt, de, ar, hi, zh, yo, ig, ha")
			return
		}
		languageOverride = code
	}
	if utf8.RuneCountInString(modelOverride) > maxModelChars {
		WriteBadRequest(w, r, "model is too long")
		return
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
	selection, ok := selectionJSON(w, r, req.Selection)
	if !ok {
		return
	}

	// Which selected sources could ground an answer?
	sources, err := s.queries.ListSourcesByNotebook(r.Context(), chatRow.NotebookID)
	if err != nil {
		s.internalError(w, r, "list chat sources", err)
		return
	}
	selected := make(map[pgtype.UUID]bool, len(sourceIDs))
	for _, sid := range sourceIDs {
		selected[sid] = true
	}
	readySelected := 0
	for _, src := range sources {
		if !src.Enabled || src.Status != "ready" {
			continue
		}
		if len(selected) > 0 && !selected[src.ID] {
			continue
		}
		readySelected++
	}
	selectionText := ""
	if req.Selection != nil && req.Selection.Text != nil {
		selectionText = strings.TrimSpace(*req.Selection.Text)
	}
	selectionCitation, ok := s.selectionCitationFor(w, r, req.Selection, chatRow.NotebookID)
	if !ok {
		return
	}
	// A selected passage grounds the answer by itself (specific
	// replying), even with no enabled/ready sources or below-threshold
	// retrieval: the user is asking about that passage.
	notFromSources := readySelected == 0 && selectionText == ""

	// Retrieval (when sources exist) and provider resolution happen
	// before persistence/streaming so their failures are clean
	// problems the client can retry.
	var hits []retrieval.Hit
	var citationMap []retrieval.Citation
	contextText := ""
	grounded := false
	hitsGrounded := false
	if readySelected > 0 {
		if s.retriever == nil {
			WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
				Detail: retrievalUnavailableMsg})
			return
		}
		var boostChunks, boostSources []pgtype.UUID
		if req.Selection != nil {
			if req.Selection.ChunkId != nil {
				boostChunks = append(boostChunks, pgtype.UUID{Bytes: *req.Selection.ChunkId, Valid: true})
			}
			if req.Selection.SourceId != nil {
				boostSources = append(boostSources, pgtype.UUID{Bytes: *req.Selection.SourceId, Valid: true})
			}
		}
		query := content
		if runes := []rune(query); len(runes) > retrieval.MaxQueryChars {
			query = string(runes[:retrieval.MaxQueryChars])
		}
		hits, err = s.retriever.Search(r.Context(), retrieval.Params{
			NotebookID:     chatRow.NotebookID,
			Query:          query,
			SourceIDs:      sourceIDs,
			BoostChunkIDs:  boostChunks,
			BoostSourceIDs: boostSources,
		})
		if err != nil {
			var sidecarErr *ingest.SidecarError
			if errors.As(err, &sidecarErr) {
				s.logger.Warn("chat: embedding sidecar failed",
					"code", sidecarErr.Code, "status", sidecarErr.Status)
				WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
					Detail: "embedding service unavailable; try again shortly"})
				return
			}
			s.internalError(w, r, "chat retrieval", err)
			return
		}
		hitsGrounded = chat.Relevant(hits, s.retrievalMin)
		if hitsGrounded {
			grounded = true
			contextText, citationMap = retrieval.AssembleContext(hits, retrieval.ContextOptions{
				SelectionText:     selectionText,
				SelectionCitation: selectionCitation,
			})
		}
	}
	if !grounded && selectionText != "" {
		// Selection-only context: no retrieved hits ground this turn,
		// the passage itself is the ground. With a citation identity
		// it is target [1]; without one it stays unnumbered and no
		// citations can be fabricated.
		grounded = true
		contextText, citationMap = retrieval.AssembleContext(nil, retrieval.ContextOptions{
			SelectionText:     selectionText,
			SelectionCitation: selectionCitation,
		})
	}
	// Explicit selection-only turn (grounded by the passage alone, no
	// relevant hits). The web cross-reference is skipped for these
	// turns even when citationMap now holds the selection citation
	// [1]; the prompt flag below is stricter (see SelectionOnly).
	selectionOnlyTurn := grounded && !hitsGrounded && selectionText != ""

	// Below threshold: sources exist but nothing relevant was found
	// (and no selected passage grounds the turn). With web
	// cross-reference on, the question is answered from the web
	// instead of flat-refused; with it off, the deterministic
	// refusal below needs no provider (and no connection).
	belowThreshold := !grounded && !notFromSources
	if belowThreshold && s.webCrossRef {
		notFromSources = true
	}
	needsProvider := notFromSources || grounded
	var provider providers.Provider
	var view providers.ConnectionView
	model := ""
	if needsProvider {
		var resolved bool
		provider, view, model, resolved = s.resolveChatProvider(w, r, user, req.ConnectionId, modelOverride)
		if !resolved {
			return
		}
	}

	// Web cross-reference search, after provider resolution so a
	// 422 never sends the question to the search provider. Only the
	// question text is sent — never source content or history.
	// Selection-only turns (grounded on a passage alone) skip the
	// web check, even though citationMap may hold selection [1].
	// Search failure or zero results degrades honestly via
	// webUnavailable; it never fails the turn.
	var webResults []websearch.Result
	webUnavailable := false
	if s.webCrossRef && s.webSearcher != nil &&
		(notFromSources || (grounded && len(citationMap) > 0 && !selectionOnlyTurn)) {
		results, searchErr := s.webSearcher.Search(r.Context(), content, websearch.DefaultLimit)
		if searchErr != nil || len(results) == 0 {
			webUnavailable = true
			if searchErr != nil {
				s.logger.WarnContext(r.Context(), "chat: web cross-reference search failed",
					"error", searchErr)
			}
		} else {
			webResults = results
			for i := range webResults {
				webResults[i].N = i + 1 // [Wn] numbering is ours, not the provider's
			}
		}
	}
	basis := Sources
	switch {
	case !needsProvider:
		basis = SourcesDontCover
	case grounded && len(webResults) > 0:
		basis = SourcesWebChecked
	case grounded:
		basis = Sources
	case len(webResults) > 0:
		basis = FromWeb
	default:
		basis = General
	}

	// History before persisting the new turn.
	historyRows, err := s.queries.ListMessagesByChat(r.Context(), chatRow.ID)
	if err != nil {
		s.internalError(w, r, "load chat history", err)
		return
	}
	history := make([]providers.Message, 0, len(historyRows))
	for _, row := range historyRows {
		history = append(history, providers.Message{Role: row.Role, Content: row.Content})
	}

	userMsg, err := s.persistUserMessage(r.Context(), user, chatRow, content, selection)
	if err != nil {
		s.internalError(w, r, "persist user message", err)
		return
	}

	sse := startSSE(w)
	donePayload := func(msg db.Message, usage providers.Usage) map[string]any {
		payload := map[string]any{
			"message_id":       msg.ID.String(),
			"user_message_id":  userMsg.ID.String(),
			"tokens_in":        usage.InputTokens,
			"tokens_out":       usage.OutputTokens,
			"grounded":         grounded,
			"not_from_sources": notFromSources,
			"answer_basis":     string(basis),
			"web_checked":      basis == SourcesWebChecked,
			"from_web":         basis == FromWeb,
			"web_unavailable":  webUnavailable,
		}
		if model != "" {
			payload["model"] = model
		}
		if view.ID.Valid {
			payload["connection_id"] = view.ID.String()
		}
		return payload
	}

	if !needsProvider {
		// Deterministic grounded refusal.
		if !sse.event("token", map[string]any{"text": chat.RefusalText}) {
			return
		}
		assistantMsg, err := s.persistAssistantMessage(r.Context(), user, chatRow,
			chat.RefusalText, nil, nil, basis, false, "", pgtype.UUID{}, providers.Usage{}, false)
		if err != nil {
			s.logger.ErrorContext(r.Context(), "persist refusal failed", "error", err)
			sse.event("error", map[string]any{"code": "upstream_error", "message": "failed to save the answer"})
			return
		}
		sse.event("citations", map[string]any{
			"items": []citationItemJSON{}, "web_items": []websearch.Result{},
		})
		sse.event("done", donePayload(assistantMsg, providers.Usage{}))
		return
	}

	// Prompt SelectionOnly: true only when grounded with NO citation
	// targets at all (text-only selection, unnumbered). With a
	// selection citation [1] present the model must cite it, so the
	// flag stays false — selectionOnlyTurn above is the separate
	// web-skip signal.
	outputLanguage := nb.OutputLanguage
	if languageOverride != "" {
		outputLanguage = languageOverride
	}
	system, messages := chat.BuildPrompt(chat.PromptInput{
		Instructions:   nb.Instructions,
		OutputLanguage: outputLanguage,
		Date:           time.Now(),
		Context:        contextText,
		NotFromSources: notFromSources,
		BelowThreshold: belowThreshold,
		WebResults:     webResults,
		WebUnavailable: webUnavailable,
		SelectionOnly:  grounded && len(citationMap) == 0,
		History:        history,
		Question:       content,
	})

	// The request context carries client disconnect (and the extended
	// chat-stream timeout) straight into the provider call.
	stream, err := provider.Chat(r.Context(), providers.ChatRequest{
		Model:    model,
		System:   system,
		Messages: messages,
	})
	if err != nil {
		if r.Context().Err() != nil {
			return // client gone; nothing to report to
		}
		code, message := friendlyChatError(err)
		sse.event("error", map[string]any{"code": code, "message": message})
		return
	}
	var answer strings.Builder
	var usage providers.Usage
	for ev := range stream {
		if ev.Err != nil {
			if r.Context().Err() != nil {
				return // cancelled: provider call already torn down
			}
			code, message := friendlyChatError(ev.Err)
			sse.event("error", map[string]any{"code": code, "message": message})
			return
		}
		if ev.Text != "" {
			answer.WriteString(ev.Text)
			if !sse.event("token", map[string]any{"text": ev.Text}) {
				return
			}
		}
		if ev.Done {
			usage = ev.Usage
		}
	}
	if r.Context().Err() != nil {
		return
	}
	cited, cleaned := chat.CitedItems(answer.String(), citationMap)
	webCited, cleaned := chat.WebCitedItems(cleaned, webResults)
	if webCited == nil {
		webCited = []websearch.Result{}
	}
	assistantMsg, err := s.persistAssistantMessage(r.Context(), user, chatRow,
		cleaned, cited, webCited, basis, webUnavailable, model, view.ID, usage, grounded)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "persist assistant message failed", "error", err)
		sse.event("error", map[string]any{"code": "upstream_error", "message": "failed to save the answer"})
		return
	}
	sse.event("citations", map[string]any{
		"items": toCitationItems(cited), "web_items": webCited,
	})
	sse.event("done", donePayload(assistantMsg, usage))
}

// SaveClientMessage implements POST /api/v1/chats/{id}/messages/client
// (on-device path; the server never calls a provider). Invalid
// citations reject the whole request with 400 — silently dropping them
// would persist an answer whose [n] markers point nowhere.
func (s *Server) SaveClientMessage(w http.ResponseWriter, r *http.Request, id ChatID, _ SaveClientMessageParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	chatRow, _, ok := s.loadOwnChat(w, r, user, id)
	if !ok {
		return
	}
	var req ClientMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	userContent := strings.TrimSpace(req.UserContent)
	assistantContent := strings.TrimSpace(req.AssistantContent)
	if userContent == "" || utf8.RuneCountInString(userContent) > maxChatContentChars {
		WriteBadRequest(w, r, "user_content must be 1-10000 characters")
		return
	}
	if assistantContent == "" || utf8.RuneCountInString(assistantContent) > maxClientAnswerChars {
		WriteBadRequest(w, r, "assistant_content must be 1-50000 characters")
		return
	}
	model := ""
	if req.Model != nil {
		model = strings.TrimSpace(*req.Model)
	}
	if utf8.RuneCountInString(model) > maxModelChars {
		WriteBadRequest(w, r, "model is too long")
		return
	}
	selection, ok := selectionJSON(w, r, req.Selection)
	if !ok {
		return
	}

	// Validate every citation against this notebook before persisting
	// anything; stored fields come from the database.
	var cited []retrieval.Citation
	seenN := map[int]bool{}
	if req.Citations != nil {
		if len(*req.Citations) > 64 {
			WriteBadRequest(w, r, "citations must contain at most 64 items")
			return
		}
		for _, item := range *req.Citations {
			if item.N < 1 || seenN[int(item.N)] {
				WriteBadRequest(w, r, "citation n values must be positive and unique")
				return
			}
			seenN[int(item.N)] = true
			chunkID := pgtype.UUID{Bytes: item.ChunkId, Valid: true}
			row, err := s.queries.GetChunkInNotebook(r.Context(), db.GetChunkInNotebookParams{
				ChunkID: chunkID, NotebookID: chatRow.NotebookID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				WriteBadRequest(w, r, "citation chunk is not in this notebook")
				return
			}
			if err != nil {
				s.internalError(w, r, "validate client citation", err)
				return
			}
			if item.SourceId != nil && (pgtype.UUID{Bytes: *item.SourceId, Valid: true} != row.SourceID) {
				WriteBadRequest(w, r, "citation source_id does not match the chunk")
				return
			}
			quote := []rune(row.Text)
			if len(quote) > retrieval.QuoteChars {
				quote = append(quote[:retrieval.QuoteChars-1], '…')
			}
			cited = append(cited, retrieval.Citation{
				N:           int(item.N),
				ChunkID:     row.ID,
				SourceID:    row.SourceID,
				SourceTitle: row.SourceTitle,
				Page:        row.Page,
				Quote:       string(quote),
				CharStart:   row.CharStart,
				CharEnd:     row.CharEnd,
			})
		}
	}
	sort.Slice(cited, func(i, j int) bool { return cited[i].N < cited[j].N })

	userMsg, err := s.persistUserMessage(r.Context(), user, chatRow, userContent, selection)
	if err != nil {
		s.internalError(w, r, "persist client user message", err)
		return
	}
	// On-device answers get no web cross-reference (the server never
	// calls a provider or search on this path); label the basis only
	// when source citations prove it.
	clientBasis := AnswerBasis("")
	if len(cited) > 0 {
		clientBasis = Sources
	}
	assistantMsg, err := s.persistAssistantMessage(r.Context(), user, chatRow,
		assistantContent, cited, nil, clientBasis, false, model, pgtype.UUID{}, providers.Usage{}, len(cited) > 0)
	if err != nil {
		s.internalError(w, r, "persist client assistant message", err)
		return
	}
	writeJSON(w, http.StatusCreated, ClientMessageResponse{
		UserMessage:      toAPIMessage(userMsg),
		AssistantMessage: toAPIMessage(assistantMsg),
	})
}
