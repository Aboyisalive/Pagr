// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// DefaultRequestTimeout bounds a request when Options.RequestTimeout is 0.
const DefaultRequestTimeout = 30 * time.Second

// readyTimeout bounds the database ping behind /readyz.
const readyTimeout = 2 * time.Second

// DBPinger is the subset of *pgxpool.Pool that /readyz needs.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// Options configures the HTTP server.
type Options struct {
	Logger *slog.Logger
	// DB may be nil; /readyz then reports not-ready.
	DB DBPinger
	// Dev enables the single-origin CORS allowlist (dev only).
	Dev bool
	// CORSOrigin is the one allowed dev origin, e.g. http://localhost:5173.
	CORSOrigin string
	// RequestTimeout bounds each request context; 0 means DefaultRequestTimeout.
	RequestTimeout time.Duration
}

// Server is the HTTP API server: middleware, health probes, and (via the
// generated OpenAPI interface) the v1 endpoints.
type Server struct {
	logger         *slog.Logger
	db             DBPinger
	dev            bool
	corsOrigin     string
	requestTimeout time.Duration
}

// NewServer builds a Server from opts, applying defaults.
func NewServer(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	timeout := opts.RequestTimeout
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	return &Server{
		logger:         logger,
		db:             opts.DB,
		dev:            opts.Dev,
		corsOrigin:     opts.CORSOrigin,
		requestTimeout: timeout,
	}
}

// NewRouter returns the configured HTTP handler for the server.
func NewRouter(opts Options) http.Handler {
	return NewServer(opts).Router()
}

// Router builds the chi router with the standard middleware stack.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestIDHeader)
	r.Use(requestLogger(s.logger))
	r.Use(panicRecovery(s.logger))
	r.Use(requestTimeout(s.requestTimeout))
	r.Use(devCORS(s.dev, s.corsOrigin))

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		WriteNotFound(w, req)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		WriteProblem(w, req, ProblemDetails{
			Status: http.StatusMethodNotAllowed,
			Title:  "Method Not Allowed",
		})
	})

	// All spec'd routes (health, ready, auth, notebooks) come from the
	// generated OpenAPI server interface; parameter binding errors are
	// reported as problem details rather than plain text.
	HandlerWithOptions(s, ChiServerOptions{
		BaseRouter: r,
		ErrorHandlerFunc: func(w http.ResponseWriter, req *http.Request, _ error) {
			WriteBadRequest(w, req, "invalid request parameters")
		},
	})
	return r
}
