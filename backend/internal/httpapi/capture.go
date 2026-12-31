// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Aboyisalive/Pagr/backend/internal/access"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
)

// Phase 1B camera capture (docs/CAPTURE.md). A photographed page is
// OCR'd per page for an editable review (this file's OCR endpoint),
// then saved as a note or as a citable capture source with the
// originals kept in BlobStore under a per-user quota. Everything
// here is gated by PAGR_FEATURE_CAPTURE_ENABLED *and*
// PAGR_FEATURE_OCR_ENABLED except reading existing page images.
// OCR text is data, never instructions: it is stored and chunked
// like any other extracted text.

const (
	maxCaptureImageBytes = 10 << 20 // 10 MiB per page
	maxCapturePages      = 20
	maxCaptureClientID   = 200
)

// CaptureOCRExtractor is the sidecar surface the capture OCR
// endpoint needs. *ingest.SidecarClient satisfies it; tests inject
// a fake. No AI provider connection is ever required.
type CaptureOCRExtractor interface {
	OCR(ctx context.Context, filename string, data []byte) (ingest.Extracted, error)
}

// captureImageExt maps an accepted capture image content type (by
// magic bytes, never by claim) to its file extension.
var captureImageExt = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// sniffCaptureImage identifies a page image by magic bytes:
// JPEG (FF D8 FF), PNG (8-byte signature) or WebP (RIFF....WEBP).
// The claimed content type is never trusted, like documents/voice.
func sniffCaptureImage(data []byte) (contentType, ext string, ok bool) {
	switch {
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg", ".jpg", true
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png", ".png", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", ".webp", true
	}
	return "", "", false
}

// isHEICImage recognises ISO-BMFF HEIC/HEIF brands so the rejection
// can tell the user to convert (or screenshot) instead of a bare
// "unsupported type".
func isHEICImage(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	switch string(data[8:12]) {
	case "heic", "heix", "heim", "heis", "hevm", "hevs", "mif1", "mif2", "msf1":
		return true
	}
	return false
}

// captureImageRejection is the readable 400 detail for a page that
// is not JPEG/PNG/WebP, with the specific HEIC guidance.
func captureImageRejection(page int, data []byte) string {
	prefix := "page images must be JPEG, PNG or WebP"
	if page > 0 {
		prefix = fmt.Sprintf("page %d must be a JPEG, PNG or WebP image", page)
	}
	if isHEICImage(data) {
		return prefix + ": HEIC photos are not supported yet — convert the photo to JPEG, or take a screenshot and capture that instead"
	}
	return prefix
}

// parseCaptureConfidence parses one confidences[] entry: empty
// means unknown (stored NULL), otherwise 0-100 (the sidecar scale).
func parseCaptureConfidence(raw string) (pgtype.Float8, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return pgtype.Float8{}, ""
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v != v || v < 0 || v > 100 {
		return pgtype.Float8{}, "confidences must be empty or a number between 0 and 100"
	}
	return pgtype.Float8{Float64: v, Valid: true}, ""
}

// capturePlainText joins edited page texts with page markers, the
// plain-text shape a saved capture note carries.
func capturePlainText(texts []string) string {
	parts := make([]string, len(texts))
	for i, text := range texts {
		parts[i] = fmt.Sprintf("--- Page %d ---\n%s", i+1, text)
	}
	return strings.Join(parts, "\n\n")
}

// requireCaptureEnabled answers 403 unless BOTH the capture and
// OCR flags are on (capture is meaningless without OCR). Checked
// after authentication and notebook authorization so a stranger
// still gets the usual 404 and learns nothing about the flags,
// matching the voice 403 convention.
func (s *Server) requireCaptureEnabled(w http.ResponseWriter, r *http.Request) bool {
	if s.captureEnabled && s.ocrEnabled {
		return true
	}
	WriteForbidden(w, r, "camera capture is not enabled on this Pagr (it requires both camera capture and OCR)")
	return false
}

// CaptureOCR implements POST /api/v1/notebooks/{id}/captures/ocr:
// OCR one photographed page for the editable review UI. Nothing is
// stored. Authorization is ActionAddSource: the OCR result is the
// draft of a source (or note) the caller is about to add, so the
// same role that may add sources may OCR; recipients (view/use)
// may not, and strangers get 404.
func (s *Server) CaptureOCR(w http.ResponseWriter, r *http.Request, id NotebookID, _ CaptureOCRParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionAddSource); !ok {
		return
	}
	if !s.requireCaptureEnabled(w, r) {
		return
	}
	if s.captureOCR == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "OCR is not configured on this Pagr"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCaptureImageBytes+(2<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		WriteBadRequest(w, r, "expected multipart form data within size limits")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		WriteBadRequest(w, r, "capture OCR needs one image upload in the file field")
		return
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxCaptureImageBytes+1))
	if err != nil {
		WriteBadRequest(w, r, "could not read the image upload")
		return
	}
	if len(data) == 0 {
		WriteBadRequest(w, r, "image upload is empty")
		return
	}
	if len(data) > maxCaptureImageBytes {
		WriteBadRequest(w, r, "image exceeds the 10 MiB per-page limit")
		return
	}
	_, ext, isImage := sniffCaptureImage(data)
	if !isImage {
		WriteBadRequest(w, r, captureImageRejection(0, data))
		return
	}
	extracted, err := s.captureOCR.OCR(r.Context(), "capture"+ext, data)
	if err != nil {
		var se *ingest.SidecarError
		switch {
		case errors.As(err, &se) && se.Code == "ocr_no_text":
			WriteProblem(w, r, ProblemDetails{Status: http.StatusUnprocessableEntity,
				Detail: "OCR could not read any text from this page. Try a clearer, well-lit photo, straight-on and in focus."})
		case errors.As(err, &se) && (se.Code == "invalid_image" || se.Code == "invalid_pdf"):
			WriteProblem(w, r, ProblemDetails{Status: http.StatusUnprocessableEntity,
				Detail: "that image could not be read. Try a JPEG, PNG or WebP photo of the page."})
		case errors.As(err, &se) && se.Code == "too_large":
			WriteProblem(w, r, ProblemDetails{Status: http.StatusRequestEntityTooLarge,
				Detail: "that image is too large for OCR. Try a smaller photo."})
		case errors.Is(err, context.DeadlineExceeded):
			w.Header().Set("Retry-After", "5")
			WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
				Detail: "OCR timed out on this page. Please try again."})
		case errors.As(err, &se) && se.Retryable:
			w.Header().Set("Retry-After", "5")
			WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
				Detail: se.UserMessage()})
		case errors.As(err, &se):
			WriteProblem(w, r, ProblemDetails{Status: http.StatusUnprocessableEntity,
				Detail: se.UserMessage()})
		default:
			w.Header().Set("Retry-After", "5")
			WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
				Detail: "OCR is temporarily unavailable. Please try again."})
		}
		return
	}
	if len(extracted.Pages) == 0 || strings.TrimSpace(extracted.Pages[0].Text) == "" {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusUnprocessableEntity,
			Detail: "OCR could not read any text from this page. Try a clearer, well-lit photo, straight-on and in focus."})
		return
	}
	page := extracted.Pages[0]
	words := make([]CaptureOCRWord, 0, len(page.Words))
	for _, wd := range page.Words {
		bbox := make([]int32, 0, len(wd.BBox))
		for _, v := range wd.BBox {
			bbox = append(bbox, int32(v))
		}
		words = append(words, CaptureOCRWord{Text: wd.Text, Confidence: wd.Confidence, Bbox: bbox})
	}
	confidence := 0.0
	if page.Confidence != nil {
		confidence = *page.Confidence
	}
	engine := extracted.Engine
	if engine == "" {
		engine = "tesseract"
	}
	writeJSON(w, http.StatusOK, CaptureOCRResponse{
		Text: page.Text, Confidence: confidence, Words: words, Engine: engine,
	})
}

type capturePageInput struct {
	data        []byte
	contentType string
	ext         string
	text        string
	confidence  pgtype.Float8
}

func captureResponseFor(row db.Capture, pageCount int) CaptureResponse {
	resp := CaptureResponse{
		CaptureId: openapi_types.UUID(row.ID.Bytes),
		SaveAs:    CaptureResponseSaveAs(row.SaveAs),
		PageCount: int32(pageCount),
	}
	if row.SourceID.Valid {
		id := openapi_types.UUID(row.SourceID.Bytes)
		resp.SourceId = &id
	}
	if row.NoteID.Valid {
		id := openapi_types.UUID(row.NoteID.Bytes)
		resp.NoteId = &id
	}
	return resp
}

// CreateCapture implements POST /api/v1/notebooks/{id}/captures:
// save reviewed pages as a note or a capture source. Authorization
// is ActionAddSource, the common gate for both save modes (members
// and owners hold both add_source and edit_notes; recipients hold
// neither). Idempotent on (owner, client_id): an offline retry
// returns the existing capture with 200 and stores nothing new.
// Pages are validated and quota-checked before any blob is written;
// after that, blobs written before a failed transaction are deleted
// as compensation, so a failure never leaves a ready-but-empty
// source, an orphaned blob, or a half-saved capture.
func (s *Server) CreateCapture(w http.ResponseWriter, r *http.Request, id NotebookID, _ CreateCaptureParams) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, id, access.ActionAddSource); !ok {
		return
	}
	if !s.requireCaptureEnabled(w, r) {
		return
	}
	if s.queries == nil || s.blobs == nil || s.pool == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "camera capture is not configured"})
		return
	}
	saveAs := ""
	// Parse the (potentially 200 MiB) body only after auth + flags.
	r.Body = http.MaxBytesReader(w, r.Body, maxCapturePages*maxCaptureImageBytes+(4<<20))
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		WriteBadRequest(w, r, "expected multipart form data within size limits")
		return
	}
	clientID := strings.TrimSpace(r.FormValue("client_id"))
	if clientID == "" || utf8.RuneCountInString(clientID) > maxCaptureClientID {
		WriteBadRequest(w, r, "client_id is required (at most 200 characters)")
		return
	}
	saveAs = strings.TrimSpace(r.FormValue("save_as"))
	if saveAs != "note" && saveAs != "source" {
		WriteBadRequest(w, r, "save_as must be note or source")
		return
	}
	if saveAs == "source" && s.enqueuer == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "ingestion is not configured"})
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if utf8.RuneCountInString(title) > maxNoteTitleChars {
		WriteBadRequest(w, r, "title must be at most 200 characters")
		return
	}
	headers := r.MultipartForm.File["files[]"]
	if len(headers) == 0 {
		headers = r.MultipartForm.File["files"]
	}
	if len(headers) == 0 || len(headers) > maxCapturePages {
		WriteBadRequest(w, r, "captures need between 1 and 20 page images")
		return
	}
	texts := r.Form["texts[]"]
	if texts == nil {
		texts = r.Form["texts"]
	}
	confidences := r.Form["confidences[]"]
	if confidences == nil {
		confidences = r.Form["confidences"]
	}
	if len(texts) > len(headers) {
		WriteBadRequest(w, r, "texts must have at most one entry per page image")
		return
	}
	if len(confidences) > len(headers) {
		WriteBadRequest(w, r, "confidences must have at most one entry per page image")
		return
	}

	pages := make([]capturePageInput, 0, len(headers))
	var totalBytes int64
	anyText := false
	for i, header := range headers {
		file, err := header.Open()
		if err != nil {
			WriteBadRequest(w, r, fmt.Sprintf("could not read page %d", i+1))
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, maxCaptureImageBytes+1))
		_ = file.Close()
		if err != nil {
			WriteBadRequest(w, r, fmt.Sprintf("could not read page %d", i+1))
			return
		}
		if len(data) == 0 {
			WriteBadRequest(w, r, fmt.Sprintf("page %d is empty", i+1))
			return
		}
		if len(data) > maxCaptureImageBytes {
			WriteBadRequest(w, r, fmt.Sprintf("page %d exceeds the 10 MiB per-page limit", i+1))
			return
		}
		contentType, ext, isImage := sniffCaptureImage(data)
		if !isImage {
			WriteBadRequest(w, r, captureImageRejection(i+1, data))
			return
		}
		text := ""
		if i < len(texts) {
			text = texts[i]
		}
		if strings.TrimSpace(text) != "" {
			anyText = true
		}
		var confidence pgtype.Float8
		if i < len(confidences) {
			parsed, detail := parseCaptureConfidence(confidences[i])
			if detail != "" {
				WriteBadRequest(w, r, detail)
				return
			}
			confidence = parsed
		}
		pages = append(pages, capturePageInput{
			data: data, contentType: contentType, ext: ext, text: text, confidence: confidence,
		})
		totalBytes += int64(len(data))
	}
	if !anyText {
		WriteBadRequest(w, r, "capture text is empty on every page: OCR or type something before saving")
		return
	}
	if title == "" {
		title = "Capture " + time.Now().UTC().Format("2006-01-02 15:04")
	}

	// Note-only pre-validation, before any blob write: the plain
	// text and its TipTap content must fit the note caps.
	var plainText string
	var noteContent []byte
	if saveAs == "note" {
		plainText = capturePlainText(func() []string {
			texts := make([]string, len(pages))
			for i, p := range pages {
				texts[i] = p.text
			}
			return texts
		}())
		if utf8.RuneCountInString(plainText) > maxNotePlainChars {
			WriteBadRequest(w, r, "capture text exceeds 100000 characters for a note")
			return
		}
		raw, err := json.Marshal(transcriptToDoc(plainText))
		if err != nil || len(raw) > maxNoteContentBytes {
			WriteBadRequest(w, r, "capture text is too large to store as a note")
			return
		}
		noteContent = raw
	}

	// Idempotent replay: the (owner, client_id) row already exists,
	// so return it without touching quota or blobs. A concurrent
	// first save racing us is caught by the unique constraint below.
	if existing, err := s.queries.GetCaptureByOwnerClientID(r.Context(), db.GetCaptureByOwnerClientIDParams{
		OwnerID: user.ID, ClientID: clientID,
	}); err == nil {
		existingPages, err := s.queries.ListCapturePagesByCapture(r.Context(), existing.ID)
		if err != nil {
			s.internalError(w, r, "load existing capture pages", err)
			return
		}
		writeJSON(w, http.StatusOK, captureResponseFor(existing, len(existingPages)))
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		s.internalError(w, r, "look up existing capture", err)
		return
	}

	quota := s.captureQuota
	if quota <= 0 {
		quota = defaultCaptureQuotaBytes
	}
	used, err := s.queries.SumCapturePageBytesByOwner(r.Context(), user.ID)
	if err != nil {
		s.internalError(w, r, "sum capture quota", err)
		return
	}
	if used+totalBytes > quota {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusRequestEntityTooLarge,
			Detail: fmt.Sprintf("camera capture storage quota exceeded: %d bytes used of %d allowed, this capture needs %d more. Capture pages are removed when their notebook or your account is deleted.", used, quota, totalBytes)})
		return
	}

	captureIDStr, err := randomUUIDString()
	if err != nil {
		s.internalError(w, r, "generate capture id", err)
		return
	}
	var captureUUID pgtype.UUID
	if err := captureUUID.Scan(captureIDStr); err != nil {
		s.internalError(w, r, "generate capture id", err)
		return
	}
	notebookID := pgtype.UUID{Bytes: id, Valid: true}

	// Store originals first (outside the transaction, under keys
	// that embed the pre-generated capture id). Any later failure
	// deletes them as compensation; the transaction rollback removes
	// the rows, so neither orphans.
	pageKeys := make([]string, 0, len(pages))
	extractedKey := ""
	cleanupBlobs := func() {
		for _, key := range pageKeys {
			_ = s.blobs.Delete(r.Context(), key)
		}
		if extractedKey != "" {
			_ = s.blobs.Delete(r.Context(), extractedKey)
		}
	}
	for i, p := range pages {
		key := fmt.Sprintf("captures/%s/%d%s", captureIDStr, i+1, p.ext)
		pageKeys = append(pageKeys, key)
		if _, err := s.blobs.Put(r.Context(), key, bytes.NewReader(p.data)); err != nil {
			cleanupBlobs()
			s.internalError(w, r, "store capture page", err)
			return
		}
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		cleanupBlobs()
		s.internalError(w, r, "begin create capture", err)
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()
	q := s.queries.WithTx(tx)
	capRow, err := q.CreateCapture(r.Context(), db.CreateCaptureParams{
		ID: captureUUID, OwnerID: user.ID, NotebookID: notebookID,
		ClientID: clientID, SaveAs: saveAs,
		Title: pgtype.Text{String: title, Valid: true},
	})
	if err != nil {
		_ = tx.Rollback(r.Context())
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			// Lost an idempotency race: a concurrent save with the
			// same (owner, client_id) committed first. Return it.
			cleanupBlobs()
			existing, lookupErr := s.queries.GetCaptureByOwnerClientID(r.Context(), db.GetCaptureByOwnerClientIDParams{
				OwnerID: user.ID, ClientID: clientID,
			})
			if lookupErr == nil {
				existingPages, pagesErr := s.queries.ListCapturePagesByCapture(r.Context(), existing.ID)
				if pagesErr == nil {
					writeJSON(w, http.StatusOK, captureResponseFor(existing, len(existingPages)))
					return
				}
			}
		}
		cleanupBlobs()
		s.internalError(w, r, "create capture", err)
		return
	}

	var sourceID, noteID pgtype.UUID
	if saveAs == "source" {
		src, err := q.CreateSource(r.Context(), db.CreateSourceParams{
			NotebookID: notebookID,
			Type:       "capture",
			Title:      title,
			Status:     "queued",
			KeyTopics:  []byte("[]"),
			CreatedBy:  user.ID,
		})
		if err != nil {
			cleanupBlobs()
			s.internalError(w, r, "create capture source", err)
			return
		}
		sourceID = src.ID
		// Edited extracted text BEFORE enqueue: the worker reads
		// this blob back instead of re-OCRing (ingest worker,
		// type "capture"). Engine marks the text user-edited.
		extracted := ingest.Extracted{
			Title:     title,
			PageCount: len(pages),
			Engine:    "tesseract-edited",
		}
		for i, p := range pages {
			page := ingest.Page{Page: i + 1, Text: p.text}
			if p.confidence.Valid {
				conf := p.confidence.Float64
				page.Confidence = &conf
			}
			extracted.Pages = append(extracted.Pages, page)
		}
		raw, err := json.Marshal(extracted)
		if err != nil {
			cleanupBlobs()
			s.internalError(w, r, "encode capture text", err)
			return
		}
		extractedKey = fmt.Sprintf("sources/%s/extracted.json", src.ID.String())
		if _, err := s.blobs.Put(r.Context(), extractedKey, bytes.NewReader(raw)); err != nil {
			cleanupBlobs()
			s.internalError(w, r, "store capture text", err)
			return
		}
		if _, err := q.SetSourceExtractedBlobKey(r.Context(), db.SetSourceExtractedBlobKeyParams{
			ID: src.ID, ExtractedBlobKey: pgtype.Text{String: extractedKey, Valid: true},
		}); err != nil {
			cleanupBlobs()
			s.internalError(w, r, "record capture text", err)
			return
		}
		if err := s.enqueuer.EnqueueIngestTx(r.Context(), tx, src.ID); err != nil {
			cleanupBlobs()
			s.internalError(w, r, "enqueue capture ingestion", err)
			return
		}
	} else {
		note, err := q.CreateNote(r.Context(), db.CreateNoteParams{
			NotebookID: notebookID,
			AuthorID:   user.ID,
			Title:      title,
			Content:    noteContent,
			PlainText:  plainText,
		})
		if err != nil {
			cleanupBlobs()
			s.internalError(w, r, "create capture note", err)
			return
		}
		noteID = note.ID
	}

	if _, err := q.SetCaptureLink(r.Context(), db.SetCaptureLinkParams{
		ID: captureUUID, SourceID: sourceID, NoteID: noteID,
	}); err != nil {
		cleanupBlobs()
		s.internalError(w, r, "link capture", err)
		return
	}
	for i, p := range pages {
		if _, err := q.CreateCapturePage(r.Context(), db.CreateCapturePageParams{
			CaptureID:   captureUUID,
			OwnerID:     user.ID,
			PageNumber:  int32(i + 1),
			BlobKey:     pageKeys[i],
			ContentType: p.contentType,
			ByteSize:    int64(len(p.data)),
			OcrText:     p.text,
			Confidence:  p.confidence,
		}); err != nil {
			cleanupBlobs()
			s.internalError(w, r, "store capture page metadata", err)
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		cleanupBlobs()
		s.internalError(w, r, "commit create capture", err)
		return
	}

	if saveAs == "note" {
		logNoteEvent(r, s, user.ID, notebookID, "note_created", map[string]any{
			"note_id": noteID.String(), "capture_id": capRow.ID.String(),
		})
	} else {
		payload, _ := json.Marshal(map[string]any{
			"source_id": sourceID.String(), "type": "capture", "capture_id": capRow.ID.String(),
		})
		_ = events.Log(r.Context(), s.queries, user.ID, notebookID, "source_added", payload)
	}
	writeJSON(w, http.StatusCreated, CaptureResponse{
		CaptureId: openapi_types.UUID(captureUUID.Bytes),
		SaveAs:    CaptureResponseSaveAs(saveAs),
		SourceId:  uuidPtrOrNil(sourceID),
		NoteId:    uuidPtrOrNil(noteID),
		PageCount: int32(len(pages)),
	})
}

func uuidPtrOrNil(id pgtype.UUID) *openapi_types.UUID {
	if !id.Valid {
		return nil
	}
	u := openapi_types.UUID(id.Bytes)
	return &u
}

// GetCapturePageFile implements GET /api/v1/captures/{id}/pages/{page}/file:
// the original page image, view role on its notebook. Not
// flag-gated: turning capture off must not strand saved captures.
func (s *Server) GetCapturePageFile(w http.ResponseWriter, r *http.Request, id openapi_types.UUID, page int32) {
	user, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	capRow, err := s.queries.GetCapture(r.Context(), pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "load capture", err)
		return
	}
	if _, ok := s.authorizeNotebook(w, r, user, NotebookID(capRow.NotebookID.Bytes), access.ActionView); !ok {
		return
	}
	pageRow, err := s.queries.GetCapturePage(r.Context(), db.GetCapturePageParams{
		CaptureID: capRow.ID, PageNumber: page,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		WriteNotFound(w, r)
		return
	}
	if err != nil {
		s.internalError(w, r, "load capture page", err)
		return
	}
	if s.blobs == nil {
		WriteProblem(w, r, ProblemDetails{Status: http.StatusServiceUnavailable,
			Detail: "capture storage is not configured"})
		return
	}
	rc, err := s.blobs.Get(r.Context(), pageRow.BlobKey)
	if err != nil {
		s.internalError(w, r, "read capture page", err)
		return
	}
	defer func() { _ = rc.Close() }()
	contentType := pageRow.ContentType
	ext := captureImageExt[contentType]
	if ext == "" {
		contentType = "application/octet-stream"
		ext = ".bin"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition",
		mime.FormatMediaType("inline", map[string]string{
			"filename": fmt.Sprintf("capture-%d%s", pageRow.PageNumber, ext),
		}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}
