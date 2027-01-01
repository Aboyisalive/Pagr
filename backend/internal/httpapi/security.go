// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Security headers + per-client rate limiting beyond auth (Phase 7).
// The API serves JSON/SSE/file bytes only, so the CSP can deny
// everything; the web app is served by Caddy/Vite with its own
// headers (see deploy/Caddyfile). HSTS is sent only when cookies are
// Secure (production behind HTTPS), never on plain-http dev.

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(self), microphone=(self), geolocation=(), payment=()")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.secureCookies {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			// Authenticated API data must not sit in shared caches.
			// SSE sets its own Cache-Control later only if unset
			// semantics allow: startSSE overwrites with no-cache,
			// which is compatible.
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// RateLimitConfig bounds expensive per-client operations. Zero fields
// fall back to defaults; a negative limit disables that bucket.
type RateLimitConfig struct {
	ChatLimit       int           // POST /chats/{id}/messages per window
	GenerationLimit int           // output generate/regenerate/retry, summarize
	RetrieveLimit   int           // POST /notebooks/{id}/retrieve
	IngestLimit     int           // POST /notebooks/{id}/sources (Phase 12)
	CaptureLimit    int           // POST /notebooks/{id}/captures[/ocr] (Phase 1B)
	DictationLimit  int           // POST /dictation/transcribe (cloud dictation)
	Window          time.Duration // shared fixed window
}

func (c RateLimitConfig) withDefaults() RateLimitConfig {
	if c.ChatLimit == 0 {
		c.ChatLimit = 30
	}
	if c.GenerationLimit == 0 {
		c.GenerationLimit = 10
	}
	if c.RetrieveLimit == 0 {
		c.RetrieveLimit = 60
	}
	if c.IngestLimit == 0 {
		c.IngestLimit = 20
	}
	if c.CaptureLimit == 0 {
		c.CaptureLimit = 30
	}
	if c.DictationLimit == 0 {
		c.DictationLimit = 20
	}
	if c.Window <= 0 {
		c.Window = time.Minute
	}
	return c
}

type rateBucket struct {
	start time.Time
	count int
}

// clientLimiter is an in-memory fixed-window limiter keyed by
// bucket + client identity (IP + hashed session cookie, so one
// account behind a shared NAT does not starve others, and the raw
// token is never stored). Per-process for MVP, like AuthLimiter.
type clientLimiter struct {
	mu      sync.Mutex
	cfg     RateLimitConfig
	now     func() time.Time
	buckets map[string]*rateBucket
}

func newClientLimiter(cfg RateLimitConfig) *clientLimiter {
	return &clientLimiter{cfg: cfg.withDefaults(), now: time.Now, buckets: map[string]*rateBucket{}}
}

func (l *clientLimiter) allow(key string, limit int) (bool, time.Duration) {
	if l == nil || limit < 0 {
		return true, 0
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) > 10000 {
		for k, b := range l.buckets {
			if !now.Before(b.start.Add(l.cfg.Window)) {
				delete(l.buckets, k)
			}
		}
	}
	b := l.buckets[key]
	if b == nil || !now.Before(b.start.Add(l.cfg.Window)) {
		l.buckets[key] = &rateBucket{start: now, count: 1}
		return true, 0
	}
	if b.count >= limit {
		return false, b.start.Add(l.cfg.Window).Sub(now)
	}
	b.count++
	return true, 0
}

var (
	chatMessagePath = regexp.MustCompile(`^/api/v1/chats/[^/]+/messages$`)
	generationPaths = []*regexp.Regexp{
		regexp.MustCompile(`^/api/v1/notebooks/[^/]+/outputs$`),
		regexp.MustCompile(`^/api/v1/notebooks/[^/]+/outputs/client$`),
		regexp.MustCompile(`^/api/v1/outputs/[^/]+/regenerate$`),
		regexp.MustCompile(`^/api/v1/outputs/[^/]+/retry$`),
		regexp.MustCompile(`^/api/v1/outputs/[^/]+/attempts$`),
		regexp.MustCompile(`^/api/v1/sources/[^/]+/summarize$`),
		regexp.MustCompile(`^/api/v1/sources/[^/]+/summary/client$`),
	}
	ingestPath    = regexp.MustCompile(`^/api/v1/notebooks/[^/]+/(sources|voice-notes)$`)
	capturePath   = regexp.MustCompile(`^/api/v1/notebooks/[^/]+/captures(/ocr)?$`)
	retrievePath  = regexp.MustCompile(`^/api/v1/notebooks/[^/]+/retrieve$`)
	dictationPath = regexp.MustCompile(`^/api/v1/dictation/transcribe$`)
)

// rateLimitBucket classifies a request; "" means unlimited here
// (auth has its own limiter; reads are cheap and session-gated).
func (l *clientLimiter) bucketFor(r *http.Request) (string, int) {
	if r.Method != http.MethodPost {
		return "", 0
	}
	switch {
	case chatMessagePath.MatchString(r.URL.Path):
		return "chat", l.cfg.ChatLimit
	case retrievePath.MatchString(r.URL.Path):
		return "retrieve", l.cfg.RetrieveLimit
	case ingestPath.MatchString(r.URL.Path):
		return "ingest", l.cfg.IngestLimit
	case capturePath.MatchString(r.URL.Path):
		return "capture", l.cfg.CaptureLimit
	case dictationPath.MatchString(r.URL.Path):
		return "dictation", l.cfg.DictationLimit
	}
	for _, re := range generationPaths {
		if re.MatchString(r.URL.Path) {
			return "generation", l.cfg.GenerationLimit
		}
	}
	return "", 0
}

func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bucket, limit := s.clientLimiter.bucketFor(r)
		if bucket == "" {
			next.ServeHTTP(w, r)
			return
		}
		identity := s.clientIP(r)
		if cookie, err := r.Cookie(s.cookieName); err == nil && cookie.Value != "" {
			sum := sha256.Sum256([]byte(cookie.Value))
			identity += ":" + hex.EncodeToString(sum[:8])
		}
		allowed, retry := s.clientLimiter.allow(bucket+":"+identity, limit)
		if !allowed {
			secs := int(retry.Seconds())
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			WriteProblem(w, r, ProblemDetails{
				Status: http.StatusTooManyRequests,
				Title:  "Too Many Requests",
				Detail: "too many requests; try again later",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}
