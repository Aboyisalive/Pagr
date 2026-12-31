// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// statusRecorder captures the response status for logging and recovery.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.wrote {
		return
	}
	r.wrote = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(payload []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(payload)
}

// Flush implements http.Flusher so SSE handlers can push tokens through
// the logging/recovery middleware instead of buffering to the end of
// the stream. A flush commits the status line (200 unless already set).
func (r *statusRecorder) Flush() {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the underlying writer for http.ResponseController
// (deadlines, flushing) through the middleware stack.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// requestIDHeader mirrors the chi request ID (context only by default)
// into the X-Request-Id response header so clients can quote it in reports.
func requestIDHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := middleware.GetReqID(r.Context()); id != "" {
			w.Header().Set(middleware.RequestIDHeader, id)
		}
		next.ServeHTTP(w, r)
	})
}

// requestLogger logs one structured line per request: method, path (never
// the query string), status, duration and the chi request ID.
func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			recorder := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(recorder, r)
			status := recorder.status
			if status == 0 {
				status = http.StatusOK
			}
			logger.InfoContext(r.Context(), "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", middleware.GetReqID(r.Context()),
			)
		})
	}
}

// panicRecovery converts panics into a generic 500 problem and logs them.
func panicRecovery(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			recorder := &statusRecorder{ResponseWriter: w}
			defer func() {
				if recovered := recover(); recovered != nil {
					logger.ErrorContext(r.Context(), "panic recovered",
						"error", recovered,
						"request_id", middleware.GetReqID(r.Context()),
					)
					if !recorder.wrote {
						WriteInternalError(recorder, r)
					}
				}
			}()
			next.ServeHTTP(recorder, r)
		})
	}
}

// chatStreamTimeout bounds one cited-chat SSE stream (Phase 5B). Model
// answers legitimately run past the default request timeout, so the
// streaming route gets this longer budget instead; client disconnect
// still cancels immediately via the request context.
const chatStreamTimeout = 10 * time.Minute

var chatStreamPath = regexp.MustCompile(`^/api/v1/chats/[^/]+/messages$`)

// Server-side output generation is one provider call; it gets the
// same long budget as a chat stream.
var generationPath = regexp.MustCompile(`^/api/v1/(notebooks/[^/]+/outputs|outputs/[^/]+/regenerate)$`)

// captureOCRTimeout bounds one per-page OCR call: the sidecar may
// wait up to 60s for its single OCR slot, then OCR a page in up to
// 30s. 120s covers both with slack while still failing a hung page.
const captureOCRTimeout = 2 * time.Minute

var captureOCRPath = regexp.MustCompile(`^/api/v1/notebooks/[^/]+/captures/ocr$`)

// requestTimeout bounds the request context. Handlers must respect
// r.Context(). The chat streaming route (POST /chats/{id}/messages)
// gets chatStreamTimeout so a long model answer is not killed at the
// default deadline; every other route keeps the configured timeout.
func requestTimeout(timeout time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			budget := timeout
			if r.Method == http.MethodPost && (chatStreamPath.MatchString(r.URL.Path) || generationPath.MatchString(r.URL.Path)) && budget < chatStreamTimeout {
				budget = chatStreamTimeout
			}
			if r.Method == http.MethodPost && captureOCRPath.MatchString(r.URL.Path) && budget < captureOCRTimeout {
				budget = captureOCRTimeout
			}
			ctx, cancel := context.WithTimeout(r.Context(), budget)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// devCORS allows exactly one origin (the configured dev frontend) and only
// when enabled (dev environment). It answers preflight requests itself.
func devCORS(enabled bool, origin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !enabled || origin == "" || r.Header.Get("Origin") != origin {
				next.ServeHTTP(w, r)
				return
			}
			headers := w.Header()
			headers.Set("Access-Control-Allow-Origin", origin)
			headers.Set("Access-Control-Allow-Credentials", "true")
			headers.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			headers.Set("Access-Control-Allow-Headers", "Content-Type, X-Pagr-CSRF, Authorization")
			headers.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// csrfProtect guards mutating /api/v1 requests (build plan Phase 2): a
// custom X-Pagr-CSRF header is required (a cross-site form cannot set it
// without a CORS preflight), and when an Origin header is present it must
// match the configured allowed origin or the request's own host.
func (s *Server) csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if len(r.URL.Path) < 8 || r.URL.Path[:8] != "/api/v1/" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("X-Pagr-CSRF") == "" {
			WriteForbidden(w, r, "missing X-Pagr-CSRF header")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			allowed := origin == s.allowedOrigin || origin == s.corsOrigin ||
				origin == "http://"+r.Host || origin == "https://"+r.Host
			if !allowed {
				WriteForbidden(w, r, "origin not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
