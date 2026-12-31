// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeOCRiverEnqueuer records OCR reroutes (and summarize enqueues,
// which the Service interface also requires).
type fakeOCRiverEnqueuer struct {
	ocr        []string
	summarized []string
	err        error
}

func (f *fakeOCRiverEnqueuer) EnqueueOCR(_ context.Context, id pgtype.UUID) error {
	f.ocr = append(f.ocr, id.String())
	return f.err
}
func (f *fakeOCRiverEnqueuer) EnqueueSummarize(_ context.Context, id, _ pgtype.UUID) error {
	f.summarized = append(f.summarized, id.String())
	return nil
}

func scannedService(enabled bool) (*Service, *fakeStore, *fakeSidecar, *fakeOCRiverEnqueuer) {
	svc, store, blobs, side := readyService()
	store.src.Type = "pdf"
	store.src.Title = "scan.pdf"
	store.src.BlobKey = pgtype.Text{String: "sources/scan.pdf", Valid: true}
	blobs.data["sources/scan.pdf"] = []byte("%PDF-fake-scan")
	side.extractErr = &SidecarError{Code: "scanned_pdf_unsupported", Status: 422}
	enq := &fakeOCRiverEnqueuer{}
	svc.Enqueuer = enq
	svc.OCREnabled = enabled
	return svc, store, side, enq
}

func TestScannedPDFReroutesToOCRWhenEnabled(t *testing.T) {
	svc, store, _, enq := scannedService(true)
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	assert.Len(t, enq.ocr, 1, "scanned PDF must enqueue exactly one OCR job")
	assert.Equal(t, "processing", store.src.Status,
		"source stays processing; the OCR job owns the outcome")
	assert.Contains(t, store.events, "source_ocr_queued")
	assert.NotContains(t, store.events, "source_failed")
}

func TestScannedPDFFailsVisiblyWhenOCRDisabled(t *testing.T) {
	svc, store, _, enq := scannedService(false)
	err := svc.Ingest(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.Empty(t, enq.ocr, "flag off: no OCR job")
	assert.Equal(t, "failed", store.src.Status)
	assert.Contains(t, store.src.Error.String, "scanned")
	assert.Contains(t, store.events, "source_failed")
}

func TestIngestOCRReadyWithPageNumbers(t *testing.T) {
	svc, store, side, _ := scannedService(true)
	conf := 91.5
	side.extractErr = nil
	side.extracted = Extracted{
		Engine: "tesseract", PageCount: 2,
		Pages: []Page{
			{Page: 1, Text: strings.Repeat("Mitochondria produce ATP. ", 400), Confidence: &conf},
			{Page: 2, Text: strings.Repeat("Ribosomes build proteins. ", 400), Confidence: &conf},
		},
	}
	require.NoError(t, svc.IngestOCR(context.Background(), store.src.ID, false))
	assert.Equal(t, "ready", store.src.Status)
	assert.Equal(t, int32(2), store.src.PageCount)
	require.True(t, store.replaced)
	pages := map[int32]bool{}
	for _, chunk := range store.replaceArg.Chunks {
		require.True(t, chunk.Page.Valid)
		pages[chunk.Page.Int32] = true
	}
	assert.True(t, pages[1] && pages[2],
		"citations must land on the OCR page they came from, got %v", pages)
}

func TestIngestOCRNoTextFailsVisibly(t *testing.T) {
	svc, store, side, _ := scannedService(true)
	side.extractErr = &SidecarError{Code: "ocr_no_text", Status: 422}
	err := svc.IngestOCR(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.False(t, IsRetryable(err), "illegible scan fails identically on retry")
	assert.Equal(t, "failed", store.src.Status)
	assert.Contains(t, store.src.Error.String, "OCR could not read")
}

func TestOCRQueueConcurrencyOne(t *testing.T) {
	queues := workerQueues()
	assert.Equal(t, 1, queues[OCRQueue].MaxWorkers,
		"Phase 1A: at most one OCR job at a time on the 2-vCPU box")
	assert.Equal(t, OCRJobTimeout, (&OcrWorker{}).Timeout(nil))
	assert.Greater(t, OCRJobTimeout, sidecarOCRTimeout,
		"OCR job budget must nest the sidecar OCR budget plus embedding")
	assert.Equal(t, "ocr_source", OcrArgs{}.Kind())
	_ = river.QueueDefault
}

func TestSidecarClientOCRDecodeAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/ocr", r.URL.Path)
		assert.Equal(t, "sekret", r.Header.Get("X-Pagr-Sidecar-Secret"))
		_, _ = w.Write([]byte(`{"engine":"tesseract","language":"eng","page_count":2,` +
			`"mean_confidence":90.0,"pages":[` +
			`{"page":1,"text":"Page one text","confidence":92.0,"words":[{"text":"Page","confidence":95.5,"bbox":[10,20,30,12]}]},` +
			`{"page":2,"text":"","confidence":null,"words":[]}]}`))
	}))
	defer srv.Close()
	client := NewSidecarClient(srv.URL, "sekret")
	out, err := client.OCR(context.Background(), "scan.pdf", []byte("%PDF-"))
	require.NoError(t, err)
	assert.Equal(t, "tesseract", out.Engine)
	assert.Equal(t, 2, out.PageCount)
	require.Len(t, out.Pages, 2)
	assert.Equal(t, 2, out.Pages[1].Page, "blank pages keep their page number")
	require.NotNil(t, out.Pages[0].Confidence)
	assert.InDelta(t, 92.0, *out.Pages[0].Confidence, 0.001)
	require.Len(t, out.Pages[0].Words, 1, "sidecar word regions must survive the Go client")
	assert.Equal(t, Word{Text: "Page", Confidence: 95.5, BBox: []int{10, 20, 30, 12}}, out.Pages[0].Words[0])

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"ocr_no_text","detail":"blank"}`))
	}))
	defer errSrv.Close()
	_, err = NewSidecarClient(errSrv.URL, "sekret").OCR(context.Background(), "scan.pdf", []byte("%PDF-"))
	require.Error(t, err)
	assert.False(t, IsRetryable(err))
	var se *SidecarError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "ocr_no_text", se.Code)
	assert.Contains(t, se.UserMessage(), "clearer")
}
