// SPDX-License-Identifier: AGPL-3.0-only

// Package ingest owns source ingestion (Phase 4B): the sidecar client,
// chunking, and the River workers that turn queued sources into ready,
// embedded chunks.
package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// Word is one OCR-recognised word with its region, matching the
// sidecar's word shape exactly (sidecar/app/ocr.py): text, confidence
// (0-100) and bbox [left, top, width, height]. The sidecar has always
// returned words; capturing them here lets the Phase 1B review UI
// mark low-confidence words. omitempty keeps old extracted.json
// shapes valid (pages without words stay wordless).
type Word struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
	BBox       []int   `json:"bbox"`
}

// Page is one extracted page (PDF) or a single pseudo-page for other types.
type Page struct {
	Page       int      `json:"page"`
	Text       string   `json:"text"`
	Confidence *float64 `json:"confidence,omitempty"`
	Words      []Word   `json:"words,omitempty"`
}

// Extracted is the normalised extraction result the worker chunks.
type Extracted struct {
	Title     string
	Pages     []Page
	PageCount int
	// Engine names the extraction engine that produced Pages when it
	// differs from plain text extraction (e.g. "tesseract" for OCR).
	// Like the other fields it carries no JSON tag, so it marshals as
	// "Engine" in extracted.json.
	Engine string
}

// FullText joins pages with blank lines; chunk anchors are offsets into
// this string.
func (e Extracted) FullText() string {
	parts := make([]string, len(e.Pages))
	for i, p := range e.Pages {
		parts[i] = p.Text
	}
	return strings.Join(parts, "\n\n")
}

// SidecarError is a typed sidecar failure. Code is the stable machine
// code from sidecar/README.md; Retryable drives River retry policy.
type SidecarError struct {
	Code      string
	Detail    string
	Status    int
	Retryable bool
}

func (e *SidecarError) Error() string {
	return fmt.Sprintf("sidecar %s (http %d): %s", e.Code, e.Status, e.Detail)
}

// UserMessage is the readable failure stored on the source row.
func (e *SidecarError) UserMessage() string {
	switch e.Code {
	case "scanned_pdf_unsupported", "feature_disabled":
		return "This PDF looks scanned (no extractable text). OCR is not supported yet."
	case "ocr_no_text":
		return "OCR could not read any text from this scan. Try a clearer, higher-resolution scan."
	case "ocr_unavailable":
		return "OCR is temporarily unavailable. Please try again."
	case "ocr_busy":
		return "OCR is busy right now. Please try again."
	case "ocr_timeout":
		return "OCR timed out on this scan. Please try again with a smaller or clearer scan."
	case "no_captions":
		return "This video has no captions to read."
	case "invalid_pdf":
		return "This PDF could not be read (it may be damaged or password-protected)."
	case "invalid_document":
		return "This document could not be read (it may be damaged or password-protected)."
	case "unsupported_document":
		return "This document format is not supported."
	case "converter_unavailable":
		return "Document conversion is temporarily unavailable. Please try again."
	case "empty_extraction":
		return "No readable text was found in that source."
	case "ssrf_blocked", "invalid_url", "invalid_youtube_url":
		return "That URL cannot be fetched."
	case "too_large":
		return "That source is too large."
	default:
		return "Extraction failed. Please try again."
	}
}

var nonRetryableCodes = map[string]bool{
	"scanned_pdf_unsupported": true, "no_captions": true, "invalid_pdf": true,
	"invalid_document": true, "unsupported_document": true,
	"empty_extraction": true, "ssrf_blocked": true, "invalid_url": true,
	"invalid_youtube_url": true, "too_large": true, "unauthorized": true,
	"sidecar_secret_not_configured": true, "sidecar_bad_response": true,
	// OCR: a scan with no readable text (or OCR switched off) fails
	// identically on every attempt, so it is non-retryable and the
	// source is marked failed visibly. ocr_unavailable / ocr_busy /
	// ocr_timeout are deliberately absent: they stay retryable.
	"ocr_no_text": true, "feature_disabled": true,
}

// IsRetryable reports whether err is worth a River retry.
func IsRetryable(err error) bool {
	var se *SidecarError
	if errors.As(err, &se) {
		return se.Retryable
	}
	return true // network/unknown: retry
}

// Extractor is the sidecar surface the worker needs (fakes in tests).
type Extractor interface {
	ExtractPDF(ctx context.Context, filename string, data []byte) (Extracted, error)
	ExtractDocument(ctx context.Context, filename string, data []byte) (Extracted, error)
	OCR(ctx context.Context, filename string, data []byte) (Extracted, error)
	ExtractURL(ctx context.Context, url string) (Extracted, error)
	ExtractYouTube(ctx context.Context, url string) (Extracted, error)
	Embed(ctx context.Context, texts []string) (model string, vectors [][]float32, err error)
}

// Per-call sidecar budgets. The chain they must nest inside, innermost
// first: LibreOffice conversion 90s (sidecar LIBREOFFICE_TIMEOUT_SECONDS)
// behind a 60s converter-queue wait, the sidecar's converter-client
// timeout 180s, then this client's extract timeout. The old flat 120s
// HTTP timeout raced the converter's own 120s, so the backend gave up
// (and River retried) while conversion was still legitimately running.
// Embed batches queue behind the sidecar's serialised ONNX session and
// a cold model load, hence their own generous budget; the ingest
// worker timeout (IngestTimeout) bounds the sum across batches.
const (
	sidecarExtractTimeout = 210 * time.Second
	sidecarEmbedTimeout   = 180 * time.Second
	// sidecarOCRTimeout covers the sidecar's 540s total OCR deadline
	// (100 pages at up to 30s each, serialised one at a time) plus
	// render/transfer slack; the OCR job timeout (OCRJobTimeout)
	// bounds the whole attempt including embedding afterwards.
	sidecarOCRTimeout = 600 * time.Second
	// maxSidecarResponseBytes bounds one sidecar response. The largest
	// legitimate payload is extracted text at MaxExtractedRunes, whose
	// JSON encoding stays well under this; anything bigger is a bug or
	// an oversize source, never something to silently truncate.
	maxSidecarResponseBytes = 64 << 20
)

// SidecarClient talks to the Python sidecar with the shared secret.
type SidecarClient struct {
	BaseURL string
	Secret  string
	HTTP    *http.Client

	// Overridable in tests; zero means the package defaults above.
	extractTimeout   time.Duration
	embedTimeout     time.Duration
	ocrTimeout       time.Duration
	maxResponseBytes int64
}

func NewSidecarClient(baseURL, secret string) *SidecarClient {
	return &SidecarClient{
		BaseURL: strings.TrimSuffix(baseURL, "/"),
		Secret:  secret,
		// No client-wide timeout: each call carries its own context
		// deadline (extract vs embed budgets differ).
		HTTP: &http.Client{},
	}
}

func (c *SidecarClient) extractBudget() time.Duration {
	if c.extractTimeout > 0 {
		return c.extractTimeout
	}
	return sidecarExtractTimeout
}

func (c *SidecarClient) embedBudget() time.Duration {
	if c.embedTimeout > 0 {
		return c.embedTimeout
	}
	return sidecarEmbedTimeout
}

func (c *SidecarClient) ocrBudget() time.Duration {
	if c.ocrTimeout > 0 {
		return c.ocrTimeout
	}
	return sidecarOCRTimeout
}

func (c *SidecarClient) responseCap() int64 {
	if c.maxResponseBytes > 0 {
		return c.maxResponseBytes
	}
	return maxSidecarResponseBytes
}

// Ping checks the sidecar liveness endpoint (Phase 12 readyz). The
// health endpoint needs no secret; a short client timeout keeps a
// hung sidecar from stalling the probe.
func (c *SidecarClient) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("sidecar ping: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sidecar ping: http %d", resp.StatusCode)
	}
	return nil
}

func (c *SidecarClient) do(req *http.Request) ([]byte, error) {
	req.Header.Set("X-Pagr-Sidecar-Secret", c.Secret)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, &SidecarError{Code: "sidecar_unreachable", Detail: err.Error(), Retryable: true}
	}
	defer func() { _ = resp.Body.Close() }()
	// Read one byte past the cap so an oversize response is detected
	// and reported as non-retryable too_large instead of being silently
	// truncated into a JSON decode error that River retries pointlessly.
	limit := c.responseCap()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, &SidecarError{Code: "sidecar_read_failed", Detail: err.Error(), Retryable: true}
	}
	if int64(len(body)) > limit {
		return nil, &SidecarError{
			Code:   "too_large",
			Detail: fmt.Sprintf("sidecar response exceeds %d bytes", limit),
			Status: resp.StatusCode,
		}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, nil
	}
	var payload struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	_ = json.Unmarshal(body, &payload)
	if payload.Error == "" {
		payload.Error = "sidecar_error"
		payload.Detail = strings.TrimSpace(string(body))
	}
	retryable := !nonRetryableCodes[payload.Error] && resp.StatusCode != http.StatusUnprocessableEntity
	if payload.Error == "model_not_ready" || resp.StatusCode >= 500 {
		retryable = !nonRetryableCodes[payload.Error]
	}
	return nil, &SidecarError{Code: payload.Error, Detail: payload.Detail, Status: resp.StatusCode, Retryable: retryable}
}

// badResponseError is a 200 response whose body does not decode. The
// body arrived complete (truncation is caught separately in do), so
// retrying the identical request cannot fix it: non-retryable.
func badResponseError(what string, err error) error {
	return &SidecarError{
		Code:   "sidecar_bad_response",
		Detail: fmt.Sprintf("decode %s response: %v", what, err),
	}
}

func (c *SidecarClient) postJSON(ctx context.Context, path string, in any) ([]byte, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func (c *SidecarClient) ExtractPDF(ctx context.Context, filename string, data []byte) (Extracted, error) {
	return c.extractFile(ctx, "/extract/pdf", filename, data)
}

// ExtractDocument extracts text from a Word/LibreOffice/Markdown/text
// document upload via the sidecar's document parser.
func (c *SidecarClient) ExtractDocument(ctx context.Context, filename string, data []byte) (Extracted, error) {
	return c.extractFile(ctx, "/extract/document", filename, data)
}

// OCR extracts text from a scanned PDF or page image via the sidecar's
// tesseract endpoint (Phase 1A). It carries its own 600s budget: the
// sidecar OCRs serially to a 540s total deadline.
func (c *SidecarClient) OCR(ctx context.Context, filename string, data []byte) (Extracted, error) {
	return c.extractFileBudget(ctx, "/ocr", filename, data, c.ocrBudget())
}

func (c *SidecarClient) extractFile(ctx context.Context, path, filename string, data []byte) (Extracted, error) {
	return c.extractFileBudget(ctx, path, filename, data, c.extractBudget())
}

func (c *SidecarClient) extractFileBudget(ctx context.Context, path, filename string, data []byte, budget time.Duration) (Extracted, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return Extracted{}, err
	}
	if _, err := part.Write(data); err != nil {
		return Extracted{}, err
	}
	if err := mw.Close(); err != nil {
		return Extracted{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, &buf)
	if err != nil {
		return Extracted{}, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	body, err := c.do(req)
	if err != nil {
		return Extracted{}, err
	}
	var out struct {
		Pages     []Page `json:"pages"`
		PageCount int    `json:"page_count"`
		Engine    string `json:"engine"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, badResponseError("file extraction", err)
	}
	return Extracted{Pages: out.Pages, PageCount: out.PageCount, Engine: out.Engine}, nil
}

func (c *SidecarClient) ExtractURL(ctx context.Context, url string) (Extracted, error) {
	ctx, cancel := context.WithTimeout(ctx, c.extractBudget())
	defer cancel()
	body, err := c.postJSON(ctx, "/extract/url", map[string]string{"url": url})
	if err != nil {
		return Extracted{}, err
	}
	var out struct {
		Title *string `json:"title"`
		Text  string  `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, badResponseError("url extraction", err)
	}
	title := ""
	if out.Title != nil {
		title = *out.Title
	}
	return Extracted{Title: title, Pages: []Page{{Page: 1, Text: out.Text}}, PageCount: 1}, nil
}

func (c *SidecarClient) ExtractYouTube(ctx context.Context, url string) (Extracted, error) {
	ctx, cancel := context.WithTimeout(ctx, c.extractBudget())
	defer cancel()
	body, err := c.postJSON(ctx, "/extract/youtube", map[string]string{"url": url})
	if err != nil {
		return Extracted{}, err
	}
	var out struct {
		Title    string `json:"title"`
		FullText string `json:"full_text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, badResponseError("youtube extraction", err)
	}
	return Extracted{Title: out.Title, Pages: []Page{{Page: 1, Text: out.FullText}}, PageCount: 1}, nil
}

// EmbedBatchCap is the sidecar's per-request text cap.
const EmbedBatchCap = 64

func (c *SidecarClient) Embed(ctx context.Context, texts []string) (string, [][]float32, error) {
	ctx, cancel := context.WithTimeout(ctx, c.embedBudget())
	defer cancel()
	body, err := c.postJSON(ctx, "/embed", map[string]any{"texts": texts})
	if err != nil {
		return "", nil, err
	}
	var out struct {
		EmbeddingModel string      `json:"embedding_model"`
		Dim            int         `json:"dim"`
		Vectors        [][]float32 `json:"vectors"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", nil, badResponseError("embed", err)
	}
	if len(out.Vectors) != len(texts) {
		return "", nil, &SidecarError{Code: "embedding_failed", Detail: "vector count mismatch", Retryable: true}
	}
	return out.EmbeddingModel, out.Vectors, nil
}
