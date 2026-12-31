// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/languages"
)

func toAPINotebook(nb db.Notebook, role access.Role) Notebook {
	out := Notebook{
		Id:             openapi_types.UUID(nb.ID.Bytes),
		OwnerId:        openapi_types.UUID(nb.OwnerID.Bytes),
		Title:          nb.Title,
		Instructions:   nb.Instructions,
		OutputLanguage: nb.OutputLanguage,
		AccessMode:     NotebookAccessMode(nb.AccessMode),
		Role:           NotebookRole(role),
		CreatedAt:      nb.CreatedAt.Time,
		UpdatedAt:      nb.UpdatedAt.Time,
	}
	if nb.ArchivedAt.Valid {
		t := nb.ArchivedAt.Time
		out.ArchivedAt = &t
	}
	return out
}

func validAccessMode(m string) bool { return m == "invite_only" || m == "link" }

// authorizeNotebook resolves access.Can for an action. No access row (or a
// nonexistent notebook) is a 404 with no existence leak; a role that lacks
// the action is a 403.
func (s *Server) authorizeNotebook(w http.ResponseWriter, r *http.Request, user db.User, id NotebookID, action access.Action) (access.Role, bool) {
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	allowed, role, err := access.Can(r.Context(), s.queries, user.ID, notebookID, action)
	if err != nil {
		s.internalError(w, r, "check notebook access", err)
		return "", false
	}
	if role == "" {
		WriteNotFound(w, r)
		return "", false
	}
	if !allowed {
		WriteForbidden(w, r, "your role on this notebook does not allow this action")
		return "", false
	}
	return role, true
}

// ListNotebooks implements GET /api/v1/notebooks.
func (s *Server) ListNotebooks(w http.ResponseWriter, r *http.Request, params ListNotebooksParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	// Role filter and role resolution happen in SQL, before
	// LIMIT/OFFSET (ListNotebooksForUserPage), so pages are never
	// short and there is no per-row role lookup.
	limit, offset := listPage32(params.Limit, params.Offset)
	rows, err := s.queries.ListNotebooksForUserPage(r.Context(), db.ListNotebooksForUserPageParams{
		UserID: user.ID, Limit: limit, Offset: offset,
	})
	if err != nil {
		s.internalError(w, r, "list notebooks", err)
		return
	}
	items := make([]Notebook, 0, len(rows))
	for _, row := range rows {
		role := access.Role(row.Role)
		if !access.Allowed(role, access.ActionView) {
			continue
		}
		items = append(items, toAPINotebook(db.Notebook{
			ID: row.ID, OwnerID: row.OwnerID, Title: row.Title,
			Instructions: row.Instructions, OutputLanguage: row.OutputLanguage,
			AccessMode: row.AccessMode, ArchivedAt: row.ArchivedAt,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		}, role))
	}
	writeJSON(w, http.StatusOK, NotebookListResponse{Items: items})
}

// CreateNotebook implements POST /api/v1/notebooks. The notebook and the
// owner access row are inserted in one transaction.
func (s *Server) CreateNotebook(w http.ResponseWriter, r *http.Request, _ CreateNotebookParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req CreateNotebookRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len(title) > 200 {
		WriteBadRequest(w, r, "title must be 1-200 characters")
		return
	}
	instructions := ""
	if req.Instructions != nil {
		instructions = *req.Instructions
	}
	if len(instructions) > 2000 {
		WriteBadRequest(w, r, "instructions must be at most 2000 characters")
		return
	}
	outputLanguage := "en"
	if req.OutputLanguage != nil && strings.TrimSpace(*req.OutputLanguage) != "" {
		code, ok := languages.Normalize(*req.OutputLanguage)
		if !ok {
			WriteBadRequest(w, r, "output_language must be one of: en, fr, es, pt, de, ar, hi, zh, yo, ig, ha")
			return
		}
		outputLanguage = code
	}
	accessMode := "invite_only"
	if req.AccessMode != nil {
		accessMode = string(*req.AccessMode)
	}
	if !validAccessMode(accessMode) {
		WriteBadRequest(w, r, "access_mode must be invite_only or link")
		return
	}
	if s.pool == nil {
		s.noDatabase(w, r)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		s.internalError(w, r, "begin create notebook", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)
	nb, err := q.CreateNotebook(r.Context(), db.CreateNotebookParams{
		OwnerID:        user.ID,
		Title:          title,
		Instructions:   instructions,
		OutputLanguage: outputLanguage,
		AccessMode:     accessMode,
	})
	if err != nil {
		s.internalError(w, r, "create notebook", err)
		return
	}
	if _, err := q.CreateNotebookAccess(r.Context(), db.CreateNotebookAccessParams{
		NotebookID: nb.ID,
		UserID:     user.ID,
		Role:       string(access.RoleOwner),
		AddedBy:    user.ID,
	}); err != nil {
		s.internalError(w, r, "create owner access", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.internalError(w, r, "commit create notebook", err)
		return
	}
	s.logEvent(r, user.ID, nb.ID, "notebook.created")
	writeJSON(w, http.StatusCreated, toAPINotebook(nb, access.RoleOwner))
}

// GetNotebook implements GET /api/v1/notebooks/{id}.
func (s *Server) GetNotebook(w http.ResponseWriter, r *http.Request, id NotebookID) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	role, ok := s.authorizeNotebook(w, r, user, id, access.ActionView)
	if !ok {
		return
	}
	nb, err := s.queries.GetNotebook(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "get notebook", err)
		return
	}
	writeJSON(w, http.StatusOK, toAPINotebook(nb, role))
}

// UpdateNotebook implements PATCH /api/v1/notebooks/{id}. Editing notebook
// settings requires manage_access (owner); members/recipients get 403.
func (s *Server) UpdateNotebook(w http.ResponseWriter, r *http.Request, id NotebookID, _ UpdateNotebookParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	role, ok := s.authorizeNotebook(w, r, user, id, access.ActionManageAccess)
	if !ok {
		return
	}
	var req UpdateNotebookRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	nb, err := s.queries.GetNotebook(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "get notebook", err)
		return
	}
	if req.Title != nil {
		nb.Title = strings.TrimSpace(*req.Title)
		if nb.Title == "" || len(nb.Title) > 200 {
			WriteBadRequest(w, r, "title must be 1-200 characters")
			return
		}
	}
	if req.Instructions != nil {
		nb.Instructions = *req.Instructions
		if len(nb.Instructions) > 2000 {
			WriteBadRequest(w, r, "instructions must be at most 2000 characters")
			return
		}
	}
	if req.OutputLanguage != nil {
		code, ok := languages.Normalize(*req.OutputLanguage)
		if !ok {
			WriteBadRequest(w, r, "output_language must be one of: en, fr, es, pt, de, ar, hi, zh, yo, ig, ha")
			return
		}
		nb.OutputLanguage = code
	}
	if req.AccessMode != nil {
		nb.AccessMode = string(*req.AccessMode)
		if !validAccessMode(nb.AccessMode) {
			WriteBadRequest(w, r, "access_mode must be invite_only or link")
			return
		}
	}
	updated, err := s.queries.UpdateNotebook(r.Context(), db.UpdateNotebookParams{
		ID:             nb.ID,
		Title:          nb.Title,
		Instructions:   nb.Instructions,
		OutputLanguage: nb.OutputLanguage,
		AccessMode:     nb.AccessMode,
		ArchivedAt:     nb.ArchivedAt,
	})
	if err != nil {
		s.internalError(w, r, "update notebook", err)
		return
	}
	writeJSON(w, http.StatusOK, toAPINotebook(updated, role))
}

// DeleteNotebook implements DELETE /api/v1/notebooks/{id} (owner only via
// manage_access; cascades per schema).
func (s *Server) DeleteNotebook(w http.ResponseWriter, r *http.Request, id NotebookID, _ DeleteNotebookParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionManageAccess); !ok {
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}
	// Collect blob keys before the cascade removes the rows:
	// source originals/extracted text and voice-note audio.
	blobKeys := []string{}
	if s.blobs != nil {
		if sources, err := s.queries.ListSourcesByNotebook(r.Context(), notebookID); err == nil {
			for _, src := range sources {
				blobKeys = append(blobKeys, src.BlobKey.String, src.ExtractedBlobKey.String)
			}
		}
		if notes, err := s.queries.ListNotesByNotebook(r.Context(), notebookID); err == nil {
			for _, note := range notes {
				blobKeys = append(blobKeys, note.AudioBlobKey.String)
			}
		}
		if captures, err := s.queries.ListCapturesByNotebook(r.Context(), notebookID); err == nil {
			for _, capRow := range captures {
				if pages, err := s.queries.ListCapturePagesByCapture(r.Context(), capRow.ID); err == nil {
					for _, page := range pages {
						blobKeys = append(blobKeys, page.BlobKey)
					}
				}
			}
		}
	}
	// Log before delete: events.notebook_id cascades, so log with the
	// notebook id in payload instead of the FK column.
	s.logEvent(r, user.ID, pgtype.UUID{}, "notebook.deleted")
	if err := s.queries.DeleteNotebook(r.Context(), notebookID); err != nil {
		s.internalError(w, r, "delete notebook", err)
		return
	}
	for _, key := range blobKeys {
		if key != "" {
			_ = s.blobs.Delete(r.Context(), key)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
