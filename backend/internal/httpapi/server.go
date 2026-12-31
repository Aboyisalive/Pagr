// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
	"github.com/Aboyisalive/Pagr/backend/internal/websearch"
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
	// Pool backs auth/notebook handlers; nil means those endpoints 503.
	Pool *pgxpool.Pool
	// CookieName is the session cookie name; empty means pagr_session.
	CookieName string
	// SecureCookies sets the Secure attribute (production).
	SecureCookies bool
	// AllowedOrigin is the expected Origin for CSRF checks (BaseURL origin).
	AllowedOrigin string
	// PasswordParams configures argon2id; zero means defaults.
	PasswordParams auth.PasswordParams
	// SessionTTL is the sliding session lifetime; 0 means 30 days.
	SessionTTL time.Duration
	// Limiter rate-limits auth endpoints; nil means defaults.
	// In-memory/per-process for MVP (see auth.AuthLimiter).
	Limiter *auth.AuthLimiter
	// MasterKey (32 bytes) encrypts provider credentials at rest;
	// connection endpoints 503 when it (or the pool) is unset.
	MasterKey []byte
	// MetaBaseURL overrides the Meta preset base URL.
	MetaBaseURL string
	// SSRFGuard validates user-supplied provider base URLs; nil means
	// the strict production guard. Tests inject a permissive guard.
	SSRFGuard *providers.SSRFGuard
	// ProviderFactory builds resolved providers; nil means the real
	// adapters. Tests inject fakes.
	ProviderFactory func(cfg providers.Config) (providers.Provider, error)
	// BaseURL is the app (frontend) base URL used to build the OAuth
	// callback return redirects; empty falls back to AllowedOrigin,
	// then CORSOrigin.
	BaseURL string
	// Phase 3B OAuth configuration, passed to the connection service.
	// OpenRouterCallbackURL / ChatGPTCallbackURL are the redirect URIs
	// registered with the providers (provider redirects land there with
	// code+state). ChatGPTEnabled gates Sign in with ChatGPT
	// (PAGR_CHATGPT_SIWC_ENABLED); ChatGPTHostID is the persistent
	// PAGR_CHATGPT_HOST_ID.
	OpenRouterCallbackURL string
	ChatGPTCallbackURL    string
	ChatGPTEnabled        bool
	ChatGPTHostID         string
	// Phase 4B ingestion wiring. Blobs stores uploads/extracted text;
	// Enqueuer queues River jobs; MaxPDFBytes caps PDF uploads
	// (0 means 25 MiB). Source mutation endpoints 503 without them.
	Blobs       blobstore.BlobStore
	Enqueuer    IngestEnqueuer
	MaxPDFBytes int64
	// Embedder embeds retrieval queries via the sidecar (Phase 5A);
	// nil means POST /notebooks/{id}/retrieve answers 503.
	Embedder retrieval.Embedder
	// RetrievalMinScore is the cited-chat relevance floor on cosine
	// similarity (PAGR_RETRIEVAL_MIN_SCORE; see chat.Relevant). 0 means
	// the 0.02 default; negative disables the threshold.
	RetrievalMinScore float64
	// RateLimits bounds chat/generation/retrieve per client;
	// zero means defaults (see security.go).
	RateLimits RateLimitConfig
	// WebCrossReference enables the Phase 5 web cross-reference in
	// cited chat (PAGR_WEB_CROSS_REFERENCE, default true in config;
	// main passes it through). False keeps sources-only chat with
	// the deterministic below-threshold refusal. The zero value is
	// off so tests opt in explicitly with a fake WebSearcher.
	WebCrossReference bool
	// WebSearcher runs web searches for cross-referencing; nil with
	// WebCrossReference on means the default DuckDuckGo searcher.
	// Tests inject a fake.
	WebSearcher websearch.Searcher
	// Sidecar, when set, is probed by /readyz (Phase 12). Nil means
	// the sidecar check reports not_configured.
	Sidecar Pinger
	// Converter, when set, is probed by /readyz like the sidecar:
	// a failed ping makes the instance not-ready. Nil means the
	// converter check reports not_configured (the sidecar then falls
	// back to a local LibreOffice install).
	Converter Pinger
	// WorkerBacklog, when set, reports the age of the oldest waiting
	// River job for /readyz. It never affects readiness: a long age
	// or a query error only degrades the worker check. Nil means
	// the worker check reports not_configured.
	WorkerBacklog func(ctx context.Context) (oldestSeconds float64, hasBacklog bool, err error)
	// TrustedProxies lists CIDRs whose X-Forwarded-For header is
	// trusted when resolving the client IP for rate limiting (see
	// Server.clientIP). Empty/nil trusts nobody: the peer IP only.
	TrustedProxies []netip.Prefix
	// VoiceEnabled gates Phase 1C voice capture
	// (PAGR_FEATURE_VOICE_ENABLED, default false): the mic UI via
	// GET /api/v1/config and the voice create endpoints. Playback of
	// existing voice audio is not gated.
	VoiceEnabled bool
	// CaptureEnabled gates Phase 1B camera capture
	// (PAGR_FEATURE_CAPTURE_ENABLED, default false). Capture also
	// requires OCREnabled; endpoints answer 403 unless both are on.
	// Existing capture page images stay readable while off.
	CaptureEnabled bool
	// OCREnabled (PAGR_FEATURE_OCR_ENABLED, default false) is the
	// OCR half of the capture gate and reports camera_capture in
	// GET /api/v1/config only together with CaptureEnabled.
	OCREnabled bool
	// CaptureQuotaBytes caps total capture page bytes per user
	// (PAGR_CAPTURE_QUOTA_BYTES; 0 means the 500 MiB default).
	CaptureQuotaBytes int64
	// CaptureOCR runs per-page OCR for capture review; nil means
	// the capture OCR endpoint answers 503.
	CaptureOCR CaptureOCRExtractor
	// StudyEnabled gates Stage 2 study generation
	// (PAGR_FEATURE_STUDY_ENABLED, default false): flashcards/quiz
	// generation and the study item/attempt/review endpoints, via
	// GET /api/v1/config for the UI.
	StudyEnabled bool
}

// defaultCaptureQuotaBytes mirrors config.defaultCaptureQuota.
const defaultCaptureQuotaBytes = 524288000

// IngestEnqueuer queues ingestion jobs (ingest.Client in production).
// EnqueueIngestTx inserts the job inside the caller's transaction (used
// by atomic source creation).
type IngestEnqueuer interface {
	ingest.Enqueuer
	EnqueueIngest(ctx context.Context, sourceID pgtype.UUID) error
	EnqueueIngestTx(ctx context.Context, tx pgx.Tx, sourceID pgtype.UUID) error
	// EnqueueGenerateOutput queues a Phase 10 generation job.
	EnqueueGenerateOutput(ctx context.Context, args outputs.Args) error
}

// Server is the HTTP API server: middleware, health probes, and (via the
// generated OpenAPI interface) the v1 endpoints.
type Server struct {
	logger         *slog.Logger
	db             DBPinger
	dev            bool
	corsOrigin     string
	requestTimeout time.Duration
	pool           *pgxpool.Pool
	queries        *db.Queries
	cookieName     string
	secureCookies  bool
	allowedOrigin  string
	passwordParams auth.PasswordParams
	sessionTTL     time.Duration
	limiter        *auth.AuthLimiter
	connSvc        connectionService
	chatgptEnabled bool
	voiceEnabled   bool
	captureEnabled bool
	ocrEnabled     bool
	captureQuota   int64
	captureOCR     CaptureOCRExtractor
	studyEnabled   bool
	baseURL        string
	blobs          blobstore.BlobStore
	enqueuer       IngestEnqueuer
	maxPDFBytes    int64
	retriever      *retrieval.Service
	retrievalMin   float64
	webCrossRef    bool
	webSearcher    websearch.Searcher
	sidecar        Pinger
	converter      Pinger
	workerBacklog  func(ctx context.Context) (oldestSeconds float64, hasBacklog bool, err error)
	clientLimiter  *clientLimiter
	trustedProxies []netip.Prefix
	// userResolver, when set, replaces requireUser for the OAuth
	// handlers. Test seam only: handler tests stub the authenticated
	// user/session so they can run without a database while the
	// provider layer is stubbed behind connSvc. Production wiring
	// always leaves it nil (real session lookup).
	userResolver func(w http.ResponseWriter, r *http.Request) (db.User, db.Session, bool)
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
	cookieName := opts.CookieName
	if cookieName == "" {
		cookieName = "pagr_session"
	}
	ttl := opts.SessionTTL
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}
	params := opts.PasswordParams
	if params == (auth.PasswordParams{}) {
		params = auth.DefaultPasswordParams()
	}
	limiter := opts.Limiter
	if limiter == nil {
		limiter = auth.NewAuthLimiter(auth.AuthLimiterConfig{})
	}
	var queries *db.Queries
	if opts.Pool != nil {
		queries = db.New(opts.Pool)
	}
	var connSvc connectionService
	if queries != nil && len(opts.MasterKey) == providers.KeySize {
		if ring, err := providers.NewSingleKeyCipher(opts.MasterKey); err != nil {
			logger.Warn("provider connection service disabled: invalid master key",
				"error", providers.ScrubString(err.Error(), string(opts.MasterKey)))
		} else {
			connSvc = providers.NewConnectionService(queries, ring, providers.ConnectionOptions{
				Guard:                 opts.SSRFGuard,
				MetaBaseURL:           opts.MetaBaseURL,
				ProviderFactory:       opts.ProviderFactory,
				Logger:                logger,
				OpenRouterCallbackURL: opts.OpenRouterCallbackURL,
				ChatGPTEnabled:        opts.ChatGPTEnabled,
				ChatGPTCallbackURL:    opts.ChatGPTCallbackURL,
				ChatGPTHostID:         opts.ChatGPTHostID,
			})
		}
	}
	var retriever *retrieval.Service
	if queries != nil && opts.Embedder != nil {
		retriever = &retrieval.Service{Queries: queries, Embedder: opts.Embedder}
	}
	retrievalMin := opts.RetrievalMinScore
	if retrievalMin == 0 {
		retrievalMin = 0.02 // config.defaultRetrievalMin
	} else if retrievalMin < 0 {
		retrievalMin = 0 // threshold disabled
	}
	captureQuota := opts.CaptureQuotaBytes
	if captureQuota <= 0 {
		captureQuota = defaultCaptureQuotaBytes
	}
	webSearcher := opts.WebSearcher
	if opts.WebCrossReference && webSearcher == nil {
		webSearcher = websearch.NewDuckDuckGo(nil)
	}
	return &Server{
		logger:         logger,
		db:             opts.DB,
		dev:            opts.Dev,
		corsOrigin:     opts.CORSOrigin,
		requestTimeout: timeout,
		pool:           opts.Pool,
		queries:        queries,
		cookieName:     cookieName,
		secureCookies:  opts.SecureCookies,
		allowedOrigin:  opts.AllowedOrigin,
		passwordParams: params,
		sessionTTL:     ttl,
		limiter:        limiter,
		connSvc:        connSvc,
		chatgptEnabled: opts.ChatGPTEnabled,
		voiceEnabled:   opts.VoiceEnabled,
		captureEnabled: opts.CaptureEnabled,
		ocrEnabled:     opts.OCREnabled,
		captureQuota:   captureQuota,
		captureOCR:     opts.CaptureOCR,
		studyEnabled:   opts.StudyEnabled,
		baseURL:        strings.TrimSuffix(opts.BaseURL, "/"),
		blobs:          opts.Blobs,
		enqueuer:       opts.Enqueuer,
		maxPDFBytes:    opts.MaxPDFBytes,
		retriever:      retriever,
		retrievalMin:   retrievalMin,
		webCrossRef:    opts.WebCrossReference,
		webSearcher:    webSearcher,
		sidecar:        opts.Sidecar,
		converter:      opts.Converter,
		workerBacklog:  opts.WorkerBacklog,
		clientLimiter:  newClientLimiter(opts.RateLimits),
		trustedProxies: opts.TrustedProxies,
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
	r.Use(s.securityHeaders)
	r.Use(devCORS(s.dev, s.corsOrigin))
	r.Use(s.csrfProtect)
	r.Use(s.rateLimit)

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
