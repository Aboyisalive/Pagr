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
)

// Notes and highlights (Phase 7): the tables and sqlc queries existed
// since migration 0004; these handlers replace the web localStorage
// mocks. Notes are notebook-shared (view to list, edit_notes to
// mutate). Highlights are personal: list returns only the caller's
// own, and update/delete of another user's highlight is a 404.

const (
	maxNoteTitleChars     = 200
	maxNotePlainChars     = 100000
	maxNoteContentBytes   = 256 << 10
	maxHighlightColorLen  = 32
	maxHighlightNoteChars = 5000
	maxAnchorBytes        = 32 << 10
)

func toAPINote(row db.Note) (Note, error) {
	content := map[string]any{}
	if len(row.Content) > 0 {
		if err := json.Unmarshal(row.Content, &content); err != nil {
			return Note{}, err
		}
	}
	out := Note{
		Id:         openapi_types.UUID(row.ID.Bytes),
		NotebookId: openapi_types.UUID(row.NotebookID.Bytes),
		AuthorId:   openapi_types.UUID(row.AuthorID.Bytes),
		Title:      row.Title,
		Content:    content,
		PlainText:  row.PlainText,
		CreatedAt:  row.CreatedAt.Time,
		UpdatedAt:  row.UpdatedAt.Time,
	}
	if row.FromMessageID.Valid {
		id := openapi_types.UUID(row.FromMessageID.Bytes)
		out.FromMessageId = &id
	}
	// Voice attachment metadata only; the blob key never leaves
	// the server (playback goes through GET /notes/{id}/audio).
	if row.AudioMimeType.Valid {
		out.AudioMimeType = &row.AudioMimeType.String
	}
	if row.AudioDurationMs.Valid {
		out.AudioDurationMs = &row.AudioDurationMs.Int32
	}
	if row.AudioSizeBytes.Valid {
		out.AudioSizeBytes = &row.AudioSizeBytes.Int64
	}
	return out, nil
}

func validNoteFields(w http.ResponseWriter, r *http.Request, title, plain string, content map[string]any) ([]byte, bool) {
	if utf8.RuneCountInString(title) > maxNoteTitleChars {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return nil, false
	}
	if utf8.RuneCountInString(plain) > maxNotePlainChars {
		WriteBadRequest(w, r, "plain_text must be at most 100000 characters")
		return nil, false
	}
	if content == nil {
		content = map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph"}}}
	}
	raw, err := json.Marshal(content)
	if err != nil || len(raw) > maxNoteContentBytes {
		WriteBadRequest(w, r, "content must be a JSON object of at most 256 KiB")
		return nil, false
	}
	return raw, true
}

// ListNotes implements GET /api/v1/notebooks/{id}/notes.
func (s *Server) ListNotes(w http.ResponseWriter, r *http.Request, id NotebookID, params ListNotesParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionView); !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListNotesByNotebookPage(r.Context(), db.ListNotesByNotebookPageParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true}, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list notes", err)
		return
	}
	items := make([]Note, 0, len(rows))
	for _, row := range rows {
		note, err := toAPINote(row)
		if err != nil {
			s.internalError(w, r, "encode note", err)
			return
		}
		items = append(items, note)
	}
	writeJSON(w, http.StatusOK, NoteListResponse{Items: items})
}

// CreateNote implements POST /api/v1/notebooks/{id}/notes. The body
// is optional: an empty note is a valid starting point (the UI
// creates then autosaves).
func (s *Server) CreateNote(w http.ResponseWriter, r *http.Request, id NotebookID, _ CreateNoteParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionEditNotes); !ok {
		return
	}
	var req CreateNoteRequest
	if r.ContentLength != 0 && !decodeJSONLimit(w, r, &req, maxNoteContentBytes+(64<<10)) {
		return
	}
	title, plain := "", ""
	var content map[string]any
	if req.Title != nil {
		title = *req.Title
	}
	if req.PlainText != nil {
		plain = *req.PlainText
	}
	if req.Content != nil {
		content = *req.Content
	}
	raw, ok := validNoteFields(w, r, title, plain, content)
	if !ok {
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	var fromMessage pgtype.UUID
	if req.FromMessageId != nil {
		fromMessage = pgtype.UUID{Bytes: *req.FromMessageId, Valid: true}
		// The message must belong to a chat in this notebook owned
		// by the caller; anything else is a plain 400 (no leak).
		msg, err := s.queries.GetMessage(r.Context(), fromMessage)
		if errors.Is(err, pgx.ErrNoRows) {
			WriteBadRequest(w, r, "from_message_id is not in this notebook")
			return
		}
		if err != nil {
			s.internalError(w, r, "validate note message", err)
			return
		}
		chatRow, err := s.queries.GetChat(r.Context(), msg.ChatID)
		if err != nil || chatRow.NotebookID != notebookID || chatRow.UserID != user.ID {
			WriteBadRequest(w, r, "from_message_id is not in this notebook")
			return
		}
	}
	row, err := s.queries.CreateNote(r.Context(), db.CreateNoteParams{
		NotebookID: notebookID, AuthorID: user.ID, Title: title,
		Content: raw, PlainText: plain, FromMessageID: fromMessage,
	})
	if err != nil {
		s.internalError(w, r, "create note", err)
		return
	}
	logNoteEvent(r, s, user.ID, notebookID, "note_created", map[string]any{
		"note_id": row.ID.String(),
	})
	note, err := toAPINote(row)
	if err != nil {
		s.internalError(w, r, "encode note", err)
		return
	}
	writeJSON(w, http.StatusCreated, note)
}

func (s *Server) loadNote(w http.ResponseWriter, r *http.Request, user db.User, id openapi_types.UUID, action access.Action) (db.Note, bool) {
	row, err := s.queries.GetNote(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return db.Note{}, false
	}
	if err != nil {
		s.internalError(w, r, "load note", err)
		return db.Note{}, false
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(row.NotebookID.Bytes), action); !ok {
		return db.Note{}, false
	}
	return row, true
}

// UpdateNote implements PATCH /api/v1/notes/{id}.
func (s *Server) UpdateNote(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ UpdateNoteParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadNote(w, r, user, id, access.ActionEditNotes)
	if !ok {
		return
	}
	var req UpdateNoteRequest
	if !decodeJSONLimit(w, r, &req, maxNoteContentBytes+(64<<10)) {
		return
	}
	title, plain := row.Title, row.PlainText
	var content map[string]any
	if len(row.Content) > 0 {
		_ = json.Unmarshal(row.Content, &content)
	}
	if req.Title != nil {
		title = *req.Title
	}
	if req.PlainText != nil {
		plain = *req.PlainText
	}
	if req.Content != nil {
		content = *req.Content
	}
	raw, ok := validNoteFields(w, r, title, plain, content)
	if !ok {
		return
	}
	updated, err := s.queries.UpdateNote(r.Context(), db.UpdateNoteParams{
		ID: row.ID, Title: title, Content: raw, PlainText: plain,
	})
	if err != nil {
		s.internalError(w, r, "update note", err)
		return
	}
	// note_edited is debounced by the client's 1s autosave: one
	// PATCH per pause in typing, never one event per keystroke.
	logNoteEvent(r, s, user.ID, row.NotebookID, "note_edited", map[string]any{
		"note_id": row.ID.String(),
	})
	note, err := toAPINote(updated)
	if err != nil {
		s.internalError(w, r, "encode note", err)
		return
	}
	writeJSON(w, http.StatusOK, note)
}

// DeleteNote implements DELETE /api/v1/notes/{id}.
func (s *Server) DeleteNote(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ DeleteNoteParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadNote(w, r, user, id, access.ActionEditNotes)
	if !ok {
		return
	}
	if err := s.queries.DeleteNote(r.Context(), row.ID); err != nil {
		s.internalError(w, r, "delete note", err)
		return
	}
	if s.blobs != nil && row.AudioBlobKey.Valid && row.AudioBlobKey.String != "" {
		_ = s.blobs.Delete(r.Context(), row.AudioBlobKey.String)
	}
	w.WriteHeader(http.StatusNoContent)
}

func toAPIHighlight(row db.Highlight) (Highlight, error) {
	var anchor HighlightAnchor
	if len(row.Anchor) > 0 {
		if err := json.Unmarshal(row.Anchor, &anchor); err != nil {
			return Highlight{}, err
		}
	}
	out := Highlight{
		Id:        openapi_types.UUID(row.ID.Bytes),
		SourceId:  openapi_types.UUID(row.SourceID.Bytes),
		UserId:    openapi_types.UUID(row.UserID.Bytes),
		Color:     row.Color,
		Anchor:    anchor,
		Shared:    row.Shared,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
	if row.Note.Valid {
		note := row.Note.String
		out.Note = &note
	}
	return out, nil
}

func validAnchor(w http.ResponseWriter, r *http.Request, anchor HighlightAnchor) ([]byte, bool) {
	if strings.TrimSpace(anchor.Quote) == "" || utf8.RuneCountInString(anchor.Quote) > 10000 {
		WriteBadRequest(w, r, "anchor.quote must be 1-10000 characters")
		return nil, false
	}
	if anchor.Page < 0 || anchor.Page > 100000 {
		WriteBadRequest(w, r, "anchor.page is out of range")
		return nil, false
	}
	raw, err := json.Marshal(anchor)
	if err != nil || len(raw) > maxAnchorBytes {
		WriteBadRequest(w, r, "anchor is too large")
		return nil, false
	}
	return raw, true
}

func validHighlightFields(w http.ResponseWriter, r *http.Request, color string, note *string) bool {
	if color == "" || utf8.RuneCountInString(color) > maxHighlightColorLen {
		WriteBadRequest(w, r, "color must be 1-32 characters")
		return false
	}
	if note != nil && utf8.RuneCountInString(*note) > maxHighlightNoteChars {
		WriteBadRequest(w, r, "note must be at most 5000 characters")
		return false
	}
	return true
}

// ListHighlights implements GET /api/v1/sources/{id}/highlights
// (caller's own only).
func (s *Server) ListHighlights(w http.ResponseWriter, r *http.Request, id SourceID, params ListHighlightsParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListHighlightsBySourceForUserPage(r.Context(), db.ListHighlightsBySourceForUserPageParams{
		SourceID: src.ID, UserID: user.ID, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list highlights", err)
		return
	}
	items := make([]Highlight, 0, len(rows))
	for _, row := range rows {
		hl, err := toAPIHighlight(row)
		if err != nil {
			s.internalError(w, r, "encode highlight", err)
			return
		}
		items = append(items, hl)
	}
	writeJSON(w, http.StatusOK, HighlightListResponse{Items: items})
}

// ListNotebookHighlights implements
// GET /api/v1/notebooks/{id}/highlights (caller's own only, across
// every source in the notebook, newest first).
func (s *Server) ListNotebookHighlights(w http.ResponseWriter, r *http.Request, id NotebookID, params ListNotebookHighlightsParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionView); !ok {
		return
	}
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListHighlightsByNotebookForUserPage(r.Context(), db.ListHighlightsByNotebookForUserPageParams{
		NotebookID: pgtype.UUID{Bytes: id, Valid: true},
		UserID:     user.ID,
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		s.internalError(w, r, "list notebook highlights", err)
		return
	}
	items := make([]Highlight, 0, len(rows))
	for _, row := range rows {
		hl, err := toAPIHighlight(db.Highlight{
			ID: row.ID, SourceID: row.SourceID, UserID: row.UserID,
			Color: row.Color, Anchor: row.Anchor, Note: row.Note,
			Shared: row.Shared, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
		if err != nil {
			s.internalError(w, r, "encode highlight", err)
			return
		}
		title := row.SourceTitle
		hl.SourceTitle = &title
		items = append(items, hl)
	}
	writeJSON(w, http.StatusOK, HighlightListResponse{Items: items})
}

// CreateHighlight implements POST /api/v1/sources/{id}/highlights.
func (s *Server) CreateHighlight(w http.ResponseWriter, r *http.Request, id SourceID, _ CreateHighlightParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	src, ok := s.loadSource(w, r, user, id, access.ActionEditNotes)
	if !ok {
		return
	}
	var req CreateHighlightRequest
	if !decodeJSONLimit(w, r, &req, maxAnchorBytes+(16<<10)) {
		return
	}
	color := "crimson"
	if req.Color != nil && strings.TrimSpace(*req.Color) != "" {
		color = strings.TrimSpace(*req.Color)
	}
	if !validHighlightFields(w, r, color, req.Note) {
		return
	}
	raw, ok := validAnchor(w, r, req.Anchor)
	if !ok {
		return
	}
	shared := false
	if req.Shared != nil {
		shared = *req.Shared
	}
	var note pgtype.Text
	if req.Note != nil {
		note = pgtype.Text{String: *req.Note, Valid: true}
	}
	row, err := s.queries.CreateHighlight(r.Context(), db.CreateHighlightParams{
		SourceID: src.ID, UserID: user.ID, Color: color,
		Anchor: raw, Note: note, Shared: shared,
	})
	if err != nil {
		s.internalError(w, r, "create highlight", err)
		return
	}
	hl, err := toAPIHighlight(row)
	if err != nil {
		s.internalError(w, r, "encode highlight", err)
		return
	}
	writeJSON(w, http.StatusCreated, hl)
}

// loadOwnHighlight resolves a highlight the caller owns plus notebook
// access. Another user's highlight is 404 (personal data, no leak).
func (s *Server) loadOwnHighlight(w http.ResponseWriter, r *http.Request, user db.User, id openapi_types.UUID) (db.Highlight, bool) {
	row, err := s.queries.GetHighlight(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.UserID != user.ID) {
		WriteNotFound(w, r)
		return db.Highlight{}, false
	}
	if err != nil {
		s.internalError(w, r, "load highlight", err)
		return db.Highlight{}, false
	}
	src, err := s.queries.GetSource(r.Context(), row.SourceID)
	if err != nil {
		s.internalError(w, r, "load highlight source", err)
		return db.Highlight{}, false
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(src.NotebookID.Bytes), access.ActionEditNotes); !ok {
		return db.Highlight{}, false
	}
	return row, true
}

// UpdateHighlight implements PATCH /api/v1/highlights/{id}.
func (s *Server) UpdateHighlight(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ UpdateHighlightParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadOwnHighlight(w, r, user, id)
	if !ok {
		return
	}
	var req UpdateHighlightRequest
	if !decodeJSONLimit(w, r, &req, maxAnchorBytes+(16<<10)) {
		return
	}
	color, shared, note := row.Color, row.Shared, row.Note
	anchorRaw := row.Anchor
	if req.Color != nil {
		color = strings.TrimSpace(*req.Color)
	}
	if req.Shared != nil {
		shared = *req.Shared
	}
	if req.Note != nil {
		note = pgtype.Text{String: *req.Note, Valid: true}
	}
	var notePtr *string
	if note.Valid {
		notePtr = &note.String
	}
	if !validHighlightFields(w, r, color, notePtr) {
		return
	}
	if req.Anchor != nil {
		raw, ok := validAnchor(w, r, *req.Anchor)
		if !ok {
			return
		}
		anchorRaw = raw
	}
	updated, err := s.queries.UpdateHighlight(r.Context(), db.UpdateHighlightParams{
		ID: row.ID, Color: color, Anchor: anchorRaw, Note: note, Shared: shared,
	})
	if err != nil {
		s.internalError(w, r, "update highlight", err)
		return
	}
	hl, err := toAPIHighlight(updated)
	if err != nil {
		s.internalError(w, r, "encode highlight", err)
		return
	}
	writeJSON(w, http.StatusOK, hl)
}

// DeleteHighlight implements DELETE /api/v1/highlights/{id}.
func (s *Server) DeleteHighlight(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, _ DeleteHighlightParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	row, ok := s.loadOwnHighlight(w, r, user, id)
	if !ok {
		return
	}
	if err := s.queries.DeleteHighlight(r.Context(), row.ID); err != nil {
		s.internalError(w, r, "delete highlight", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
