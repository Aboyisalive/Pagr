// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrorCode is the typed provider-failure taxonomy (build plan Phase 3,
// AI plan section 4.4). The UI maps each code to an action: reconnect,
// add credits, wait, choose another model, switch connection.
type ErrorCode string

const (
	ErrAuthFailed         ErrorCode = "auth_failed"
	ErrNoCredits          ErrorCode = "no_credits"
	ErrRegionBlocked      ErrorCode = "region_blocked"
	ErrRateLimited        ErrorCode = "rate_limited"
	ErrUpstreamError      ErrorCode = "upstream_error"
	ErrModelUnavailable   ErrorCode = "model_unavailable"
	ErrUnsupportedRequest ErrorCode = "unsupported_request"
)

// ProviderError is a typed provider failure. Message must never contain
// credentials; constructors scrub upstream bodies with the API key.
type ProviderError struct {
	Code       ErrorCode
	StatusCode int // upstream HTTP status, 0 when not applicable
	RetryAfter time.Duration
	Message    string
	Err        error // underlying transport error, when any
}

func (e *ProviderError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return string(e.Code)
}

func (e *ProviderError) Unwrap() error { return e.Err }

// Retryable reports whether retrying (with backoff) can plausibly succeed.
func (e *ProviderError) Retryable() bool {
	switch e.Code {
	case ErrRateLimited, ErrUpstreamError:
		return true
	}
	return false
}

// CodeOf extracts the ErrorCode from err (via errors.As), or "" when err
// is not a ProviderError.
func CodeOf(err error) ErrorCode {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// IsCode reports whether err is a ProviderError with the given code.
func IsCode(err error, code ErrorCode) bool { return CodeOf(err) == code }

// retryAfterDuration parses a Retry-After header value (delta-seconds or
// HTTP-date) relative to now.
func retryAfterDuration(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// regionIndicators appear in upstream region/access-denied bodies (for
// example Meta's preview region rejections and OpenRouter data-region
// denials). Matched case-insensitively against the response body.
var regionIndicators = []string{
	"region", "territory", "geographic", "country", "not available in",
	"not supported in", "access denied", "restricted",
}

// MapHTTPError converts an upstream HTTP failure into a typed error.
// body is a (credential-scrubbed) snippet of the response body, used only
// for the region heuristic and a short human message.
func MapHTTPError(status int, retryAfter string, body string) *ProviderError {
	lower := strings.ToLower(body)
	pe := &ProviderError{
		StatusCode: status,
		Message:    upstreamMessage(status, body),
	}
	switch {
	case status == http.StatusUnauthorized:
		pe.Code = ErrAuthFailed
	case status == http.StatusPaymentRequired:
		pe.Code = ErrNoCredits
	case status == http.StatusForbidden:
		if mentionsRegion(lower) {
			pe.Code = ErrRegionBlocked
		} else {
			pe.Code = ErrAuthFailed
		}
	case status == http.StatusNotFound:
		pe.Code = ErrModelUnavailable
	case status == http.StatusBadRequest:
		pe.Code = ErrUnsupportedRequest
	case status == http.StatusTooManyRequests:
		pe.Code = ErrRateLimited
		pe.RetryAfter = retryAfterDuration(retryAfter)
	default:
		// 5xx and anything unexpected: treat as an upstream failure.
		pe.Code = ErrUpstreamError
		if status == http.StatusTooManyRequests {
			pe.RetryAfter = retryAfterDuration(retryAfter)
		}
	}
	if pe.Code == ErrRateLimited && pe.RetryAfter == 0 {
		pe.RetryAfter = 1 * time.Second
	}
	return pe
}

func mentionsRegion(lowerBody string) bool {
	for _, needle := range regionIndicators {
		if strings.Contains(lowerBody, needle) {
			return true
		}
	}
	return false
}

// upstreamMessage builds a short, secret-free message from an upstream
// body: the body's "message"/"error.message" when it is JSON, else a
// trimmed snippet. Length-capped; callers scrub secrets before calling.
func upstreamMessage(status int, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return fmt.Sprintf("provider returned HTTP %d", status)
	}
	if msg := extractJSONMessage(body); msg != "" {
		return truncate(msg, 300)
	}
	return truncate(body, 300)
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// transportError wraps a network/context failure as upstream_error
// (cancellation stays detectable via errors.Is on the wrapped error).
func transportError(err error, secret string) *ProviderError {
	msg := "provider request failed"
	if err != nil {
		msg = scrubString(err.Error(), secret)
	}
	return &ProviderError{
		Code:    ErrUpstreamError,
		Message: truncate(msg, 300),
		Err:     err,
	}
}
