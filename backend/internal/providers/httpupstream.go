// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Per-call timeouts. Streaming Chat gets no added deadline (the caller's
// context bounds it); one-shot calls are bounded here.
const (
	listModelsTimeout = 30 * time.Second
	completeTimeout   = 120 * time.Second
)

// maxErrorBodyBytes caps how much of an upstream error body we read.
const maxErrorBodyBytes = 64 << 10

// maxJSONBodyBytes caps non-streaming response bodies (models, complete).
const maxJSONBodyBytes = 10 << 20

// upstreamClient is the small shared HTTP core for the adapters.
type upstreamClient struct {
	baseURL    string
	apiKey     string // secret: never logged, scrubbed from errors
	headers    map[string]string
	httpClient *http.Client
}

func (u *upstreamClient) client() *http.Client {
	if u.httpClient != nil {
		return u.httpClient
	}
	return SafeHTTPClient(DefaultSSRFGuard())
}

// joinURL concatenates base + path (base has no trailing slash).
func (u *upstreamClient) joinURL(path string) string {
	return strings.TrimSuffix(u.baseURL, "/") + "/" + strings.TrimPrefix(path, "/")
}

// newJSONRequest marshals body (nil for no body) and applies bearer auth
// plus any configured extra headers.
func (u *upstreamClient) newJSONRequest(ctx context.Context, method, path string, body any, bearer bool) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, &ProviderError{
				Code:    ErrUnsupportedRequest,
				Message: "cannot encode provider request",
				Err:     err,
			}
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.joinURL(path), reader)
	if err != nil {
		return nil, &ProviderError{
			Code:    ErrUpstreamError,
			Message: "cannot build provider request",
			Err:     err,
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer && u.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.apiKey)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, value := range u.headers {
		req.Header.Set(name, value)
	}
	return req, nil
}

// do performs the request, mapping transport failures and non-2xx
// statuses to typed errors. On success the caller owns resp.Body.
func (u *upstreamClient) do(req *http.Request) (*http.Response, error) {
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, transportError(err, u.apiKey)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() { _ = resp.Body.Close() }()
		raw, _ := readLimited(resp.Body, maxErrorBodyBytes)
		body := scrubString(string(raw), u.apiKey)
		return nil, MapHTTPError(resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	return resp, nil
}

// timedCtx bounds a one-shot call without shortening a tighter caller
// deadline (context.WithTimeout keeps the earlier of the two).
func timedCtx(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}

// decodeJSONBody reads and decodes a capped non-streaming JSON body.
func decodeJSONBody(resp *http.Response, dst any, secret string) error {
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body, maxJSONBodyBytes)
	if err != nil {
		return transportError(err, secret)
	}
	if int64(len(raw)) > maxJSONBodyBytes {
		return &ProviderError{
			Code:    ErrUpstreamError,
			Message: fmt.Sprintf("provider response exceeds %d bytes", maxJSONBodyBytes),
		}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return &ProviderError{
			Code:    ErrUpstreamError,
			Message: "cannot decode provider response",
			Err:     err,
		}
	}
	return nil
}
