// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	pgvector "github.com/pgvector/pgvector-go"
	"github.com/riverqueue/river"

	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// Store is the sqlc surface ingestion needs. *db.Queries satisfies it.
// ReplaceSourceChunks is the atomic parent+child replacement (one
// transaction in the db layer); the individual chunk insert/delete
// queries are intentionally not part of this surface.
type Store interface {
	GetSource(ctx context.Context, id pgtype.UUID) (db.Source, error)
	UpdateSourceStatus(ctx context.Context, arg db.UpdateSourceStatusParams) (db.Source, error)
	ReplaceSourceChunks(ctx context.Context, arg db.ReplaceSourceChunksParams) error
	SetSourceSummary(ctx context.Context, arg db.SetSourceSummaryParams) (db.Source, error)
	GetNotebook(ctx context.Context, id pgtype.UUID) (db.Notebook, error)
	GetUser(ctx context.Context, id pgtype.UUID) (db.User, error)
	CreateEvent(ctx context.Context, arg db.CreateEventParams) (db.Event, error)
}

// ProviderResolver resolves a user's default connection for summarize.
// Implemented by an adapter over providers.ConnectionService in main.
type ProviderResolver interface {
	ResolveDefault(ctx context.Context, userID pgtype.UUID) (providers.Provider, string, error)
}

// Enqueuer enqueues follow-up jobs (auto-summarize, OCR). River client
// in production; nil disables auto-summarize enqueueing and the OCR
// reroute for scanned PDFs.
type Enqueuer interface {
	EnqueueSummarize(ctx context.Context, sourceID, userID pgtype.UUID) error
	EnqueueOCR(ctx context.Context, sourceID pgtype.UUID) error
}

// Service runs ingestion and summarisation logic; River workers wrap it.
type Service struct {
	Store    Store
	Blobs    blobstore.BlobStore
	Sidecar  Extractor
	Resolver ProviderResolver
	Enqueuer Enqueuer
	// OCREnabled (PAGR_FEATURE_OCR_ENABLED) reroutes scanned PDFs to
	// the OCR queue instead of failing them visibly. Default false.
	OCREnabled bool
	Logger     *slog.Logger
}

func (s *Service) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// IngestArgs is the River job payload for IngestSource.
type IngestArgs struct {
	SourceID string `json:"source_id"`
}

func (IngestArgs) Kind() string { return "ingest_source" }

// SummarizeArgs is the River job payload for SummarizeSource.
type SummarizeArgs struct {
	SourceID string `json:"source_id"`
	UserID   string `json:"user_id"`
}

func (SummarizeArgs) Kind() string { return "summarize_source" }

func parseUUID(s string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		return id, fmt.Errorf("ingest: bad uuid %q: %w", s, err)
	}
	return id, nil
}

// Ingest runs one source through extract -> chunk -> embed -> ready.
// Retryable failures return an error for River to retry (the row stays
// processing); non-retryable failures mark the row failed and return
// river.JobCancel so no retry happens. On the final attempt River
// discards the job; MarkFailedOnDiscard is handled by the worker wrapper
// checking job attempt.
// beginIngest loads a source and marks it processing (clearing any
// prior error). done is true when the source is already ready and the
// caller must return nil without further work.
func (s *Service) beginIngest(ctx context.Context, sourceID pgtype.UUID) (src db.Source, done bool, err error) {
	src, err = s.Store.GetSource(ctx, sourceID)
	if err != nil {
		return db.Source{}, false, river.JobCancel(fmt.Errorf("ingest: load source: %w", err))
	}
	if src.Status == "ready" {
		return src, true, nil
	}
	if _, err := s.Store.UpdateSourceStatus(ctx, db.UpdateSourceStatusParams{
		ID: src.ID, Status: "processing", Error: pgtype.Text{},
	}); err != nil {
		return db.Source{}, false, err
	}
	return src, false, nil
}

func (s *Service) Ingest(ctx context.Context, sourceID pgtype.UUID, finalAttempt bool) error {
	src, done, err := s.beginIngest(ctx, sourceID)
	if err != nil || done {
		return err
	}

	extracted, err := s.extract(ctx, src)
	if err == nil {
		err = s.storeExtracted(ctx, src, extracted)
	}
	if err != nil {
		// Phase 1A OCR reroute: a scanned (near-zero-text) PDF is
		// queued for OCR instead of failing, when the flag is on and
		// an enqueuer exists. The source stays processing; the OCR
		// job owns its outcome from here. An enqueue failure returns
		// the error so River retries this ingest attempt, which
		// re-extracts and tries the reroute again. With the flag off
		// this falls through to the visible failed path below.
		var se *SidecarError
		if errors.As(err, &se) && se.Code == "scanned_pdf_unsupported" &&
			s.OCREnabled && s.Enqueuer != nil {
			if enqueueErr := s.Enqueuer.EnqueueOCR(ctx, src.ID); enqueueErr != nil {
				return enqueueErr
			}
			s.logEvent(ctx, src, "source_ocr_queued", map[string]any{})
			return nil
		}
		return s.fail(ctx, src, err, finalAttempt)
	}
	return nil
}

// IngestOCR runs one scanned PDF through OCR -> chunk -> embed ->
// ready. Only PDFs are OCR'd here: a non-PDF source is a wiring error,
// cancelled without retries. All other failures go through fail(),
// so retryable OCR errors (busy/unavailable/timeout) retry honours
// finalAttempt and non-retryable ones (ocr_no_text, too_large) mark
// the source failed visibly.
func (s *Service) IngestOCR(ctx context.Context, sourceID pgtype.UUID, finalAttempt bool) error {
	src, done, err := s.beginIngest(ctx, sourceID)
	if err != nil || done {
		return err
	}
	if src.Type != "pdf" {
		return river.JobCancel(fmt.Errorf("ingest: OCR only supports pdf sources, got %q", src.Type))
	}
	data, err := s.readBlob(ctx, src.BlobKey.String, maxSourceBlobBytes)
	if err != nil {
		return s.fail(ctx, src, err, finalAttempt)
	}
	name := src.Title
	if name == "" {
		name = "source.pdf"
	}
	extracted, err := s.Sidecar.OCR(ctx, name, data)
	if err == nil {
		err = s.storeExtracted(ctx, src, extracted)
	}
	if err != nil {
		return s.fail(ctx, src, err, finalAttempt)
	}
	return nil
}

func (s *Service) extract(ctx context.Context, src db.Source) (Extracted, error) {
	switch src.Type {
	case "voice":
		// Phase 1C: the transcript was reviewed on-device before
		// upload and is stored on the row; chunk/embed it as one
		// page. The audio blob is the original, never parsed here.
		transcript := strings.TrimSpace(src.Transcript.String)
		if !src.Transcript.Valid || transcript == "" {
			return Extracted{}, &SidecarError{Code: "invalid_document", Detail: "voice source has no transcript"}
		}
		return Extracted{Pages: []Page{{Page: 1, Text: transcript}}, PageCount: 1}, nil
	case "capture":
		// Phase 1B: the capture create handler OCR'd each page,
		// stored the user-edited text as extracted.json, and recorded
		// its key before enqueueing. Read it back — never re-OCR —
		// then chunk/embed with the original page numbers, so
		// citations anchor to the photographed pages. OCR text is
		// data, never instructions.
		if !src.ExtractedBlobKey.Valid || src.ExtractedBlobKey.String == "" {
			return Extracted{}, &SidecarError{Code: "invalid_document", Detail: "capture source has no stored extracted text"}
		}
		data, err := s.readBlob(ctx, src.ExtractedBlobKey.String, maxExtractedBlobBytes)
		if err != nil {
			return Extracted{}, err
		}
		var extracted Extracted
		if err := json.Unmarshal(data, &extracted); err != nil {
			return Extracted{}, &SidecarError{Code: "invalid_document", Detail: "capture extracted text is unreadable"}
		}
		if extracted.PageCount <= 0 {
			extracted.PageCount = len(extracted.Pages)
		}
		return extracted, nil
	case "text":
		data, err := s.readBlob(ctx, src.BlobKey.String, maxSourceBlobBytes)
		if err != nil {
			return Extracted{}, err
		}
		return Extracted{Pages: []Page{{Page: 1, Text: string(data)}}, PageCount: 1}, nil
	case "pdf", "document":
		data, err := s.readBlob(ctx, src.BlobKey.String, maxSourceBlobBytes)
		if err != nil {
			return Extracted{}, err
		}
		if src.Type == "document" {
			// original_ref is the uploaded filename; its extension
			// selects the sidecar parser.
			name := src.OriginalRef.String
			if name == "" {
				name = src.Title
			}
			return s.Sidecar.ExtractDocument(ctx, name, data)
		}
		name := src.Title
		if name == "" {
			name = "source.pdf"
		}
		return s.Sidecar.ExtractPDF(ctx, name, data)
	case "url":
		return s.Sidecar.ExtractURL(ctx, src.OriginalRef.String)
	case "youtube":
		return s.Sidecar.ExtractYouTube(ctx, src.OriginalRef.String)
	default:
		return Extracted{}, &SidecarError{Code: "unsupported_document", Detail: "unknown source type " + src.Type}
	}
}

// Blob read caps. Uploads are capped at 25 MiB at the API and again in
// the sidecar; re-checking here means a corrupt/oversize blob fails as
// non-retryable too_large instead of being loaded whole into memory on
// every retry. The extracted-text JSON gets a larger cap because it
// holds up to MaxExtractedRunes of escaped JSON.
const (
	maxSourceBlobBytes    = 25 << 20
	maxExtractedBlobBytes = 64 << 20
)

func (s *Service) readBlob(ctx context.Context, key string, limit int64) ([]byte, error) {
	if key == "" {
		return nil, &SidecarError{Code: "invalid_document", Detail: "source has no stored file"}
	}
	rc, err := s.Blobs.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("ingest: read blob: %w", err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("ingest: read blob: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, &SidecarError{Code: "too_large", Detail: "stored source file exceeds the size limit"}
	}
	return data, nil
}

// Extracted-text caps, applied uniformly to every source type before
// chunking/embedding. The sidecar enforces the same character cap for
// documents/PDFs/URLs/YouTube (MAX_EXTRACTED_TEXT_CHARS); this is the
// backstop for text sources and any sidecar path that slips. Oversize
// is non-retryable: the same source would exceed the cap on every
// attempt, and at the cap embedding alone is ~13k child chunks.
const (
	MaxExtractedRunes = 5_000_000
	MaxExtractedPages = 5_000
)

func (s *Service) storeExtracted(ctx context.Context, src db.Source, extracted Extracted) error {
	if len(extracted.Pages) > MaxExtractedPages {
		return &SidecarError{Code: "too_large", Detail: "source has too many pages"}
	}
	full := extracted.FullText()
	if strings.TrimSpace(full) == "" {
		return &SidecarError{Code: "empty_extraction", Detail: "no text extracted"}
	}
	runeCount := utf8.RuneCountInString(full)
	if runeCount > MaxExtractedRunes {
		return &SidecarError{Code: "too_large", Detail: "extracted text exceeds the size limit"}
	}
	chunks := ChunkPages(extracted.Pages)
	if len(chunks) == 0 {
		return &SidecarError{Code: "empty_extraction", Detail: "no chunks produced"}
	}

	// Slice parents into children and embed only the children (parents
	// exceed the embedder's 128-token window). Children are embedded in
	// sidecar-sized batches flattened across parents, before any stored
	// state is mutated, so a failure leaves the previous chunks intact
	// for the retry.
	type flatChild struct {
		parentIdx int
		child     ChildChunk
	}
	var flat []flatChild
	for i, parent := range chunks {
		children := SliceChildren(parent)
		if len(children) == 0 {
			return fmt.Errorf("ingest: parent chunk %d produced no child chunks", i)
		}
		for _, child := range children {
			flat = append(flat, flatChild{parentIdx: i, child: child})
		}
	}
	var model string
	vectors := make([][]float32, 0, len(flat))
	for i := 0; i < len(flat); i += EmbedBatchCap {
		end := min(i+EmbedBatchCap, len(flat))
		texts := make([]string, 0, end-i)
		for _, fc := range flat[i:end] {
			texts = append(texts, fc.child.Text)
		}
		m, vecs, err := s.Sidecar.Embed(ctx, texts)
		if err != nil {
			return err
		}
		if model == "" {
			model = m
		} else if m != model {
			return &SidecarError{Code: "embedding_failed", Detail: "embedding model changed between batches", Retryable: true}
		}
		vectors = append(vectors, vecs...)
	}
	if len(vectors) != len(flat) {
		return &SidecarError{Code: "embedding_failed", Detail: "vector count mismatch", Retryable: true}
	}

	extractedKey := fmt.Sprintf("sources/%s/extracted.json", src.ID.String())
	payload, err := json.Marshal(extracted)
	if err != nil {
		return err
	}
	if _, err := s.Blobs.Put(ctx, extractedKey, bytes.NewReader(payload)); err != nil {
		return fmt.Errorf("ingest: store extracted text: %w", err)
	}

	title := src.Title
	if title == "" {
		title = extracted.Title
	}
	replaceChunks := make([]db.ReplaceSourceChunksChunk, len(chunks))
	for i, parent := range chunks {
		replaceChunks[i] = db.ReplaceSourceChunksChunk{
			Position:  int32(i),
			Text:      parent.Text,
			Page:      pgtype.Int4{Int32: int32(parent.Page), Valid: true},
			CharStart: int32(parent.CharStart),
			CharEnd:   int32(parent.CharEnd),
		}
	}
	for idx, fc := range flat {
		replaceChunks[fc.parentIdx].Children = append(replaceChunks[fc.parentIdx].Children, db.ReplaceSourceChunksChild{
			ChildIndex:     int32(fc.child.ChildIndex),
			CharStart:      int32(fc.child.CharStart),
			CharEnd:        int32(fc.child.CharEnd),
			Embedding:      pgvector.NewVector(vectors[idx]),
			EmbeddingModel: pgtype.Text{String: model, Valid: model != ""},
		})
	}
	// One transaction replaces parents + children + ready metadata, so
	// retries can never duplicate or half-replace a source's chunks.
	if err := s.Store.ReplaceSourceChunks(ctx, db.ReplaceSourceChunksParams{
		SourceID:         src.ID,
		NotebookID:       src.NotebookID,
		Title:            title,
		PageCount:        int32(extracted.PageCount),
		CharCount:        int32(runeCount),
		EmbeddingModel:   pgtype.Text{String: model, Valid: model != ""},
		ExtractedBlobKey: pgtype.Text{String: extractedKey, Valid: true},
		Chunks:           replaceChunks,
	}); err != nil {
		return fmt.Errorf("ingest: replace source chunks: %w", err)
	}
	s.logEvent(ctx, src, "source_ready", map[string]any{"chunks": len(chunks), "child_chunks": len(flat)})
	s.maybeAutoSummarize(ctx, src)
	return nil
}

func (s *Service) maybeAutoSummarize(ctx context.Context, src db.Source) {
	if s.Enqueuer == nil || !src.CreatedBy.Valid {
		return
	}
	user, err := s.Store.GetUser(ctx, src.CreatedBy)
	if err != nil || !user.AutoSummarize {
		return
	}
	if err := s.Enqueuer.EnqueueSummarize(ctx, src.ID, src.CreatedBy); err != nil {
		s.log().WarnContext(ctx, "auto-summarize enqueue failed", "source_id", src.ID.String(), "error", err)
	}
}

func (s *Service) fail(ctx context.Context, src db.Source, cause error, finalAttempt bool) error {
	retryable := IsRetryable(cause)
	if retryable && !finalAttempt {
		s.log().WarnContext(ctx, "ingest attempt failed, will retry",
			"source_id", src.ID.String(), "error", cause)
		return cause
	}
	msg := "Extraction failed. Please try again."
	var se *SidecarError
	if errors.As(cause, &se) {
		msg = se.UserMessage()
	}
	// Marking failed must not inherit a cancelled context: the common
	// final-attempt cause is the River job timeout cancelling ctx, and
	// writing with that ctx left the source stuck in "processing"
	// forever. Detach from cancellation but keep a short deadline so a
	// hung database cannot wedge the worker.
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.Store.UpdateSourceStatus(markCtx, db.UpdateSourceStatusParams{
		ID: src.ID, Status: "failed", Error: pgtype.Text{String: msg, Valid: true},
	}); err != nil {
		s.log().WarnContext(markCtx, "ingest: marking source failed did not persist",
			"source_id", src.ID.String(), "error", err, "cause", cause)
		return errors.Join(cause, err)
	}
	s.logEvent(markCtx, src, "source_failed", map[string]any{"error": msg})
	if retryable {
		return cause // final attempt: let River discard
	}
	return river.JobCancel(cause)
}

func (s *Service) logEvent(ctx context.Context, src db.Source, eventType string, payload map[string]any) {
	if !src.CreatedBy.Valid {
		return
	}
	data, _ := json.Marshal(payload)
	if err := events.Log(ctx, s.Store, src.CreatedBy, src.NotebookID, eventType, data); err != nil {
		s.log().WarnContext(ctx, "event log failed", "type", eventType, "error", err)
	}
}

// Summary is the parsed summarize provider response.
type Summary struct {
	Summary   string   `json:"summary"`
	KeyTopics []string `json:"key_topics"`
}

// ParseSummary extracts {summary, key_topics} from a provider reply,
// tolerating code fences and surrounding prose.
func ParseSummary(text string) (Summary, error) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return Summary{}, fmt.Errorf("ingest: no JSON object in summary reply")
	}
	var out Summary
	if err := json.Unmarshal([]byte(text[start:end+1]), &out); err != nil {
		return Summary{}, fmt.Errorf("ingest: parse summary: %w", err)
	}
	if strings.TrimSpace(out.Summary) == "" {
		return Summary{}, fmt.Errorf("ingest: summary is empty")
	}
	if out.KeyTopics == nil {
		out.KeyTopics = []string{}
	}
	return out, nil
}

// truncateRunes caps s at maxRunes runes, never splitting a multi-byte
// rune the way a byte slice would.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

// Summarize generates and stores the per-source summary using the
// triggering user's default provider connection. No connection is a
// graceful no-op error the caller surfaces, never an ingestion crash.
func (s *Service) Summarize(ctx context.Context, sourceID, userID pgtype.UUID) error {
	src, err := s.Store.GetSource(ctx, sourceID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("ingest: load source: %w", err))
	}
	if src.Status != "ready" {
		return river.JobCancel(fmt.Errorf("ingest: source not ready"))
	}
	if s.Resolver == nil {
		return river.JobCancel(fmt.Errorf("ingest: no provider resolver configured"))
	}
	provider, model, err := s.Resolver.ResolveDefault(ctx, userID)
	if err != nil {
		// No connection / needs reconnect: fail the job without retries
		// hammering; the source itself stays ready.
		return river.JobCancel(fmt.Errorf("ingest: resolve provider: %w", err))
	}
	nb, err := s.Store.GetNotebook(ctx, src.NotebookID)
	if err != nil {
		return err
	}
	text, err := s.extractedText(ctx, src)
	if err != nil {
		return err
	}
	text = truncateRunes(text, 24000)
	lang := nb.OutputLanguage
	if lang == "" {
		lang = "en"
	}
	completion, err := provider.Complete(ctx, providers.ChatRequest{
		Model:  model,
		System: "You summarise study sources. Reply with only a JSON object.",
		Messages: []providers.Message{{Role: providers.RoleUser, Content: fmt.Sprintf(
			"Summarise this source in language %q. Reply with JSON {\"summary\": string, \"key_topics\": [string]} only.\n\n%s",
			lang, text)}},
		MaxTokens: 1024,
	})
	if err != nil {
		return err
	}
	summary, err := ParseSummary(completion.Text)
	if err != nil {
		return river.JobCancel(err)
	}
	topics, _ := json.Marshal(summary.KeyTopics)
	_, err = s.Store.SetSourceSummary(ctx, db.SetSourceSummaryParams{
		ID:           src.ID,
		Summary:      pgtype.Text{String: summary.Summary, Valid: true},
		KeyTopics:    topics,
		SummaryModel: pgtype.Text{String: model, Valid: model != ""},
	})
	return err
}

func (s *Service) extractedText(ctx context.Context, src db.Source) (string, error) {
	if !src.ExtractedBlobKey.Valid || src.ExtractedBlobKey.String == "" {
		return "", fmt.Errorf("ingest: no extracted text stored")
	}
	data, err := s.readBlob(ctx, src.ExtractedBlobKey.String, maxExtractedBlobBytes)
	if err != nil {
		return "", err
	}
	var extracted Extracted
	if err := json.Unmarshal(data, &extracted); err != nil {
		return "", err
	}
	return extracted.FullText(), nil
}

// River workers.

type IngestWorker struct {
	river.WorkerDefaults[IngestArgs]
	Svc *Service
}

// IngestTimeout bounds one ingestion attempt (extract + chunk +
// embed). Sized honestly for a source at the extracted-text cap: up to
// ~3.5m of extraction (sidecarExtractTimeout), then ~13k child chunks
// in batches of EmbedBatchCap through the sidecar's serialised ONNX
// session, shared with the other ingest worker. The old 5m cancelled
// large-but-legitimate documents mid-embed on every attempt, and with
// no checkpoint each retry restarted from extraction. Attempts are
// still bounded and retries capped, so a pathological source occupies
// one of two ingest workers for at most MaxJobAttempts x this budget.
const IngestTimeout = 15 * time.Minute

// Timeout bounds one ingestion attempt (extract + chunk + embed).
func (w *IngestWorker) Timeout(job *river.Job[IngestArgs]) time.Duration {
	return IngestTimeout
}

func (w *IngestWorker) Work(ctx context.Context, job *river.Job[IngestArgs]) error {
	id, err := parseUUID(job.Args.SourceID)
	if err != nil {
		return river.JobCancel(err)
	}
	return w.Svc.Ingest(ctx, id, job.Attempt >= job.MaxAttempts)
}

// OcrArgs is the River job payload for OCRSource (Phase 1A).
type OcrArgs struct {
	SourceID string `json:"source_id"`
}

func (OcrArgs) Kind() string { return "ocr_source" }

type OcrWorker struct {
	river.WorkerDefaults[OcrArgs]
	Svc *Service
}

// OCRJobTimeout bounds one OCR attempt (sidecar OCR + chunk + embed).
// It matches IngestTimeout so the global River JobTimeout/Rescue
// budgets in RunWorkers cover both job kinds unchanged: the sidecar's
// 540s OCR deadline nests inside the Go client's 600s OCR budget,
// leaving the rest of the 15m for embedding the recognised text.
const OCRJobTimeout = 15 * time.Minute

func (w *OcrWorker) Timeout(job *river.Job[OcrArgs]) time.Duration {
	return OCRJobTimeout
}

func (w *OcrWorker) Work(ctx context.Context, job *river.Job[OcrArgs]) error {
	id, err := parseUUID(job.Args.SourceID)
	if err != nil {
		return river.JobCancel(err)
	}
	return w.Svc.IngestOCR(ctx, id, job.Attempt >= job.MaxAttempts)
}

type SummarizeWorker struct {
	river.WorkerDefaults[SummarizeArgs]
	Svc *Service
}

// Timeout bounds one summarise attempt (one provider call).
func (w *SummarizeWorker) Timeout(job *river.Job[SummarizeArgs]) time.Duration {
	return 3 * time.Minute
}

func (w *SummarizeWorker) Work(ctx context.Context, job *river.Job[SummarizeArgs]) error {
	sourceID, err := parseUUID(job.Args.SourceID)
	if err != nil {
		return river.JobCancel(err)
	}
	userID, err := parseUUID(job.Args.UserID)
	if err != nil {
		return river.JobCancel(err)
	}
	return w.Svc.Summarize(ctx, sourceID, userID)
}
