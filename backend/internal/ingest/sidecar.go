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

// Page is one extracted page (PDF) or a single pseudo-page for other types.
type Page struct {
	Page int    `json:"page"`
	Text string `json:"text"`
}

// Extracted is the normalised extraction result the worker chunks.
type Extracted struct {
	Title     string
	Pages     []Page
	PageCount int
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
	case "scanned_pdf_unsupported":
		return "This PDF looks scanned (no extractable text). OCR is not supported yet."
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
	"sidecar_secret_not_configured": true,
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
	ExtractURL(ctx context.Context, url string) (Extracted, error)
	ExtractYouTube(ctx context.Context, url string) (Extracted, error)
	Embed(ctx context.Context, texts []string) (model string, vectors [][]float32, err error)
}

// SidecarClient talks to the Python sidecar with the shared secret.
type SidecarClient struct {
	BaseURL string
	Secret  string
	HTTP    *http.Client
}

func NewSidecarClient(baseURL, secret string) *SidecarClient {
	return &SidecarClient{
		BaseURL: strings.TrimSuffix(baseURL, "/"),
		Secret:  secret,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, &SidecarError{Code: "sidecar_read_failed", Detail: err.Error(), Retryable: true}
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

func (c *SidecarClient) extractFile(ctx context.Context, path, filename string, data []byte) (Extracted, error) {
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
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, fmt.Errorf("ingest: decode file extraction: %w", err)
	}
	return Extracted{Pages: out.Pages, PageCount: out.PageCount}, nil
}

func (c *SidecarClient) ExtractURL(ctx context.Context, url string) (Extracted, error) {
	body, err := c.postJSON(ctx, "/extract/url", map[string]string{"url": url})
	if err != nil {
		return Extracted{}, err
	}
	var out struct {
		Title *string `json:"title"`
		Text  string  `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, fmt.Errorf("ingest: decode url extraction: %w", err)
	}
	title := ""
	if out.Title != nil {
		title = *out.Title
	}
	return Extracted{Title: title, Pages: []Page{{Page: 1, Text: out.Text}}, PageCount: 1}, nil
}

func (c *SidecarClient) ExtractYouTube(ctx context.Context, url string) (Extracted, error) {
	body, err := c.postJSON(ctx, "/extract/youtube", map[string]string{"url": url})
	if err != nil {
		return Extracted{}, err
	}
	var out struct {
		Title    string `json:"title"`
		FullText string `json:"full_text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Extracted{}, fmt.Errorf("ingest: decode youtube extraction: %w", err)
	}
	return Extracted{Title: out.Title, Pages: []Page{{Page: 1, Text: out.FullText}}, PageCount: 1}, nil
}

// EmbedBatchCap is the sidecar's per-request text cap.
const EmbedBatchCap = 64

func (c *SidecarClient) Embed(ctx context.Context, texts []string) (string, [][]float32, error) {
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
		return "", nil, fmt.Errorf("ingest: decode embed: %w", err)
	}
	if len(out.Vectors) != len(texts) {
		return "", nil, &SidecarError{Code: "embedding_failed", Detail: "vector count mismatch", Retryable: true}
	}
	return out.EmbeddingModel, out.Vectors, nil
}
