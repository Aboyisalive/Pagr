// SPDX-License-Identifier: AGPL-3.0-only

// Package config parses Pagr environment variables (build plan section 11)
// and fails fast with clear errors on invalid values.
package config

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Environment names accepted for PAGR_ENV.
const (
	EnvDev  = "dev"
	EnvTest = "test"
	EnvProd = "prod"
)

// Blob driver names accepted for PAGR_BLOB_DRIVER. There is no S3
// driver (removed stub): anything else fails validation fast instead
// of silently storing nothing.
const (
	BlobDriverLocal    = "local"
	BlobDriverSupabase = "supabase"
)

// Defaults mirror .env.example / build plan section 11.
const (
	defaultEnv             = EnvDev
	defaultHTTPAddr        = ":8080"
	defaultBaseURL         = "http://localhost:5173"
	defaultDatabaseURL     = "postgres://pagr:pagr@postgres:5432/pagr?sslmode=disable"
	defaultSessionCookie   = "pagr_session"
	defaultSidecarURL      = "http://sidecar:8000"
	defaultBlobDriver      = BlobDriverLocal
	defaultBlobPath        = "/data/blobs"
	defaultMaxPDFMB        = 25
	defaultCallbackURL     = "http://localhost:5173/settings/connections/openrouter"
	defaultChatGPTCallback = "http://localhost:5173/settings/connections/chatgpt"
	defaultMetaBaseURL     = "https://api.meta.ai/v1"
	defaultSupabaseBucket  = "pagr-blobs"
	defaultRetrievalMin    = 0.02
	defaultCaptureQuota    = 524288000 // 500 MiB of capture page images per user
	defaultLogLevel        = "info"
	defaultArgon2Memory    = 64 * 1024 // KiB (64 MiB), build plan Phase 2
	defaultArgon2Iter      = 3
	defaultArgon2Par       = 2
	defaultSessionTTL      = 30 * 24 * time.Hour
	masterKeyBytes         = 32
)

// Config is the validated runtime configuration.
type Config struct {
	Env               string
	HTTPAddr          string
	BaseURL           string
	DatabaseURL       string
	MasterKey         []byte
	SessionCookieName string
	SidecarURL        string
	SidecarSecret     string
	// ConverterURL (PAGR_CONVERTER_URL) is the isolated document
	// converter service. Empty means not configured: the Python
	// sidecar falls back to a local LibreOffice install and /readyz
	// reports the converter check as not_configured.
	ConverterURL          string
	BlobDriver            string
	BlobPath              string
	SupabaseURL           string
	SupabaseServiceKey    string
	SupabaseBucket        string
	MaxPDFMB              int
	OpenRouterCallbackURL string
	// Phase 3 provider settings (build plan section 11). The ChatGPT
	// fields gate the Phase 3B sign-in flow; MetaBaseURL is the preset
	// base for Meta connections.
	ChatGPTSIWCEnabled bool
	ChatGPTCallbackURL string
	ChatGPTHostID      string
	MetaBaseURL        string
	// RetrievalMinScore (PAGR_RETRIEVAL_MIN_SCORE, default 0.02) is
	// the cited-chat relevance floor on cosine similarity, not the
	// RRF score (whose max is ~0.033); see chat.Relevant.
	RetrievalMinScore float64
	// WebCrossReference (PAGR_WEB_CROSS_REFERENCE, default true)
	// enables the Phase 5 web cross-reference: grounded answers are
	// cross-checked against web search and questions the sources do
	// not cover are answered from the web, labelled. Only the
	// question text is sent to the search provider. False restores
	// sources-only chat (below-threshold questions get the
	// deterministic "sources don't cover this" refusal).
	WebCrossReference bool
	// FeatureOCREnabled (PAGR_FEATURE_OCR_ENABLED, default false)
	// enables the Phase 1A OCR route: near-zero-text (scanned) PDFs
	// are queued for sidecar Tesseract OCR instead of failing with
	// the visible scanned-PDF rejection. Off everywhere, including
	// production compose, until real-photo validation passes (see
	// docs/OCR.md).
	FeatureOCREnabled bool
	// FeatureVoiceEnabled (PAGR_FEATURE_VOICE_ENABLED, default false)
	// enables Phase 1C voice capture: the web mic UI and the voice
	// note/source create endpoints. Off everywhere, including
	// production compose, until real-device validation passes (see
	// docs/VOICE.md). Existing voice audio stays playable while off.
	FeatureVoiceEnabled bool
	// FeatureCaptureEnabled (PAGR_FEATURE_CAPTURE_ENABLED, default
	// false) enables Phase 1B camera capture: per-page OCR review and
	// save-as-note/source (docs/CAPTURE.md). Capture also requires
	// FeatureOCREnabled; endpoints answer 403 unless BOTH flags are
	// on. Off everywhere, including production compose, until
	// real-photo validation passes. Existing capture page images
	// stay readable while off.
	FeatureCaptureEnabled bool
	// CaptureQuotaBytes (PAGR_CAPTURE_QUOTA_BYTES, default 500 MiB)
	// caps total capture page-image bytes stored per user.
	CaptureQuotaBytes int64
	// FeatureStudyEnabled (PAGR_FEATURE_STUDY_ENABLED, default
	// false) enables Stage 2 study generation: structured
	// flashcards/quizzes, attempts and review state. Off
	// everywhere, including production compose, until the study
	// UI slices land and validate (see docs/STUDY.md).
	FeatureStudyEnabled bool
	LogLevel            string
	Argon2MemoryKiB     uint32
	Argon2Iterations    uint32
	Argon2Parallelism   uint32
	SessionTTL          time.Duration
	// TrustedProxies (PAGR_TRUSTED_PROXIES) lists CIDRs (or bare IPs,
	// treated as /32 or /128) whose X-Forwarded-For header the server
	// trusts when keying rate limits by client IP. Empty/unset trusts
	// nobody: the peer IP (RemoteAddr) is always the client.
	TrustedProxies []netip.Prefix
}

// IsDev reports whether the environment is dev.
func (c *Config) IsDev() bool { return c.Env == EnvDev }

// IsProd reports whether the environment is production.
func (c *Config) IsProd() bool { return c.Env == EnvProd }

// LogSlogLevel returns the slog.Level for LogLevel.
func (c *Config) LogSlogLevel() slog.Level {
	switch c.LogLevel {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// MaxPDFBytes returns MaxPDFMB in bytes.
func (c *Config) MaxPDFBytes() int64 { return int64(c.MaxPDFMB) * 1024 * 1024 }

// CORSOrigin returns the scheme://host origin of BaseURL, or "" if BaseURL
// cannot be parsed (LoadFrom validates it, so this is only for manually
// constructed configs).
func (c *Config) CORSOrigin() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// String returns a redacted summary safe for logging: secrets and the
// database password are never included.
func (c *Config) String() string {
	return fmt.Sprintf(
		"env=%s http_addr=%s base_url=%s database_url=%s master_key=%s session_cookie_name=%s sidecar_url=%s sidecar_secret=%s converter_url=%s blob_driver=%s blob_path=%s supabase_bucket=%s supabase_service_key=%s max_pdf_mb=%d openrouter_callback_url=%s chatgpt_siwc_enabled=%t chatgpt_callback_url=%s chatgpt_host_id=%s meta_base_url=%s retrieval_min_score=%g web_cross_reference=%t feature_ocr_enabled=%t feature_voice_enabled=%t feature_capture_enabled=%t capture_quota_bytes=%d feature_study_enabled=%t log_level=%s argon2_memory_kib=%d argon2_iterations=%d argon2_parallelism=%d session_ttl=%s trusted_proxies=%s",
		c.Env, c.HTTPAddr, c.BaseURL, redactURL(c.DatabaseURL), keyStatus(c.MasterKey),
		c.SessionCookieName, c.SidecarURL, secretStatus(c.SidecarSecret), c.ConverterURL,
		c.BlobDriver, c.BlobPath, c.SupabaseBucket, secretStatus(c.SupabaseServiceKey), c.MaxPDFMB, c.OpenRouterCallbackURL,
		c.ChatGPTSIWCEnabled, c.ChatGPTCallbackURL, secretStatus(c.ChatGPTHostID), c.MetaBaseURL,
		c.RetrievalMinScore, c.WebCrossReference, c.FeatureOCREnabled, c.FeatureVoiceEnabled, c.FeatureCaptureEnabled, c.CaptureQuotaBytes, c.FeatureStudyEnabled, c.LogLevel, c.Argon2MemoryKiB, c.Argon2Iterations,
		c.Argon2Parallelism, c.SessionTTL, trustedProxiesStatus(c.TrustedProxies),
	)
}

func keyStatus(key []byte) string {
	if len(key) == 0 {
		return "unset"
	}
	return "set"
}

func secretStatus(secret string) string {
	if secret == "" {
		return "unset"
	}
	return "set"
}

func trustedProxiesStatus(prefixes []netip.Prefix) string {
	if len(prefixes) == 0 {
		return "unset"
	}
	parts := make([]string, len(prefixes))
	for i, p := range prefixes {
		parts[i] = p.String()
	}
	return strings.Join(parts, ",")
}

// parseTrustedProxies parses PAGR_TRUSTED_PROXIES: a comma-separated
// list of CIDRs or bare IPs (bare IPs become /32 or /128). An empty
// value trusts nobody (nil). Any invalid entry is an error naming the
// entry, so a typo fails fast instead of silently mistrusting (or
// trusting) the wrong peers.
func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var prefixes []netip.Prefix
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("PAGR_TRUSTED_PROXIES: invalid entry %q: empty entry", entry)
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("PAGR_TRUSTED_PROXIES: invalid entry %q: %w", entry, err)
			}
			if prefix.Addr().Zone() != "" {
				return nil, fmt.Errorf("PAGR_TRUSTED_PROXIES: invalid entry %q: zones are not supported", entry)
			}
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("PAGR_TRUSTED_PROXIES: invalid entry %q: %w", entry, err)
		}
		if addr.Zone() != "" {
			return nil, fmt.Errorf("PAGR_TRUSTED_PROXIES: invalid entry %q: zones are not supported", entry)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

func redactURL(raw string) string {
	if raw == "" {
		return "unset"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "set"
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); hasPassword {
			u.User = url.UserPassword(u.User.Username(), "redacted")
		}
	}
	return u.String()
}

// Load reads configuration from the process environment.
func Load() (*Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom reads configuration using lookup (os.LookupEnv in production,
// a map lookup in tests). Unset variables fall back to the defaults from
// .env.example; variables that are required in prod must be set explicitly.
func LoadFrom(lookup func(string) (string, bool)) (*Config, error) {
	get := func(name, fallback string) string {
		if value, ok := lookup(name); ok && value != "" {
			return value
		}
		return fallback
	}
	getRaw := func(name string) string {
		value, _ := lookup(name)
		return value
	}
	_, databaseURLSet := lookup("PAGR_DATABASE_URL")

	cfg := &Config{
		Env:               get("PAGR_ENV", defaultEnv),
		HTTPAddr:          get("PAGR_HTTP_ADDR", defaultHTTPAddr),
		BaseURL:           strings.TrimSuffix(get("PAGR_BASE_URL", defaultBaseURL), "/"),
		DatabaseURL:       get("PAGR_DATABASE_URL", defaultDatabaseURL),
		SessionCookieName: get("PAGR_SESSION_COOKIE_NAME", defaultSessionCookie),
		SidecarURL:        strings.TrimSuffix(get("PAGR_SIDECAR_URL", defaultSidecarURL), "/"),
		SidecarSecret:     getRaw("PAGR_SIDECAR_SECRET"),
		// Empty by default (unlike the sidecar, which has an in-stack
		// default): a converter is optional and local dev may not run one.
		ConverterURL:       strings.TrimSuffix(strings.TrimSpace(getRaw("PAGR_CONVERTER_URL")), "/"),
		BlobDriver:         get("PAGR_BLOB_DRIVER", defaultBlobDriver),
		BlobPath:           get("PAGR_BLOB_PATH", defaultBlobPath),
		SupabaseURL:        strings.TrimSuffix(getRaw("PAGR_SUPABASE_URL"), "/"),
		SupabaseServiceKey: getRaw("PAGR_SUPABASE_SERVICE_KEY"),
		SupabaseBucket:     get("PAGR_SUPABASE_BUCKET", defaultSupabaseBucket),
		OpenRouterCallbackURL: strings.TrimSuffix(
			get("PAGR_OPENROUTER_CALLBACK_URL", defaultCallbackURL), "/"),
		ChatGPTCallbackURL: strings.TrimSuffix(
			get("PAGR_CHATGPT_CALLBACK_URL", defaultChatGPTCallback), "/"),
		ChatGPTHostID: strings.TrimSpace(getRaw("PAGR_CHATGPT_HOST_ID")),
		MetaBaseURL:   strings.TrimSuffix(get("PAGR_META_BASE_URL", defaultMetaBaseURL), "/"),
		LogLevel:      get("PAGR_LOG_LEVEL", defaultLogLevel),
	}

	if raw := get("PAGR_CHATGPT_SIWC_ENABLED", "false"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_CHATGPT_SIWC_ENABLED: %q is not a boolean", raw)
		}
		cfg.ChatGPTSIWCEnabled = enabled
	}

	if raw := get("PAGR_WEB_CROSS_REFERENCE", "true"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_WEB_CROSS_REFERENCE: %q is not a boolean", raw)
		}
		cfg.WebCrossReference = enabled
	}

	if raw := get("PAGR_FEATURE_OCR_ENABLED", "false"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_FEATURE_OCR_ENABLED: %q is not a boolean", raw)
		}
		cfg.FeatureOCREnabled = enabled
	}

	if raw := get("PAGR_FEATURE_VOICE_ENABLED", "false"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_FEATURE_VOICE_ENABLED: %q is not a boolean", raw)
		}
		cfg.FeatureVoiceEnabled = enabled
	}

	if raw := get("PAGR_FEATURE_CAPTURE_ENABLED", "false"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_FEATURE_CAPTURE_ENABLED: %q is not a boolean", raw)
		}
		cfg.FeatureCaptureEnabled = enabled
	}

	rawCaptureQuota := get("PAGR_CAPTURE_QUOTA_BYTES", strconv.FormatInt(defaultCaptureQuota, 10))
	captureQuota, err := strconv.ParseInt(rawCaptureQuota, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("PAGR_CAPTURE_QUOTA_BYTES: %q is not an integer", rawCaptureQuota)
	}
	if captureQuota <= 0 {
		return nil, fmt.Errorf("PAGR_CAPTURE_QUOTA_BYTES: must be positive, got %d", captureQuota)
	}
	cfg.CaptureQuotaBytes = captureQuota

	if raw := get("PAGR_FEATURE_STUDY_ENABLED", "false"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_FEATURE_STUDY_ENABLED: %q is not a boolean", raw)
		}
		cfg.FeatureStudyEnabled = enabled
	}

	if raw := getRaw("PAGR_MASTER_KEY"); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, fmt.Errorf("PAGR_MASTER_KEY: invalid base64 (want 32 bytes, base64): %w", err)
		}
		if len(key) != masterKeyBytes {
			return nil, fmt.Errorf("PAGR_MASTER_KEY: want %d bytes after base64 decode, got %d", masterKeyBytes, len(key))
		}
		cfg.MasterKey = key
	}

	rawMaxPDF := get("PAGR_MAX_PDF_MB", strconv.Itoa(defaultMaxPDFMB))
	maxPDF, err := strconv.Atoi(rawMaxPDF)
	if err != nil {
		return nil, fmt.Errorf("PAGR_MAX_PDF_MB: %q is not an integer", rawMaxPDF)
	}
	if maxPDF <= 0 {
		return nil, fmt.Errorf("PAGR_MAX_PDF_MB: must be positive, got %d", maxPDF)
	}
	cfg.MaxPDFMB = maxPDF

	rawScore := get("PAGR_RETRIEVAL_MIN_SCORE", strconv.FormatFloat(defaultRetrievalMin, 'g', -1, 64))
	score, err := strconv.ParseFloat(rawScore, 64)
	if err != nil {
		return nil, fmt.Errorf("PAGR_RETRIEVAL_MIN_SCORE: %q is not a number", rawScore)
	}
	if score < 0 || math.IsNaN(score) || math.IsInf(score, 0) {
		return nil, fmt.Errorf("PAGR_RETRIEVAL_MIN_SCORE: must be a finite number >= 0, got %v", score)
	}
	cfg.RetrievalMinScore = score

	argonMemory, err := parseUintEnv(get, "PAGR_ARGON2_MEMORY_KIB", defaultArgon2Memory)
	if err != nil {
		return nil, err
	}
	cfg.Argon2MemoryKiB = argonMemory
	argonIter, err := parseUintEnv(get, "PAGR_ARGON2_ITERATIONS", defaultArgon2Iter)
	if err != nil {
		return nil, err
	}
	cfg.Argon2Iterations = argonIter
	argonPar, err := parseUintEnv(get, "PAGR_ARGON2_PARALLELISM", defaultArgon2Par)
	if err != nil {
		return nil, err
	}
	cfg.Argon2Parallelism = argonPar

	rawTTL := get("PAGR_SESSION_TTL", defaultSessionTTL.String())
	ttl, err := time.ParseDuration(rawTTL)
	if err != nil {
		return nil, fmt.Errorf("PAGR_SESSION_TTL: %q is not a duration (e.g. 720h): %w", rawTTL, err)
	}
	cfg.SessionTTL = ttl

	trustedProxies, err := parseTrustedProxies(getRaw("PAGR_TRUSTED_PROXIES"))
	if err != nil {
		return nil, err
	}
	cfg.TrustedProxies = trustedProxies

	if err := cfg.validate(databaseURLSet); err != nil {
		return nil, err
	}
	return cfg, nil
}

func parseUintEnv(get func(name, fallback string) string, name string, fallback uint32) (uint32, error) {
	raw := get(name, strconv.FormatUint(uint64(fallback), 10))
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%s: %q is not a non-negative integer", name, raw)
	}
	return uint32(n), nil
}

func (c *Config) validate(databaseURLSet bool) error {
	switch c.Env {
	case EnvDev, EnvTest, EnvProd:
	default:
		return fmt.Errorf("PAGR_ENV: want %q, %q or %q, got %q", EnvDev, EnvTest, EnvProd, c.Env)
	}

	if err := validateHTTPAddr(c.HTTPAddr); err != nil {
		return fmt.Errorf("PAGR_HTTP_ADDR: %w", err)
	}
	if err := validateURL("PAGR_BASE_URL", c.BaseURL); err != nil {
		return err
	}
	if err := validateURL("PAGR_SIDECAR_URL", c.SidecarURL); err != nil {
		return err
	}
	if c.ConverterURL != "" {
		if err := validateURL("PAGR_CONVERTER_URL", c.ConverterURL); err != nil {
			return err
		}
	}
	if c.OpenRouterCallbackURL != "" {
		if err := validateURL("PAGR_OPENROUTER_CALLBACK_URL", c.OpenRouterCallbackURL); err != nil {
			return err
		}
	}
	if c.ChatGPTCallbackURL != "" {
		if err := validateURL("PAGR_CHATGPT_CALLBACK_URL", c.ChatGPTCallbackURL); err != nil {
			return err
		}
	}
	if err := validateURL("PAGR_META_BASE_URL", c.MetaBaseURL); err != nil {
		return err
	}
	if err := validateDatabaseURL(c.DatabaseURL); err != nil {
		return err
	}
	if c.SessionCookieName == "" || !validCookieName(c.SessionCookieName) {
		return fmt.Errorf("PAGR_SESSION_COOKIE_NAME: %q is not a valid cookie name", c.SessionCookieName)
	}

	switch c.LogLevel {
	case "debug", "info", "warn", "warning", "error":
	default:
		return fmt.Errorf("PAGR_LOG_LEVEL: want debug, info, warn or error, got %q", c.LogLevel)
	}

	if c.Argon2Iterations == 0 || c.Argon2Iterations > 100 {
		return fmt.Errorf("PAGR_ARGON2_ITERATIONS: want 1..100, got %d", c.Argon2Iterations)
	}
	if c.Argon2Parallelism == 0 || c.Argon2Parallelism > 255 {
		return fmt.Errorf("PAGR_ARGON2_PARALLELISM: want 1..255, got %d", c.Argon2Parallelism)
	}
	if c.Argon2MemoryKiB < c.Argon2Parallelism*8 || c.Argon2MemoryKiB > 1024*1024 {
		return fmt.Errorf("PAGR_ARGON2_MEMORY_KIB: want %d..1048576, got %d", c.Argon2Parallelism*8, c.Argon2MemoryKiB)
	}
	if c.SessionTTL <= 0 {
		return fmt.Errorf("PAGR_SESSION_TTL: must be positive, got %s", c.SessionTTL)
	}

	switch c.BlobDriver {
	case BlobDriverLocal:
		if c.BlobPath == "" {
			return fmt.Errorf("PAGR_BLOB_PATH: required when PAGR_BLOB_DRIVER=local")
		}
	case BlobDriverSupabase:
		for _, field := range []struct{ name, value string }{
			{"PAGR_SUPABASE_URL", c.SupabaseURL},
			{"PAGR_SUPABASE_SERVICE_KEY", c.SupabaseServiceKey},
		} {
			if field.value == "" {
				return fmt.Errorf("%s: required when PAGR_BLOB_DRIVER=supabase", field.name)
			}
		}
		if err := validateURL("PAGR_SUPABASE_URL", c.SupabaseURL); err != nil {
			return err
		}
		if c.SupabaseBucket == "" {
			return fmt.Errorf("PAGR_SUPABASE_BUCKET: required when PAGR_BLOB_DRIVER=supabase")
		}
		if strings.Contains(c.SupabaseBucket, "/") || strings.ContainsAny(c.SupabaseBucket, " \t\r\n") {
			return fmt.Errorf("PAGR_SUPABASE_BUCKET: %q must not contain \"/\" or whitespace", c.SupabaseBucket)
		}
	default:
		// Name the supported drivers explicitly so PAGR_BLOB_DRIVER=s3
		// (removed stub) fails with a clear reason.
		return fmt.Errorf("PAGR_BLOB_DRIVER: want %q or %q, got %q", BlobDriverLocal, BlobDriverSupabase, c.BlobDriver)
	}

	// A Supabase URL/bucket supplied while another driver is active
	// (e.g. migrate-blobs during cutover, driver still local) must be
	// well-formed when present, but is not required.
	if c.BlobDriver != BlobDriverSupabase {
		if c.SupabaseURL != "" {
			if err := validateURL("PAGR_SUPABASE_URL", c.SupabaseURL); err != nil {
				return err
			}
		}
		if strings.Contains(c.SupabaseBucket, "/") || strings.ContainsAny(c.SupabaseBucket, " \t\r\n") {
			return fmt.Errorf("PAGR_SUPABASE_BUCKET: %q must not contain \"/\" or whitespace", c.SupabaseBucket)
		}
	}

	if c.IsProd() {
		if !databaseURLSet || c.DatabaseURL == "" {
			return fmt.Errorf("PAGR_DATABASE_URL: required when PAGR_ENV=prod")
		}
		if len(c.MasterKey) != masterKeyBytes {
			return fmt.Errorf("PAGR_MASTER_KEY: required (32 bytes, base64) when PAGR_ENV=prod")
		}
		if c.SidecarSecret == "" {
			return fmt.Errorf("PAGR_SIDECAR_SECRET: required when PAGR_ENV=prod")
		}
	}
	return nil
}

func validateHTTPAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("want host:port, got %q", addr)
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 0 || number > 65535 {
		return fmt.Errorf("invalid port %q in %q", port, addr)
	}
	return nil
}

func validateURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: %q is not a valid URL: %w", name, raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s: scheme must be http or https, got %q", name, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("%s: %q has no host", name, raw)
	}
	return nil
}

func validateDatabaseURL(raw string) error {
	if raw == "" {
		return nil // allowed outside prod; /readyz reports not-ready
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("PAGR_DATABASE_URL: not a valid URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return fmt.Errorf("PAGR_DATABASE_URL: scheme must be postgres, got %q", u.Scheme)
	}
	return nil
}

func validCookieName(name string) bool {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return name != ""
}
