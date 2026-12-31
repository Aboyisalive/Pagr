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
	webmBytes = []byte{0x1a, 0x45, 0xdf, 0xa3, 0x00, 0x01}
	oggBytes  = []byte("OggS\x00\x02")
	mp4Bytes  = []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '}
	mp3Bytes  = []byte("ID3\x04\x00")
	wavBytes  = []byte("RIFF\x24\x00\x00\x00WAVEfmt ")
)

func TestValidateVoiceCapture(t *testing.T) {
	cases := []struct {
		name       string
		mime       string
		data       []byte
		durationMs int
		transcript string
		required   bool
		wantErr    string
	}{
		{"webm ok", "audio/webm", webmBytes, 60_000, "hello", true, ""},
		{"ogg ok", "audio/ogg", oggBytes, 60_000, "hello", true, ""},
		{"m4a ok", "audio/mp4", mp4Bytes, 60_000, "hello", true, ""},
		{"mp3 ok", "audio/mpeg", mp3Bytes, 60_000, "hello", true, ""},
		{"wav ok", "audio/wav", wavBytes, 60_000, "hello", true, ""},
		{"note without transcript ok", "audio/webm", webmBytes, 60_000, "", false, ""},
		{"source without transcript", "audio/webm", webmBytes, 60_000, "  ", true, "need a transcript"},
		{"renamed file rejected", "audio/webm", mp4Bytes, 60_000, "hello", true, "does not look like"},
		{"pdf renamed rejected", "audio/mpeg", []byte("%PDF-1.7"), 60_000, "hello", true, "does not look like"},
		{"unknown mime", "", webmBytes, 60_000, "hello", true, "must be webm"},
		{"empty audio", "audio/webm", nil, 60_000, "hello", true, "empty"},
		{"zero duration", "audio/webm", webmBytes, 0, "hello", true, "duration_ms"},
		{"over ten minutes", "audio/webm", webmBytes, 600_001, "hello", true, "duration_ms"},
		{"exactly ten minutes ok", "audio/webm", webmBytes, 600_000, "hello", true, ""},
		{"transcript too long", "audio/webm", webmBytes, 60_000,
			strings.Repeat("a", maxVoiceTranscriptCh+1), true, "exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := validateVoiceCapture(tc.mime, tc.data, tc.durationMs, tc.transcript, tc.required)
			if tc.wantErr == "" {
				assert.Empty(t, got)
			} else {
				assert.Contains(t, got, tc.wantErr)
			}
		})
	}

	oversize := make([]byte, maxVoiceAudioBytes+1)
	copy(oversize, webmBytes)
	assert.Contains(t,
		validateVoiceCapture("audio/webm", oversize, 60_000, "hello", true),
		"15 MiB")
}

func TestNormalizeVoiceMime(t *testing.T) {
	assert.Equal(t, "audio/webm", normalizeVoiceMime("audio/webm;codecs=opus"))
	assert.Equal(t, "audio/mp4", normalizeVoiceMime("Audio/MP4"))
	assert.Empty(t, normalizeVoiceMime("application/pdf"))
	assert.Empty(t, normalizeVoiceMime(""))
	assert.Empty(t, normalizeVoiceMime("audio/flac"))
}

func TestRequireVoiceEnabledFlagOff(t *testing.T) {
	off := &Server{voiceEnabled: false}
	rec := httptest.NewRecorder()
	require.False(t, off.requireVoiceEnabled(rec,
		httptest.NewRequest(http.MethodPost, "/api/v1/notebooks/x/voice-notes", nil)))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "not enabled")

	on := &Server{voiceEnabled: true}
	rec = httptest.NewRecorder()
	assert.True(t, on.requireVoiceEnabled(rec,
		httptest.NewRequest(http.MethodPost, "/api/v1/notebooks/x/voice-notes", nil)))
}

func TestTranscriptToDocIsPlainParagraphs(t *testing.T) {
	doc := transcriptToDoc("first **not bold**\n\nsecond")
	content := doc["content"].([]any)
	require.Len(t, content, 2)
	first := content[0].(map[string]any)
	text := first["content"].([]any)[0].(map[string]any)["text"]
	assert.Equal(t, "first **not bold**", text)

	empty := transcriptToDoc("  ")
	assert.Len(t, empty["content"].([]any), 1)
}
