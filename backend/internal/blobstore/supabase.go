// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	gopath "path"
	"strings"
	"unicode"
)

// Supabase is a BlobStore backed by Supabase Storage (Storage REST API).
// The service key is a server-only secret: it is only ever sent in the
// apikey/Authorization headers and never appears in errors or logs.
type Supabase struct {
	baseURL    string
	serviceKey string
	bucket     string
	httpClient *http.Client
}

var _ BlobStore = (*Supabase)(nil)

// NewSupabase returns a Supabase store for the given project base URL
// (e.g. https://<ref>.supabase.co), service-role key, and bucket.
func NewSupabase(baseURL, serviceKey, bucket string) (*Supabase, error) {
	if serviceKey == "" {
		return nil, fmt.Errorf("blobstore: supabase service key is required")
	}
	if bucket == "" {
		return nil, fmt.Errorf("blobstore: supabase bucket is required")
	}
	if strings.Contains(bucket, "/") || strings.IndexFunc(bucket, unicode.IsSpace) >= 0 {
		return nil, fmt.Errorf("blobstore: supabase bucket %q must not contain \"/\" or whitespace", bucket)
	}
	if baseURL == "" {
		return nil, fmt.Errorf("blobstore: supabase URL is required")
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("blobstore: supabase URL %q is not valid: %w", baseURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("blobstore: supabase URL scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("blobstore: supabase URL %q has no host", baseURL)
	}
	trimmed := strings.TrimRight(baseURL, "/")
	// http.DefaultClient has no total Timeout: a 25MB transfer must not
	// be killed mid-body by a client deadline. The caller's context
	// governs each request instead.
	return &Supabase{
		baseURL:    trimmed,
		serviceKey: serviceKey,
		bucket:     bucket,
		httpClient: http.DefaultClient,
	}, nil
}

func (s *Supabase) objectURL(key string) string {
	cleaned := gopath.Clean(key)
	segments := strings.Split(cleaned, "/")
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		escaped[i] = url.PathEscape(segment)
	}
	return fmt.Sprintf("%s/storage/v1/object/%s/%s", s.baseURL, url.PathEscape(s.bucket), strings.Join(escaped, "/"))
}

func (s *Supabase) bucketURL() string {
	return fmt.Sprintf("%s/storage/v1/bucket/%s", s.baseURL, url.PathEscape(s.bucket))
}

func (s *Supabase) bucketsURL() string {
	return fmt.Sprintf("%s/storage/v1/bucket", s.baseURL)
}

func (s *Supabase) objectBaseURL() string {
	return fmt.Sprintf("%s/storage/v1/object/%s", s.baseURL, url.PathEscape(s.bucket))
}

func (s *Supabase) client() *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	return http.DefaultClient
}

func (s *Supabase) newRequest(ctx context.Context, method, url string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("apikey", s.serviceKey)
	req.Header.Set("Authorization", "Bearer "+s.serviceKey)
	return req, nil
}

// readErrorBody drains at most 512 bytes of an error response body and
// closes it.
func readErrorBody(resp *http.Response) string {
	if resp.Body == nil {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	return strings.TrimSpace(string(body))
}

// isNotFound reports whether a Storage error response means "no such
// bucket/object". Current Storage returns HTTP 404, but some versions
// answer HTTP 400 with a JSON body carrying statusCode 404 /
// error not_found (e.g. "Bucket not found"), so accept both shapes.
func isNotFound(status int, body string) bool {
	if status == http.StatusNotFound {
		return true
	}
	if status != http.StatusBadRequest {
		return false
	}
	lower := strings.ToLower(body)
	return strings.Contains(lower, "not_found") ||
		strings.Contains(lower, "not found") ||
		strings.Contains(lower, `"statuscode":"404"`) ||
		strings.Contains(lower, `"statuscode":404`)
}

// statusError builds an error naming the method, the object key or bucket,
// and the HTTP status, with at most 512 bytes of the response body. The
// service key is redacted from the body before it can reach a log line.
func (s *Supabase) statusError(method, what string, resp *http.Response) error {
	return s.statusErrorBody(method, what, resp.StatusCode, readErrorBody(resp))
}

func (s *Supabase) statusErrorBody(method, what string, status int, text string) error {
	if s.serviceKey != "" {
		text = strings.ReplaceAll(text, s.serviceKey, "[redacted]")
	}
	if text != "" {
		return fmt.Errorf("supabase storage: %s %s: status %d: %s", method, what, status, text)
	}
	return fmt.Errorf("supabase storage: %s %s: status %d", method, what, status)
}

func (s *Supabase) describeKey(key string) string {
	return fmt.Sprintf("bucket %q key %q", s.bucket, key)
}

func (s *Supabase) describeBucket() string {
	return fmt.Sprintf("bucket %q", s.bucket)
}

// Put implements BlobStore. Uploads are capped at 25MB by the API layer
// (MaxPDFMB) and extracted text is capped in the worker, so buffering
// the body with io.ReadAll to set ContentLength is safe here.
func (s *Supabase) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := validateKey(key); err != nil {
		return 0, err
	}
	if r == nil {
		return 0, fmt.Errorf("blobstore: reader is required")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, fmt.Errorf("blobstore: supabase put %s: read: %w", s.describeKey(key), err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	req, err := s.newRequest(ctx, http.MethodPost, s.objectURL(key), bytes.NewReader(data))
	if err != nil {
		return 0, fmt.Errorf("blobstore: supabase put %s: %w", s.describeKey(key), err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("x-upsert", "true")
	req.ContentLength = int64(len(data))
	resp, err := s.client().Do(req)
	if err != nil {
		return 0, fmt.Errorf("blobstore: supabase put %s: %w", s.describeKey(key), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return 0, s.statusError(http.MethodPost, s.describeKey(key), resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return int64(len(data)), nil
}

// Get implements BlobStore.
func (s *Supabase) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateKey(key); err != nil {
		return nil, err
	}
	req, err := s.newRequest(ctx, http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return nil, fmt.Errorf("blobstore: supabase get %s: %w", s.describeKey(key), err)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("blobstore: supabase get %s: %w", s.describeKey(key), err)
	}
	if resp.StatusCode != http.StatusOK {
		body := readErrorBody(resp)
		if isNotFound(resp.StatusCode, body) {
			return nil, fmt.Errorf("%w: %q", ErrNotExist, key)
		}
		return nil, s.statusErrorBody(http.MethodGet, s.describeKey(key), resp.StatusCode, body)
	}
	return resp.Body, nil
}

// Delete implements BlobStore. Supabase deletes via the bulk endpoint
// with a prefixes list; deleting a missing object is not an error.
func (s *Supabase) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateKey(key); err != nil {
		return err
	}
	// Prefixes must match the cleaned key Put stored under.
	payload, err := json.Marshal(map[string][]string{"prefixes": {gopath.Clean(key)}})
	if err != nil {
		return fmt.Errorf("blobstore: supabase delete %s: %w", s.describeKey(key), err)
	}
	req, err := s.newRequest(ctx, http.MethodDelete, s.objectBaseURL(), bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("blobstore: supabase delete %s: %w", s.describeKey(key), err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("blobstore: supabase delete %s: %w", s.describeKey(key), err)
	}
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return nil
	}
	body := readErrorBody(resp)
	if isNotFound(resp.StatusCode, body) {
		return nil
	}
	return s.statusErrorBody(http.MethodDelete, s.describeKey(key), resp.StatusCode, body)
}

// Exists implements BlobStore.
func (s *Supabase) Exists(ctx context.Context, key string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := validateKey(key); err != nil {
		return false, err
	}
	req, err := s.newRequest(ctx, http.MethodHead, s.objectURL(key), nil)
	if err != nil {
		return false, fmt.Errorf("blobstore: supabase head %s: %w", s.describeKey(key), err)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return false, fmt.Errorf("blobstore: supabase head %s: %w", s.describeKey(key), err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		_, _ = io.Copy(io.Discard, resp.Body)
		return true, nil
	case http.StatusNotFound, http.StatusBadRequest:
		// HEAD has no body to inspect; Storage answers 400 (not 404)
		// for a missing object in some versions. Auth failures are
		// 401/403 and still surface below.
		_, _ = io.Copy(io.Discard, resp.Body)
		return false, nil
	default:
		return false, s.statusError(http.MethodHead, s.describeKey(key), resp)
	}
}

// Ping reports whether the bucket exists and is reachable (readyz).
func (s *Supabase) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := s.newRequest(ctx, http.MethodGet, s.bucketURL(), nil)
	if err != nil {
		return fmt.Errorf("blobstore: supabase ping %s: %w", s.describeBucket(), err)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("blobstore: supabase ping %s: %w", s.describeBucket(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return s.statusError(http.MethodGet, s.describeBucket(), resp)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// getBucketPublic fetches the bucket and reports whether it is public.
// exists=false means the API answered 404.
func (s *Supabase) getBucketPublic(ctx context.Context) (exists bool, public bool, err error) {
	req, err := s.newRequest(ctx, http.MethodGet, s.bucketURL(), nil)
	if err != nil {
		return false, false, fmt.Errorf("blobstore: supabase get bucket %s: %w", s.describeBucket(), err)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return false, false, fmt.Errorf("blobstore: supabase get bucket %s: %w", s.describeBucket(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body := readErrorBody(resp)
		if isNotFound(resp.StatusCode, body) {
			return false, false, nil
		}
		return false, false, s.statusErrorBody(http.MethodGet, s.describeBucket(), resp.StatusCode, body)
	}
	var body struct {
		Public bool `json:"public"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false, false, fmt.Errorf("blobstore: supabase get bucket %s: decode: %w", s.describeBucket(), err)
	}
	return true, body.Public, nil
}

// EnsureBucket creates the bucket as private if it does not exist, and
// refuses to use an existing public bucket for private blobs.
func (s *Supabase) EnsureBucket(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	exists, public, err := s.getBucketPublic(ctx)
	if err != nil {
		return err
	}
	if exists {
		if public {
			return fmt.Errorf("blobstore: supabase bucket %q is public; refusing to use a public bucket for private blobs", s.bucket)
		}
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"id":     s.bucket,
		"name":   s.bucket,
		"public": false,
	})
	if err != nil {
		return fmt.Errorf("blobstore: supabase create bucket %s: %w", s.describeBucket(), err)
	}
	req, err := s.newRequest(ctx, http.MethodPost, s.bucketsURL(), bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("blobstore: supabase create bucket %s: %w", s.describeBucket(), err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("blobstore: supabase create bucket %s: %w", s.describeBucket(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusConflict {
		// Already-exists race: another process created it first.
		// Drain the error body, then re-check and verify it is private.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		exists, public, err := s.getBucketPublic(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("blobstore: supabase create bucket %s: status %d and bucket still missing on re-check", s.describeBucket(), resp.StatusCode)
		}
		if public {
			return fmt.Errorf("blobstore: supabase bucket %q is public; refusing to use a public bucket for private blobs", s.bucket)
		}
		return nil
	}
	return s.statusError(http.MethodPost, s.describeBucket(), resp)
}
