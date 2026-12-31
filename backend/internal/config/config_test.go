// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func lookupEnv(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
}

func validMasterKey() string {
	return base64.StdEncoding.EncodeToString(make([]byte, 32))
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := LoadFrom(lookupEnv(nil))
	require.NoError(t, err)

	assert.Equal(t, EnvDev, cfg.Env)
	assert.Equal(t, ":8080", cfg.HTTPAddr)
	assert.Equal(t, "http://localhost:5173", cfg.BaseURL)
	assert.Equal(t, "postgres://pagr:pagr@postgres:5432/pagr?sslmode=disable", cfg.DatabaseURL)
	assert.Empty(t, cfg.MasterKey)
	assert.Equal(t, "pagr_session", cfg.SessionCookieName)
	assert.Equal(t, "http://sidecar:8000", cfg.SidecarURL)
	assert.Empty(t, cfg.ConverterURL, "converter is not configured by default (no in-stack default)")
	assert.Equal(t, BlobDriverLocal, cfg.BlobDriver)
	assert.Equal(t, "/data/blobs", cfg.BlobPath)
	assert.Equal(t, "pagr-blobs", cfg.SupabaseBucket)
	assert.Contains(t, cfg.String(), "supabase_service_key=unset")
	assert.Equal(t, 25, cfg.MaxPDFMB)
	assert.Equal(t, int64(25*1024*1024), cfg.MaxPDFBytes())
	assert.Equal(t, 0.02, cfg.RetrievalMinScore)
	assert.True(t, cfg.WebCrossReference, "web cross-reference defaults on")
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, uint32(64*1024), cfg.Argon2MemoryKiB)
	assert.Equal(t, uint32(3), cfg.Argon2Iterations)
	assert.Equal(t, uint32(2), cfg.Argon2Parallelism)
	assert.Equal(t, 30*24*time.Hour, cfg.SessionTTL)
	assert.True(t, cfg.IsDev())
	assert.False(t, cfg.IsProd())
	assert.Equal(t, "http://localhost:5173", cfg.CORSOrigin())
	assert.Equal(t, "https://api.meta.ai/v1", cfg.MetaBaseURL)
	assert.False(t, cfg.FeatureOCREnabled, "OCR defaults off until real-photo validation")
	assert.False(t, cfg.FeatureVoiceEnabled, "voice defaults off until real-device validation")
	assert.False(t, cfg.FeatureCaptureEnabled, "camera capture defaults off until real-photo validation")
	assert.Equal(t, int64(524288000), cfg.CaptureQuotaBytes)
	assert.False(t, cfg.ChatGPTSIWCEnabled)
	assert.Equal(t, "http://localhost:5173/settings/connections/chatgpt", cfg.ChatGPTCallbackURL)
	assert.Empty(t, cfg.ChatGPTHostID)
}

func TestLoadProviderSettings(t *testing.T) {
	cfg, err := LoadFrom(lookupEnv(map[string]string{
		"PAGR_CHATGPT_SIWC_ENABLED": "true",
		"PAGR_CHATGPT_HOST_ID":      "urn:uuid:12345678-1234-1234-1234-123456789abc",
		"PAGR_META_BASE_URL":        "https://api.meta.ai/v1/",
		"PAGR_CHATGPT_CALLBACK_URL": "https://example.com/cb/",
	}))
	require.NoError(t, err)
	assert.True(t, cfg.ChatGPTSIWCEnabled)
	assert.Equal(t, "https://api.meta.ai/v1", cfg.MetaBaseURL)
	assert.Equal(t, "https://example.com/cb", cfg.ChatGPTCallbackURL)
	// Host id is an identifier, not a displayed secret.
	assert.NotContains(t, cfg.String(), "urn:uuid:12345678")
	assert.Contains(t, cfg.String(), "chatgpt_host_id=set")

	off, err := LoadFrom(lookupEnv(map[string]string{"PAGR_WEB_CROSS_REFERENCE": "false"}))
	require.NoError(t, err)
	assert.False(t, off.WebCrossReference)
	assert.Contains(t, off.String(), "web_cross_reference=false")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_WEB_CROSS_REFERENCE": "sometimes"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_WEB_CROSS_REFERENCE")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_CHATGPT_SIWC_ENABLED": "yes-please"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_CHATGPT_SIWC_ENABLED")

	ocrOn, err := LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_OCR_ENABLED": "true"}))
	require.NoError(t, err)
	assert.True(t, ocrOn.FeatureOCREnabled)
	assert.Contains(t, ocrOn.String(), "feature_ocr_enabled=true")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_OCR_ENABLED": "sometimes"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_FEATURE_OCR_ENABLED")

	voiceOn, err := LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_VOICE_ENABLED": "true"}))
	require.NoError(t, err)
	assert.True(t, voiceOn.FeatureVoiceEnabled)
	assert.Contains(t, voiceOn.String(), "feature_voice_enabled=true")

	captureOn, err := LoadFrom(lookupEnv(map[string]string{
		"PAGR_FEATURE_CAPTURE_ENABLED": "true",
		"PAGR_CAPTURE_QUOTA_BYTES":     "1073741824",
	}))
	require.NoError(t, err)
	assert.True(t, captureOn.FeatureCaptureEnabled)
	assert.Equal(t, int64(1073741824), captureOn.CaptureQuotaBytes)
	assert.Contains(t, captureOn.String(), "feature_capture_enabled=true")
	assert.Contains(t, captureOn.String(), "capture_quota_bytes=1073741824")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_CAPTURE_ENABLED": "sometimes"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_FEATURE_CAPTURE_ENABLED")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_CAPTURE_QUOTA_BYTES": "lots"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_CAPTURE_QUOTA_BYTES")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_CAPTURE_QUOTA_BYTES": "0"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_CAPTURE_QUOTA_BYTES")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_VOICE_ENABLED": "sometimes"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_FEATURE_VOICE_ENABLED")

	studyOn, err := LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_STUDY_ENABLED": "true"}))
	require.NoError(t, err)
	assert.True(t, studyOn.FeatureStudyEnabled)
	assert.Contains(t, studyOn.String(), "feature_study_enabled=true")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_FEATURE_STUDY_ENABLED": "sometimes"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_FEATURE_STUDY_ENABLED")

	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_META_BASE_URL": "ftp://x"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PAGR_META_BASE_URL")
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := LoadFrom(lookupEnv(map[string]string{
		"PAGR_ENV":                 EnvProd,
		"PAGR_HTTP_ADDR":           "127.0.0.1:9090",
		"PAGR_BASE_URL":            "https://example.com/",
		"PAGR_DATABASE_URL":        "postgres://u:p@db:5432/pagr?sslmode=require",
		"PAGR_MASTER_KEY":          validMasterKey(),
		"PAGR_SIDECAR_SECRET":      "s3cret",
		"PAGR_CONVERTER_URL":       "http://converter:8001/",
		"PAGR_BLOB_DRIVER":         BlobDriverLocal,
		"PAGR_MAX_PDF_MB":          "10",
		"PAGR_LOG_LEVEL":           "debug",
		"PAGR_RETRIEVAL_MIN_SCORE": "0.5",
		"PAGR_ARGON2_MEMORY_KIB":   "32768",
		"PAGR_ARGON2_ITERATIONS":   "2",
		"PAGR_ARGON2_PARALLELISM":  "4",
		"PAGR_SESSION_TTL":         "24h",
	}))
	require.NoError(t, err)

	assert.Equal(t, "https://example.com", cfg.BaseURL)
	assert.Equal(t, "http://converter:8001", cfg.ConverterURL, "trailing slash trimmed like other URL settings")
	assert.Contains(t, cfg.String(), "converter_url=http://converter:8001")
	assert.Len(t, cfg.MasterKey, 32)
	assert.Equal(t, 10, cfg.MaxPDFMB)
	assert.Equal(t, 0.5, cfg.RetrievalMinScore)
	assert.Equal(t, uint32(32768), cfg.Argon2MemoryKiB)
	assert.Equal(t, uint32(2), cfg.Argon2Iterations)
	assert.Equal(t, uint32(4), cfg.Argon2Parallelism)
	assert.Equal(t, 24*time.Hour, cfg.SessionTTL)
	assert.True(t, cfg.IsProd())
	assert.Equal(t, "https://example.com", cfg.CORSOrigin())

	// Redacted summary must never leak secrets or the DB password.
	summary := cfg.String()
	assert.NotContains(t, summary, "s3cret")
	assert.NotContains(t, summary, ":p@")
	assert.NotContains(t, summary, validMasterKey())
	assert.Contains(t, summary, "master_key=set")
	assert.Contains(t, summary, "database_url=postgres://u:redacted@db:5432/pagr?sslmode=require")
}

func TestLoadTrustedProxies(t *testing.T) {
	// Unset and explicitly empty both trust nobody.
	for _, env := range []map[string]string{nil, {"PAGR_TRUSTED_PROXIES": ""}} {
		cfg, err := LoadFrom(lookupEnv(env))
		require.NoError(t, err)
		assert.Empty(t, cfg.TrustedProxies)
		assert.Contains(t, cfg.String(), "trusted_proxies=unset")
	}

	// CIDRs, a bare IPv4 (/32), a bare IPv6 (/128) and an IPv6 CIDR.
	cfg, err := LoadFrom(lookupEnv(map[string]string{
		"PAGR_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.1, 2001:db8::1, fc00::/7",
	}))
	require.NoError(t, err)
	assert.Equal(t, []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.168.1.1/32"),
		netip.MustParsePrefix("2001:db8::1/128"),
		netip.MustParsePrefix("fc00::/7"),
	}, cfg.TrustedProxies)
	assert.Contains(t, cfg.String(), "trusted_proxies=10.0.0.0/8,192.168.1.1/32,2001:db8::1/128,fc00::/7")

	// Invalid entries fail fast and name the bad entry.
	for _, raw := range []string{"10.0.0.0/8,bogus", "10.0.0.0/33", "999.1.1.1"} {
		_, err := LoadFrom(lookupEnv(map[string]string{"PAGR_TRUSTED_PROXIES": raw}))
		require.Error(t, err, "value %q", raw)
		assert.Contains(t, err.Error(), "PAGR_TRUSTED_PROXIES")
	}
	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_TRUSTED_PROXIES": "10.0.0.0/8,bogus"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"bogus"`, "error should name the bad entry: %v", err)
	_, err = LoadFrom(lookupEnv(map[string]string{"PAGR_TRUSTED_PROXIES": "10.0.0.0/33"}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"10.0.0.0/33"`, "error should name the bad entry: %v", err)
}

func TestLoadSupabaseDriver(t *testing.T) {
	cfg, err := LoadFrom(lookupEnv(map[string]string{
		"PAGR_BLOB_DRIVER":          BlobDriverSupabase,
		"PAGR_SUPABASE_URL":         "https://proj.supabase.co/",
		"PAGR_SUPABASE_SERVICE_KEY": "super-secret-service-key",
	}))
	require.NoError(t, err)
	assert.Equal(t, BlobDriverSupabase, cfg.BlobDriver)
	assert.Equal(t, "https://proj.supabase.co", cfg.SupabaseURL, "trailing slash trimmed")
	assert.Equal(t, "pagr-blobs", cfg.SupabaseBucket, "bucket defaults to pagr-blobs")
	assert.Equal(t, "super-secret-service-key", cfg.SupabaseServiceKey)
	assert.NotContains(t, cfg.String(), "super-secret-service-key")
	assert.Contains(t, cfg.String(), "supabase_bucket=pagr-blobs")
	assert.Contains(t, cfg.String(), "supabase_service_key=set")

	// An explicit bucket wins over the default.
	cfg, err = LoadFrom(lookupEnv(map[string]string{
		"PAGR_BLOB_DRIVER":          BlobDriverSupabase,
		"PAGR_SUPABASE_URL":         "https://proj.supabase.co",
		"PAGR_SUPABASE_SERVICE_KEY": "k",
		"PAGR_SUPABASE_BUCKET":      "my-blobs",
	}))
	require.NoError(t, err)
	assert.Equal(t, "my-blobs", cfg.SupabaseBucket)

	// Supabase vars set while the driver is still local (migrate-blobs
	// cutover) must pass validation.
	cfg, err = LoadFrom(lookupEnv(map[string]string{
		"PAGR_BLOB_DRIVER":          BlobDriverLocal,
		"PAGR_SUPABASE_URL":         "https://proj.supabase.co",
		"PAGR_SUPABASE_SERVICE_KEY": "k",
	}))
	require.NoError(t, err)
	assert.Equal(t, BlobDriverLocal, cfg.BlobDriver)
}

func TestLoadInvalid(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"bad env", map[string]string{"PAGR_ENV": "staging"}, "PAGR_ENV"},
		{"bad addr", map[string]string{"PAGR_HTTP_ADDR": "8080"}, "PAGR_HTTP_ADDR"},
		{"bad addr port", map[string]string{"PAGR_HTTP_ADDR": ":99999"}, "PAGR_HTTP_ADDR"},
		{"bad base url", map[string]string{"PAGR_BASE_URL": "ftp://x"}, "PAGR_BASE_URL"},
		{"bad sidecar url", map[string]string{"PAGR_SIDECAR_URL": "://x"}, "PAGR_SIDECAR_URL"},
		{"bad database url", map[string]string{"PAGR_DATABASE_URL": "mysql://x"}, "PAGR_DATABASE_URL"},
		{"master key not base64", map[string]string{"PAGR_MASTER_KEY": "!!!"}, "PAGR_MASTER_KEY"},
		{"master key wrong length", map[string]string{
			"PAGR_MASTER_KEY": base64.StdEncoding.EncodeToString(make([]byte, 16)),
		}, "PAGR_MASTER_KEY"},
		{"bad cookie name", map[string]string{"PAGR_SESSION_COOKIE_NAME": "a b"}, "PAGR_SESSION_COOKIE_NAME"},
		{"bad log level", map[string]string{"PAGR_LOG_LEVEL": "verbose"}, "PAGR_LOG_LEVEL"},
		{"bad blob driver", map[string]string{"PAGR_BLOB_DRIVER": "memory"}, "PAGR_BLOB_DRIVER"},
		{"bad converter url", map[string]string{"PAGR_CONVERTER_URL": "ftp://x"}, "PAGR_CONVERTER_URL"},
		// The s3 blob stub was removed: s3 must fail fast with the
		// supported drivers named, not be accepted then do nothing.
		{"s3 unsupported", map[string]string{
			"PAGR_BLOB_DRIVER": "s3",
		}, `want "local" or "supabase", got "s3"`},
		{"supabase missing url", map[string]string{
			"PAGR_BLOB_DRIVER":          BlobDriverSupabase,
			"PAGR_SUPABASE_SERVICE_KEY": "k",
		}, "PAGR_SUPABASE_URL"},
		{"supabase missing key", map[string]string{
			"PAGR_BLOB_DRIVER":  BlobDriverSupabase,
			"PAGR_SUPABASE_URL": "https://proj.supabase.co",
		}, "PAGR_SUPABASE_SERVICE_KEY"},
		{"supabase bad url", map[string]string{
			"PAGR_BLOB_DRIVER":          BlobDriverSupabase,
			"PAGR_SUPABASE_URL":         "ftp://x",
			"PAGR_SUPABASE_SERVICE_KEY": "k",
		}, "PAGR_SUPABASE_URL"},
		{"supabase bucket slash", map[string]string{
			"PAGR_BLOB_DRIVER":          BlobDriverSupabase,
			"PAGR_SUPABASE_URL":         "https://proj.supabase.co",
			"PAGR_SUPABASE_SERVICE_KEY": "k",
			"PAGR_SUPABASE_BUCKET":      "a/b",
		}, "PAGR_SUPABASE_BUCKET"},
		{"max pdf not int", map[string]string{"PAGR_MAX_PDF_MB": "big"}, "PAGR_MAX_PDF_MB"},
		{"max pdf zero", map[string]string{"PAGR_MAX_PDF_MB": "0"}, "PAGR_MAX_PDF_MB"},
		{"score negative", map[string]string{"PAGR_RETRIEVAL_MIN_SCORE": "-1"}, "PAGR_RETRIEVAL_MIN_SCORE"},
		{"score not number", map[string]string{"PAGR_RETRIEVAL_MIN_SCORE": "x"}, "PAGR_RETRIEVAL_MIN_SCORE"},
		{"prod missing database url", map[string]string{
			"PAGR_ENV":            EnvProd,
			"PAGR_MASTER_KEY":     validMasterKey(),
			"PAGR_SIDECAR_SECRET": "s3cret",
		}, "PAGR_DATABASE_URL"},
		{"prod missing master key", map[string]string{
			"PAGR_ENV":            EnvProd,
			"PAGR_DATABASE_URL":   "postgres://u:p@db/pagr",
			"PAGR_SIDECAR_SECRET": "s3cret",
		}, "PAGR_MASTER_KEY"},
		{"prod missing sidecar secret", map[string]string{
			"PAGR_ENV":          EnvProd,
			"PAGR_DATABASE_URL": "postgres://u:p@db/pagr",
			"PAGR_MASTER_KEY":   validMasterKey(),
		}, "PAGR_SIDECAR_SECRET"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFrom(lookupEnv(tc.env))
			require.Error(t, err)
			assert.True(t, strings.Contains(err.Error(), tc.want),
				"error %q should mention %s", err.Error(), tc.want)
		})
	}
}
