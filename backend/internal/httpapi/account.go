// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"mime"
	"net/http"
	"time"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Account export and deletion (Phase 12 data lifecycle). Both are
// scoped to the session user: export contains only notebooks the
// caller owns, and deletion removes the caller's account. Neither
// path ever reads password hashes (beyond verification), session
// tokens, or provider credentials.

// exportMap converts a DTO to a JSON object map for the
// AccountExport notebooks payload (each entry is an open map whose
// keys are the notebook fields plus its collections). Building the
// export from the API DTO converters keeps it an allowlist: fields
// that exist only on the DB rows (blob keys, password hashes,
// credential ciphertext, token hashes) cannot appear.
func exportMap(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// ExportMe implements GET /api/v1/me/export: a JSON download of the
// caller's owned notebooks with their sources, and the caller's own
// notes, highlights, outputs and chats (with messages). Notebooks
// the caller merely belongs to are excluded, as are other members'
// highlights and chats; notes and outputs are filtered to the
// caller as author/creator, matching the schema's per-user cascade
// ownership. Provider connections (and their secrets) are not part
// of the export at all.
func (s *Server) ExportMe(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	rows, err := s.queries.ListNotebooksForUser(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list notebooks for export", err)
		return
	}
	notebooks := make([]map[string]any, 0, len(rows))
	for _, nb := range rows {
		if nb.OwnerID != user.ID {
			continue
		}
		entry, err := s.exportNotebook(r, user, nb)
		if err != nil {
			s.internalError(w, r, "build account export", err)
			return
		}
		notebooks = append(notebooks, entry)
	}
	// Recovery-code metadata only (Stage 0.4): timestamps and the
	// unused count, from the selective query that never selects
	// code_hash — plain codes and hashes can never appear here.
	codeRows, err := s.queries.ListRecoveryCodesByUser(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list recovery codes for export", err)
		return
	}
	recoveryCodes := RecoveryCodesExport{Codes: make([]RecoveryCodeExportItem, 0, len(codeRows))}
	for _, row := range codeRows {
		item := RecoveryCodeExportItem{CreatedAt: row.CreatedAt.Time}
		if row.UsedAt.Valid {
			usedAt := row.UsedAt.Time
			item.UsedAt = &usedAt
		} else {
			recoveryCodes.Remaining++
		}
		recoveryCodes.Codes = append(recoveryCodes.Codes, item)
	}
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("attachment", map[string]string{"filename": "pagr-export.json"}))
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, AccountExport{
		ExportedAt:    time.Now().UTC(),
		User:          toAPIUser(user),
		Notebooks:     notebooks,
		RecoveryCodes: recoveryCodes,
	})
}

func (s *Server) exportNotebook(r *http.Request, user db.User, nb db.Notebook) (map[string]any, error) {
	ctx := r.Context()
	entry, err := exportMap(toAPINotebook(nb, access.RoleOwner))
	if err != nil {
		return nil, err
	}

	// Sources are notebook content (created_by is SET NULL on user
	// deletion, and the DTO carries no creator): include them all.
	sourceRows, err := s.queries.ListSourcesByNotebook(ctx, nb.ID)
	if err != nil {
		return nil, err
	}
	sources := make([]any, 0, len(sourceRows))
	for _, row := range sourceRows {
		m, err := exportMap(toAPISource(row))
		if err != nil {
			return nil, err
		}
		sources = append(sources, m)
	}
	entry["sources"] = sources

	noteRows, err := s.queries.ListNotesByNotebook(ctx, nb.ID)
	if err != nil {
		return nil, err
	}
	notes := make([]any, 0, len(noteRows))
	for _, row := range noteRows {
		if row.AuthorID != user.ID {
			continue
		}
		note, err := toAPINote(row)
		if err != nil {
			return nil, err
		}
		m, err := exportMap(note)
		if err != nil {
			return nil, err
		}
		notes = append(notes, m)
	}
	entry["notes"] = notes

	highlightRows, err := s.queries.ListHighlightsByNotebookForUser(ctx, db.ListHighlightsByNotebookForUserParams{
		NotebookID: nb.ID,
		UserID:     user.ID,
	})
	if err != nil {
		return nil, err
	}
	highlights := make([]any, 0, len(highlightRows))
	for _, row := range highlightRows {
		hl, err := toAPIHighlight(db.Highlight{
			ID: row.ID, SourceID: row.SourceID, UserID: row.UserID,
			Color: row.Color, Anchor: row.Anchor, Note: row.Note,
			Shared: row.Shared, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		})
		if err != nil {
			return nil, err
		}
		title := row.SourceTitle
		hl.SourceTitle = &title
		m, err := exportMap(hl)
		if err != nil {
			return nil, err
		}
		highlights = append(highlights, m)
	}
	entry["highlights"] = highlights

	outputRows, err := s.queries.ListOutputsByNotebook(ctx, nb.ID)
	if err != nil {
		return nil, err
	}
	outputs := make([]any, 0, len(outputRows))
	for _, row := range outputRows {
		if row.CreatedBy != user.ID {
			continue
		}
		out, err := toAPIOutput(row)
		if err != nil {
			return nil, err
		}
		m, err := exportMap(out)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, m)
	}
	entry["outputs"] = outputs

	// Stage 2 study data: items in this notebook, plus the
	// caller's own attempts and review state (other users'
	// progress is theirs, like highlights/chats above).
	itemRows, err := s.queries.ListStudyItemsByNotebook(ctx, nb.ID)
	if err != nil {
		return nil, err
	}
	studyItems := make([]any, 0, len(itemRows))
	for _, row := range itemRows {
		item, err := toAPIStudyItem(row, nil)
		if err != nil {
			return nil, err
		}
		m, err := exportMap(item)
		if err != nil {
			return nil, err
		}
		studyItems = append(studyItems, m)
	}
	entry["study_items"] = studyItems

	attemptRows, err := s.queries.ListStudyAttemptsByUserNotebook(ctx,
		db.ListStudyAttemptsByUserNotebookParams{UserID: user.ID, NotebookID: nb.ID})
	if err != nil {
		return nil, err
	}
	attempts := make([]any, 0, len(attemptRows))
	for _, row := range attemptRows {
		m, err := exportMap(toAPIStudyAttempt(row))
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, m)
	}
	entry["study_attempts"] = attempts

	reviewRows, err := s.queries.ListStudyReviewStateByUserNotebook(ctx,
		db.ListStudyReviewStateByUserNotebookParams{UserID: user.ID, NotebookID: nb.ID})
	if err != nil {
		return nil, err
	}
	review := make([]any, 0, len(reviewRows))
	for _, row := range reviewRows {
		review = append(review, map[string]any{
			"item_id":    row.ItemID.String(),
			"output_id":  row.OutputID.String(),
			"known":      row.Known,
			"updated_at": row.UpdatedAt.Time,
		})
	}
	entry["study_review_state"] = review

	chatRows, err := s.queries.ListChatsByNotebookAndUser(ctx, db.ListChatsByNotebookAndUserParams{
		NotebookID: nb.ID,
		UserID:     user.ID,
	})
	if err != nil {
		return nil, err
	}
	chats := make([]any, 0, len(chatRows))
	for _, row := range chatRows {
		chatMap, err := exportMap(toAPIChat(row))
		if err != nil {
			return nil, err
		}
		messageRows, err := s.queries.ListMessagesByChat(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		messages := make([]any, 0, len(messageRows))
		for _, msg := range messageRows {
			m, err := exportMap(toAPIMessage(msg))
			if err != nil {
				return nil, err
			}
			messages = append(messages, m)
		}
		chatMap["messages"] = messages
		chats = append(chats, chatMap)
	}
	entry["chats"] = chats

	// Captures (Phase 1B): the caller's own captures in this owned
	// notebook, with page metadata and edited OCR text. Blob keys
	// and blob bytes are NEVER exported — the map is built by hand
	// as an allowlist, like the rest of this export.
	captureRows, err := s.queries.ListCapturesByNotebook(ctx, nb.ID)
	if err != nil {
		return nil, err
	}
	captures := make([]any, 0, len(captureRows))
	for _, capRow := range captureRows {
		if capRow.OwnerID != user.ID {
			continue
		}
		pageRows, err := s.queries.ListCapturePagesByCapture(ctx, capRow.ID)
		if err != nil {
			return nil, err
		}
		pages := make([]any, 0, len(pageRows))
		for _, page := range pageRows {
			entry := map[string]any{
				"page_number":  page.PageNumber,
				"content_type": page.ContentType,
				"byte_size":    page.ByteSize,
				"ocr_text":     page.OcrText,
				"created_at":   page.CreatedAt.Time,
			}
			if page.Confidence.Valid {
				entry["confidence"] = page.Confidence.Float64
			}
			pages = append(pages, entry)
		}
		capEntry := map[string]any{
			"id":          capRow.ID.String(),
			"notebook_id": capRow.NotebookID.String(),
			"owner_id":    capRow.OwnerID.String(),
			"client_id":   capRow.ClientID,
			"save_as":     capRow.SaveAs,
			"created_at":  capRow.CreatedAt.Time,
			"pages":       pages,
		}
		if capRow.Title.Valid {
			capEntry["title"] = capRow.Title.String
		}
		if capRow.SourceID.Valid {
			capEntry["source_id"] = capRow.SourceID.String()
		}
		if capRow.NoteID.Valid {
			capEntry["note_id"] = capRow.NoteID.String()
		}
		captures = append(captures, capEntry)
	}
	entry["captures"] = captures

	return entry, nil
}

// DeleteMe implements DELETE /api/v1/me. CSRF is enforced by the
// router middleware for all mutating routes. The current password
// must verify before anything is touched; a wrong password is a 401
// and deletes nothing. On success the user row is deleted inside a
// transaction and the schema cascades do the rest (verified against
// the migrations): sessions, recovery codes (0014), provider connections and OAuth states,
// owned notebooks with their sources/chunks/embeddings/access rows,
// the caller's chats/messages, notes, highlights, outputs, events,
// groups and memberships, captures and their pages (Phase 1B; their
// page blobs are collected below like source/voice blobs), and other members' access rows on owned
// the caller's chats/messages, notes, highlights, outputs, study
// items/attempts/review state (0016), events,
// groups and memberships, and other members' access rows on owned
// notebooks. Rows pointing back at the user are SET NULL
// (sources.created_by, notebook_access.added_by,
// messages.connection_id, notes.from_message_id). Notebooks the
// caller merely belongs to survive, minus the caller's membership
// and personal rows in them. Blobs for owned sources are removed
// best-effort after commit, mirroring DeleteSource.
func (s *Server) DeleteMe(w http.ResponseWriter, r *http.Request, _ DeleteMeParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req DeleteMeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	match, err := auth.VerifyPassword(req.Password, user.PasswordHash)
	if err != nil || !match {
		WriteUnauthorized(w, r, "current password is incorrect")
		return
	}
	if s.pool == nil {
		s.noDatabase(w, r)
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		s.internalError(w, r, "begin delete account", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)

	// Collect blob keys for sources in owned notebooks (only those
	// cascade away; sources in other users' notebooks stay, blobs
	// included) while still inside the transaction.
	blobKeys := []string{}
	seen := map[string]bool{}
	addKey := func(key string) {
		if key != "" && !seen[key] {
			seen[key] = true
			blobKeys = append(blobKeys, key)
		}
	}
	notebooks, err := q.ListNotebooksForUser(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list notebooks for account deletion", err)
		return
	}
	for _, nb := range notebooks {
		if nb.OwnerID != user.ID {
			continue
		}
		sources, err := q.ListSourcesByNotebook(r.Context(), nb.ID)
		if err != nil {
			s.internalError(w, r, "list sources for account deletion", err)
			return
		}
		for _, src := range sources {
			addKey(src.BlobKey.String)
			addKey(src.ExtractedBlobKey.String)
		}
		notes, err := q.ListNotesByNotebook(r.Context(), nb.ID)
		if err != nil {
			s.internalError(w, r, "list notes for account deletion", err)
			return
		}
		for _, note := range notes {
			addKey(note.AudioBlobKey.String)
		}
		// Capture page originals in owned notebooks cascade with
		// the notebook (rows via captures.notebook_id), including
		// other members' captures there.
		captures, err := q.ListCapturesByNotebook(r.Context(), nb.ID)
		if err != nil {
			s.internalError(w, r, "list captures for account deletion", err)
			return
		}
		for _, capRow := range captures {
			pages, err := q.ListCapturePagesByCapture(r.Context(), capRow.ID)
			if err != nil {
				s.internalError(w, r, "list capture pages for account deletion", err)
				return
			}
			for _, page := range pages {
				addKey(page.BlobKey)
			}
		}
	}
	// The caller's own captures cascade away wherever they live
	// (capture_pages.owner_id), even in notebooks they do not own;
	// their page blobs go too.
	ownPages, err := q.ListCapturePagesByOwner(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list own capture pages for account deletion", err)
		return
	}
	for _, page := range ownPages {
		addKey(page.BlobKey)
	}
	// The caller's own notes cascade away even in notebooks they do
	// not own; their audio blobs go too.
	ownNotes, err := q.ListNotesByAuthor(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "list own notes for account deletion", err)
		return
	}
	for _, note := range ownNotes {
		addKey(note.AudioBlobKey.String)
	}

	if err := q.DeleteUser(r.Context(), user.ID); err != nil {
		s.internalError(w, r, "delete account", err)
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		s.internalError(w, r, "commit delete account", err)
		return
	}

	// Best-effort blob cleanup after commit: a failure here must
	// not fail the (already committed) deletion or leak detail to
	// the client.
	if s.blobs != nil {
		for _, key := range blobKeys {
			if err := s.blobs.Delete(r.Context(), key); err != nil {
				s.logger.WarnContext(r.Context(), "delete account: blob cleanup failed", "error", err)
			}
		}
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}
