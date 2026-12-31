// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// Phase 1B: a capture source's edited OCR text was written as
// extracted.json at creation (engine "tesseract-edited"). The worker
// reads that blob back — no sidecar extraction/re-OCR — and chunks
// with the photographed page numbers preserved.
func captureReadyService(t *testing.T) (*Service, *fakeStore, *fakeBlobs, *fakeSidecar) {
	t.Helper()
	svc, store, blobs, side := readyService()
	store.src.Type = "capture"
	store.src.Title = "Lecture page capture"
	conf := 88.0
	extracted := Extracted{
		Engine: "tesseract-edited", PageCount: 2,
		Pages: []Page{
			{Page: 1, Text: strings.Repeat("Mitochondria produce ATP. ", 300), Confidence: &conf,
				Words: []Word{{Text: "Mitochondria", Confidence: 91.5, BBox: []int{1, 2, 3, 4}}}},
			{Page: 2, Text: strings.Repeat("Ribosomes build proteins. ", 300), Confidence: &conf},
		},
	}
	raw, err := json.Marshal(extracted)
	require.NoError(t, err)
	blobs.data["sources/capture-extracted.json"] = raw
	store.src.ExtractedBlobKey = pgtype.Text{String: "sources/capture-extracted.json", Valid: true}
	// Any sidecar extraction attempt would fail the job: capture
	// ingest must come from the blob, never the sidecar.
	side.extractErr = &SidecarError{Code: "sidecar_should_not_be_called", Retryable: true}
	return svc, store, blobs, side
}

func TestIngestCaptureFromExtractedBlob(t *testing.T) {
	svc, store, blobs, _ := captureReadyService(t)
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	assert.Equal(t, "ready", store.src.Status)
	assert.Equal(t, int32(2), store.src.PageCount)
	require.True(t, store.replaced)
	pages := map[int32]bool{}
	for _, chunk := range store.replaceArg.Chunks {
		require.True(t, chunk.Page.Valid)
		pages[chunk.Page.Int32] = true
	}
	assert.True(t, pages[1] && pages[2],
		"citations must land on the captured page numbers, got %v", pages)

	// The re-stored extracted.json keeps words + engine.
	raw := blobs.data[store.src.ExtractedBlobKey.String]
	require.NotEmpty(t, raw)
	var stored Extracted
	require.NoError(t, json.Unmarshal(raw, &stored))
	assert.Equal(t, "tesseract-edited", stored.Engine)
	require.Len(t, stored.Pages[0].Words, 1)
	assert.Equal(t, "Mitochondria", stored.Pages[0].Words[0].Text)
}

// Old extracted.json blobs (pre-Words) must still decode: Words is
// omitempty and absent means nil, never an error.
func TestExtractedJSONWithoutWordsStillDecodes(t *testing.T) {
	var extracted Extracted
	require.NoError(t, json.Unmarshal(
		[]byte(`{"Title":"old","PageCount":1,"Pages":[{"page":1,"text":"hello"}]}`), &extracted))
	require.Len(t, extracted.Pages, 1)
	assert.Nil(t, extracted.Pages[0].Words)
	raw, err := json.Marshal(extracted)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "words", "wordless pages stay wordless when re-stored")
}

func TestExtractCaptureWithoutExtractedBlobFailsVisibly(t *testing.T) {
	svc := &Service{}
	src := db.Source{Type: "capture"}
	_, err := svc.extract(context.Background(), src)
	require.Error(t, err)
	var sidecarErr *SidecarError
	require.ErrorAs(t, err, &sidecarErr)
	assert.Equal(t, "invalid_document", sidecarErr.Code)
	assert.False(t, IsRetryable(err), "a capture without extracted text fails identically on retry")
}
