// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	jpegBytes = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	pngBytes  = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x01}
	webpBytes = []byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
	heicBytes = []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c', 0, 0, 0, 0}
)

func TestSniffCaptureImage(t *testing.T) {
	ct, ext, ok := sniffCaptureImage(jpegBytes)
	assert.True(t, ok)
	assert.Equal(t, "image/jpeg", ct)
	assert.Equal(t, ".jpg", ext)

	ct, ext, ok = sniffCaptureImage(pngBytes)
	assert.True(t, ok)
	assert.Equal(t, "image/png", ct)
	assert.Equal(t, ".png", ext)

	ct, ext, ok = sniffCaptureImage(webpBytes)
	assert.True(t, ok)
	assert.Equal(t, "image/webp", ct)
	assert.Equal(t, ".webp", ext)

	for _, data := range [][]byte{
		nil, {}, []byte("%PDF-1.4"), []byte("<script>"), heicBytes,
		{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'A', 'V', 'E'},
	} {
		_, _, ok := sniffCaptureImage(data)
		assert.False(t, ok, "must not sniff as a capture image: %q", data)
	}
}

func TestCaptureImageRejectionMessages(t *testing.T) {
	assert.Contains(t, captureImageRejection(0, heicBytes), "HEIC")
	assert.Contains(t, captureImageRejection(0, heicBytes), "screenshot")
	assert.Contains(t, captureImageRejection(2, []byte("nope")), "page 2")
	assert.Contains(t, captureImageRejection(0, []byte("nope")), "JPEG, PNG or WebP")
	assert.True(t, isHEICImage(heicBytes))
	assert.False(t, isHEICImage(jpegBytes))
}

func TestParseCaptureConfidence(t *testing.T) {
	v, detail := parseCaptureConfidence("")
	assert.Empty(t, detail)
	assert.False(t, v.Valid, "empty confidence means unknown")

	v, detail = parseCaptureConfidence(" 92.5 ")
	assert.Empty(t, detail)
	require.True(t, v.Valid)
	assert.InDelta(t, 92.5, v.Float64, 0.001)

	for _, raw := range []string{"-1", "100.01", "high", "NaN"} {
		_, detail := parseCaptureConfidence(raw)
		assert.NotEmpty(t, detail, "%q must be rejected", raw)
	}
}

func TestCapturePlainTextPageMarkers(t *testing.T) {
	got := capturePlainText([]string{"first page", "", "third"})
	assert.Equal(t, "--- Page 1 ---\nfirst page\n\n--- Page 2 ---\n\n\n--- Page 3 ---\nthird", got)
}

func TestRequireCaptureEnabledNeedsBothFlags(t *testing.T) {
	post := func() *http.Request {
		return httptest.NewRequest(http.MethodPost, "/api/v1/notebooks/x/captures/ocr", nil)
	}
	cases := []struct {
		name    string
		capture bool
		ocr     bool
		want    bool
	}{
		{"both off", false, false, false},
		{"capture only", true, false, false},
		{"ocr only", false, true, false},
		{"both on", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{captureEnabled: tc.capture, ocrEnabled: tc.ocr}
			rec := httptest.NewRecorder()
			assert.Equal(t, tc.want, s.requireCaptureEnabled(rec, post()))
			if !tc.want {
				assert.Equal(t, http.StatusForbidden, rec.Code)
				assert.Contains(t, rec.Body.String(), "not enabled")
			}
		})
	}
}

func TestCaptureRateLimitBucket(t *testing.T) {
	limiter := newClientLimiter(RateLimitConfig{})
	for _, path := range []string{
		"/api/v1/notebooks/00000000-0000-4000-8000-000000000001/captures/ocr",
		"/api/v1/notebooks/00000000-0000-4000-8000-000000000001/captures",
	} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(""))
		bucket, limit := limiter.bucketFor(req)
		assert.Equal(t, "capture", bucket, path)
		assert.Equal(t, 30, limit, "default capture bucket is ~30/min")
	}
	// Reads (page-file playback) are not in the capture bucket.
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/captures/00000000-0000-4000-8000-000000000001/pages/1/file", nil)
	bucket, _ := limiter.bucketFor(req)
	assert.Empty(t, bucket)
}

func TestCaptureQuotaDefaultInServer(t *testing.T) {
	s := NewServer(Options{Logger: testLogger()})
	assert.Equal(t, int64(defaultCaptureQuotaBytes), s.captureQuota)
	assert.Equal(t, int64(524288000), s.captureQuota)
	s = NewServer(Options{Logger: testLogger(), CaptureQuotaBytes: 12345})
	assert.Equal(t, int64(12345), s.captureQuota)
}
