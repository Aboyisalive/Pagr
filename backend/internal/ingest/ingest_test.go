// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

func TestChunkPagesAnchorsAndOverlap(t *testing.T) {
	para := strings.Repeat("Study notes sentence one. Sentence two follows here. ", 40) // ~2160 chars
	pages := []Page{{Page: 1, Text: para}, {Page: 2, Text: para}}
	chunks := ChunkPages(pages)
	require.GreaterOrEqual(t, len(chunks), 2)
	full := Extracted{Pages: pages}.FullText()
	for _, ch := range chunks {
		assert.Equal(t, ch.Text, full[ch.CharStart:ch.CharEnd], "anchor must slice exact text")
		assert.LessOrEqual(t, len(ch.Text), ChunkTargetChars)
		assert.Contains(t, []int{1, 2}, ch.Page)
	}
	// Overlap: next chunk starts before previous ends.
	assert.Less(t, chunks[1].CharStart, chunks[0].CharEnd)
	// Coverage reaches the end.
	assert.Equal(t, len(strings.TrimSpace(full)), chunks[len(chunks)-1].CharEnd)
}

func TestSliceChildrenCoversParentAndAnchors(t *testing.T) {
	para := strings.Repeat("Study notes sentence one. Sentence two follows here. ", 40)
	pages := []Page{{Page: 1, Text: para}, {Page: 2, Text: para}}
	parents := ChunkPages(pages)
	require.GreaterOrEqual(t, len(parents), 2)
	full := Extracted{Pages: pages}.FullText()
	for _, parent := range parents {
		children := SliceChildren(parent)
		require.GreaterOrEqual(t, len(children), 2, "a full parent needs several children")
		covered := make([]bool, len(parent.Text))
		for i, child := range children {
			assert.Equal(t, i, child.ChildIndex)
			assert.LessOrEqual(t, len(child.Text), ChildTargetChars)
			// Anchors are absolute offsets into the extracted text and
			// slice the exact embedded text.
			assert.Equal(t, child.Text, full[child.CharStart:child.CharEnd])
			assert.GreaterOrEqual(t, child.CharStart, parent.CharStart)
			assert.LessOrEqual(t, child.CharEnd, parent.CharEnd)
			// The same anchor relative to the parent slices parent text.
			rel := child.CharStart - parent.CharStart
			assert.Equal(t, child.Text, parent.Text[rel:rel+len(child.Text)])
			for pos := rel; pos < rel+len(child.Text); pos++ {
				covered[pos] = true
			}
			if i > 0 {
				// Overlap: each child starts before the previous ends.
				assert.Less(t, child.CharStart, children[i-1].CharEnd)
			}
		}
		// No gaps beyond whitespace: every non-space byte of the parent
		// is covered by some child.
		for pos, b := range parent.Text {
			if !isSpace(byte(b)) {
				assert.True(t, covered[pos], "parent byte %d (%q) not covered by any child", pos, b)
			}
		}
	}
}

func TestSliceChildrenSmallEmptyAndLongWord(t *testing.T) {
	assert.Nil(t, SliceChildren(Chunk{Text: "  \n ", CharStart: 10, CharEnd: 14}))

	small := SliceChildren(Chunk{Text: "hello world", CharStart: 5, CharEnd: 16})
	require.Len(t, small, 1)
	assert.Equal(t, ChildChunk{Text: "hello world", ChildIndex: 0, CharStart: 5, CharEnd: 16}, small[0])

	// A single very long word hard-splits at the target, still covering
	// the parent exactly.
	long := strings.Repeat("a", 1000)
	kids := SliceChildren(Chunk{Text: long, CharStart: 0, CharEnd: len(long)})
	require.GreaterOrEqual(t, len(kids), 3)
	covered := make([]bool, len(long))
	for _, kid := range kids {
		assert.LessOrEqual(t, len(kid.Text), ChildTargetChars)
		assert.Equal(t, kid.Text, long[kid.CharStart:kid.CharEnd])
		for pos := kid.CharStart; pos < kid.CharEnd; pos++ {
			covered[pos] = true
		}
	}
	for pos, ok := range covered {
		assert.True(t, ok, "byte %d of long word uncovered", pos)
	}
}

func TestSliceChildrenUnicodeAnchors(t *testing.T) {
	text := strings.Repeat("Le café résumé naïve über Straße — étude. ", 60)
	parent := Chunk{Text: text, CharStart: 100, CharEnd: 100 + len(text)}
	kids := SliceChildren(parent)
	require.GreaterOrEqual(t, len(kids), 2)
	for _, kid := range kids {
		assert.True(t, utf8.ValidString(kid.Text), "child text must be valid UTF-8")
		assert.Equal(t, kid.Text, text[kid.CharStart-100:kid.CharEnd-100])
	}
}

func TestChunkPagesEmptyAndSmall(t *testing.T) {
	assert.Nil(t, ChunkPages([]Page{{Page: 1, Text: "  \n "}}))
	chunks := ChunkPages([]Page{{Page: 3, Text: "hello world"}})
	require.Len(t, chunks, 1)
	assert.Equal(t, 3, chunks[0].Page)
	assert.Equal(t, 0, chunks[0].CharStart)
	assert.Equal(t, 11, chunks[0].CharEnd)
}

func TestTruncateRunes(t *testing.T) {
	assert.Equal(t, "hello", truncateRunes("hello", 24000))
	exact := strings.Repeat("é", 24000)
	assert.Equal(t, exact, truncateRunes(exact, 24000))
	long := strings.Repeat("é", 30000)
	got := truncateRunes(long, 24000)
	assert.Equal(t, 24000, utf8.RuneCountInString(got))
	assert.True(t, utf8.ValidString(got), "truncation must not split a rune")
	assert.Equal(t, "", truncateRunes(long, 0))
}

func TestParseSummary(t *testing.T) {
	s, err := ParseSummary("```json\n{\"summary\":\"About cells.\",\"key_topics\":[\"mitosis\"]}\n```")
	require.NoError(t, err)
	assert.Equal(t, "About cells.", s.Summary)
	assert.Equal(t, []string{"mitosis"}, s.KeyTopics)
	_, err = ParseSummary("no json here")
	assert.Error(t, err)
	_, err = ParseSummary(`{"summary":"  ","key_topics":[]}`)
	assert.Error(t, err)
}

// --- fakes ---

type fakeSidecar struct {
	extracted  Extracted
	extractErr error
	embedErr   error
	embedCalls int
	maxBatch   int
}

func (f *fakeSidecar) ExtractPDF(context.Context, string, []byte) (Extracted, error) {
	return f.extracted, f.extractErr
}
func (f *fakeSidecar) ExtractDocument(context.Context, string, []byte) (Extracted, error) {
	return f.extracted, f.extractErr
}
func (f *fakeSidecar) OCR(context.Context, string, []byte) (Extracted, error) {
	return f.extracted, f.extractErr
}
func (f *fakeSidecar) ExtractURL(context.Context, string) (Extracted, error) {
	return f.extracted, f.extractErr
}
func (f *fakeSidecar) ExtractYouTube(context.Context, string) (Extracted, error) {
	return f.extracted, f.extractErr
}
func (f *fakeSidecar) Embed(_ context.Context, texts []string) (string, [][]float32, error) {
	f.embedCalls++
	if len(texts) > f.maxBatch {
		f.maxBatch = len(texts)
	}
	if f.embedErr != nil {
		return "", nil, f.embedErr
	}
	vecs := make([][]float32, len(texts))
	for i := range vecs {
		vecs[i] = make([]float32, 384)
		vecs[i][0] = 1
	}
	return "fake-model", vecs, nil
}

type fakeBlobs struct{ data map[string][]byte }

func newFakeBlobs() *fakeBlobs { return &fakeBlobs{data: map[string][]byte{}} }
func (b *fakeBlobs) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	data, err := io.ReadAll(r)
	b.data[key] = data
	return int64(len(data)), err
}
func (b *fakeBlobs) Get(_ context.Context, key string) (io.ReadCloser, error) {
	data, ok := b.data[key]
	if !ok {
		return nil, fmt.Errorf("not exist")
	}
	return io.NopCloser(strings.NewReader(string(data))), nil
}
func (b *fakeBlobs) Delete(_ context.Context, key string) error {
	delete(b.data, key)
	return nil
}
func (b *fakeBlobs) Exists(_ context.Context, key string) (bool, error) {
	_, ok := b.data[key]
	return ok, nil
}

type fakeStore struct {
	src        db.Source
	replaceArg db.ReplaceSourceChunksParams
	replaced   bool
	replaceErr error
	events     []string
	summary    db.SetSourceSummaryParams
	notebook   db.Notebook
	user       db.User
}

func (s *fakeStore) GetSource(context.Context, pgtype.UUID) (db.Source, error) { return s.src, nil }
func (s *fakeStore) UpdateSourceStatus(ctx context.Context, arg db.UpdateSourceStatusParams) (db.Source, error) {
	// Mirror pgx: a cancelled context fails the write.
	if err := ctx.Err(); err != nil {
		return db.Source{}, err
	}
	s.src.Status = arg.Status
	s.src.Error = arg.Error
	return s.src, nil
}

// ReplaceSourceChunks mirrors the db layer's atomic replacement: on
// error nothing is mutated, on success the whole replacement lands.
func (s *fakeStore) ReplaceSourceChunks(_ context.Context, arg db.ReplaceSourceChunksParams) error {
	if s.replaceErr != nil {
		return s.replaceErr
	}
	s.replaceArg = arg
	s.replaced = true
	s.src.Status = "ready"
	s.src.Title = arg.Title
	s.src.PageCount = arg.PageCount
	s.src.CharCount = arg.CharCount
	s.src.EmbeddingModel = arg.EmbeddingModel
	s.src.ExtractedBlobKey = arg.ExtractedBlobKey
	return nil
}
func (s *fakeStore) SetSourceSummary(_ context.Context, arg db.SetSourceSummaryParams) (db.Source, error) {
	s.summary = arg
	s.src.Summary = arg.Summary
	return s.src, nil
}
func (s *fakeStore) GetNotebook(context.Context, pgtype.UUID) (db.Notebook, error) {
	return s.notebook, nil
}
func (s *fakeStore) GetUser(context.Context, pgtype.UUID) (db.User, error) { return s.user, nil }
func (s *fakeStore) CreateEvent(_ context.Context, arg db.CreateEventParams) (db.Event, error) {
	s.events = append(s.events, arg.Type)
	return db.Event{}, nil
}

func testUUID(b byte) pgtype.UUID {
	var id pgtype.UUID
	id.Bytes[0] = b
	id.Valid = true
	return id
}

func readyService() (*Service, *fakeStore, *fakeBlobs, *fakeSidecar) {
	store := &fakeStore{
		src: db.Source{
			ID: testUUID(1), NotebookID: testUUID(2), Type: "url",
			OriginalRef: pgtype.Text{String: "https://example.com/a", Valid: true},
			Status:      "queued", CreatedBy: testUUID(3),
		},
		notebook: db.Notebook{ID: testUUID(2), OutputLanguage: "yo"},
		user:     db.User{ID: testUUID(3)},
	}
	blobs := newFakeBlobs()
	side := &fakeSidecar{extracted: Extracted{
		Title: "Article", PageCount: 1,
		Pages: []Page{{Page: 1, Text: strings.Repeat("Cells divide. ", 300)}},
	}}
	return &Service{Store: store, Blobs: blobs, Sidecar: side}, store, blobs, side
}

func TestIngestReadyPath(t *testing.T) {
	svc, store, blobs, _ := readyService()
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	assert.Equal(t, "ready", store.src.Status)
	assert.Equal(t, "Article", store.src.Title)
	require.True(t, store.replaced, "parents+children replaced atomically")
	assert.Equal(t, store.src.NotebookID, store.replaceArg.NotebookID)
	// Parents are citation units; every parent has embedded children
	// anchored inside it, with sequential child indexes.
	totalChildren := 0
	for i, chunk := range store.replaceArg.Chunks {
		assert.Equal(t, int32(i), chunk.Position)
		require.NotEmpty(t, chunk.Children, "parent %d must have children", i)
		for j, child := range chunk.Children {
			assert.Equal(t, int32(j), child.ChildIndex)
			assert.GreaterOrEqual(t, child.CharStart, chunk.CharStart)
			assert.LessOrEqual(t, child.CharEnd, chunk.CharEnd)
			assert.Len(t, child.Embedding.Slice(), EmbeddingDim)
			assert.Equal(t, "fake-model", child.EmbeddingModel.String)
		}
		totalChildren += len(chunk.Children)
	}
	assert.Greater(t, totalChildren, len(store.replaceArg.Chunks),
		"children must outnumber parents for a multi-child source")
	assert.Equal(t, "fake-model", store.src.EmbeddingModel.String)
	assert.Contains(t, store.events, "source_ready")
	_, ok := blobs.data[store.src.ExtractedBlobKey.String]
	assert.True(t, ok, "extracted text blob stored")
}

func TestIngestEmbedBatchCap(t *testing.T) {
	svc, store, _, side := readyService()
	side.extracted.Pages = []Page{{Page: 1, Text: strings.Repeat("Cells divide and grow. ", 4000)}}
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	assert.LessOrEqual(t, side.maxBatch, EmbedBatchCap, "embed batches must respect the sidecar cap")
	assert.GreaterOrEqual(t, side.embedCalls, 2, "many children must be embedded across multiple batches")
}

func TestIngestReplaceFailureIsAtomicAndRetryDoesNotDuplicate(t *testing.T) {
	svc, store, _, _ := readyService()
	// Previous successful state that a failed re-ingest must not disturb.
	store.replaceArg = db.ReplaceSourceChunksParams{Chunks: []db.ReplaceSourceChunksChunk{{Position: 99}}}
	store.replaced = true
	store.replaceErr = errors.New("boom")

	err := svc.Ingest(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.Equal(t, "processing", store.src.Status, "retryable replace failure stays processing")
	require.Len(t, store.replaceArg.Chunks, 1)
	assert.Equal(t, int32(99), store.replaceArg.Chunks[0].Position, "previous chunks untouched on failure")

	store.replaceErr = nil
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	expectedParents := len(ChunkPages(svc.Sidecar.(*fakeSidecar).extracted.Pages))
	assert.Len(t, store.replaceArg.Chunks, expectedParents,
		"retry replaces exactly once, never appends/duplicates")
}

func TestIngestNonRetryableFailsImmediately(t *testing.T) {
	svc, store, _, side := readyService()
	side.extractErr = &SidecarError{Code: "no_captions", Status: 422}
	store.src.Type = "youtube"
	err := svc.Ingest(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.Equal(t, "failed", store.src.Status)
	assert.Contains(t, store.src.Error.String, "no captions")
	assert.Contains(t, store.events, "source_failed")
}

func TestIngestRetryableKeepsProcessingUntilFinal(t *testing.T) {
	svc, store, _, side := readyService()
	side.extractErr = &SidecarError{Code: "fetch_failed", Status: 502, Retryable: true}
	err := svc.Ingest(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.Equal(t, "processing", store.src.Status)
	err = svc.Ingest(context.Background(), store.src.ID, true)
	require.Error(t, err)
	assert.Equal(t, "failed", store.src.Status)
}

type fakeProvider struct {
	text    string
	models  []providers.Model
	listErr error
}

func (f fakeProvider) Kind() providers.ProviderKind { return providers.KindOpenAIChat }
func (f fakeProvider) Capabilities() providers.Capabilities {
	return providers.Capabilities{Streaming: true}
}
func (f fakeProvider) Chat(context.Context, providers.ChatRequest) (<-chan providers.StreamEvent, error) {
	return nil, errors.New("unused")
}
func (f fakeProvider) Complete(_ context.Context, req providers.ChatRequest) (*providers.Completion, error) {
	if !strings.Contains(req.Messages[0].Content, `"yo"`) {
		return nil, fmt.Errorf("language not in prompt")
	}
	return &providers.Completion{Text: f.text}, nil
}
func (f fakeProvider) ListModels(context.Context) ([]providers.Model, error) {
	return f.models, f.listErr
}

type fakeResolver struct{ err error }

func (r fakeResolver) ResolveDefault(context.Context, pgtype.UUID) (providers.Provider, string, error) {
	if r.err != nil {
		return nil, "", r.err
	}
	return fakeProvider{text: `{"summary":"S.","key_topics":["cells"]}`}, "m", nil
}

func TestSummarizeStoresAndNoConnectionGraceful(t *testing.T) {
	svc, store, _, _ := readyService()
	require.NoError(t, svc.Ingest(context.Background(), store.src.ID, false))
	svc.Resolver = fakeResolver{}
	require.NoError(t, svc.Summarize(context.Background(), store.src.ID, testUUID(3)))
	assert.Equal(t, "S.", store.summary.Summary.String)
	var topics []string
	require.NoError(t, json.Unmarshal(store.summary.KeyTopics, &topics))
	assert.Equal(t, []string{"cells"}, topics)

	svc.Resolver = fakeResolver{err: ErrNoConnection}
	err := svc.Summarize(context.Background(), store.src.ID, testUUID(3))
	require.Error(t, err)
	assert.Equal(t, "ready", store.src.Status, "source stays ready")
}

func TestSidecarClientErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "sekret", r.Header.Get("X-Pagr-Sidecar-Secret"))
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"scanned_pdf_unsupported","detail":"no text"}`))
	}))
	defer srv.Close()
	client := NewSidecarClient(srv.URL, "sekret")
	_, err := client.ExtractPDF(context.Background(), "x.pdf", []byte("%PDF-"))
	require.Error(t, err)
	assert.False(t, IsRetryable(err))
	var se *SidecarError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "scanned_pdf_unsupported", se.Code)
}

// --- ingest robustness: queues, timeouts, caps, failure marking ---

func TestIngestQueueAndWorkerCaps(t *testing.T) {
	queues := workerQueues()
	assert.Equal(t, IngestMaxWorkers, queues[IngestQueue].MaxWorkers)
	assert.Equal(t, 2, queues[IngestQueue].MaxWorkers,
		"2-vCPU production box: at most two concurrent ingests")
	assert.Equal(t, DefaultMaxWorkers, queues[river.QueueDefault].MaxWorkers)
	opts := ingestInsertOpts()
	assert.Equal(t, IngestQueue, opts.Queue, "ingest jobs must land on the capped queue")
	assert.Equal(t, MaxJobAttempts, opts.MaxAttempts)
}

func TestIngestTimeoutBudgetNestsSidecarBudgets(t *testing.T) {
	assert.Equal(t, IngestTimeout, (&IngestWorker{}).Timeout(nil))
	assert.Greater(t, IngestTimeout, sidecarExtractTimeout+sidecarEmbedTimeout,
		"one attempt must fit extraction plus embed batches, not cancel mid-embed")
}

func TestFailMarksFailedWithCancelledContext(t *testing.T) {
	svc, store, _, _ := readyService()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // e.g. the River job timeout fired mid-embed
	cause := &SidecarError{Code: "no_captions", Status: 422}
	err := svc.fail(ctx, store.src, cause, false)
	require.Error(t, err)
	assert.Equal(t, "failed", store.src.Status,
		"failure marking must survive context cancellation, not stick in processing")
	assert.Contains(t, store.src.Error.String, "no captions")
	assert.Contains(t, store.events, "source_failed")
}

func TestIngestOversizeExtractedTextIsNonRetryable(t *testing.T) {
	svc, store, _, side := readyService()
	side.extracted.Pages = []Page{{Page: 1, Text: strings.Repeat("a", MaxExtractedRunes+1)}}
	err := svc.Ingest(context.Background(), store.src.ID, false)
	require.Error(t, err)
	assert.Equal(t, "failed", store.src.Status, "oversize fails immediately, no retries")
	assert.Contains(t, store.src.Error.String, "too large")
	assert.Equal(t, 0, side.embedCalls, "oversize is rejected before embedding")
}

func TestSidecarClientOversizeResponseIsNonRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 4096)))
	}))
	defer srv.Close()
	client := NewSidecarClient(srv.URL, "sekret")
	client.maxResponseBytes = 1024
	_, err := client.ExtractURL(context.Background(), "https://example.com/a")
	require.Error(t, err)
	assert.False(t, IsRetryable(err), "truncated/oversize responses must not be retried")
	var se *SidecarError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "too_large", se.Code)
}

func TestSidecarClientBadJSONIsNonRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	client := NewSidecarClient(srv.URL, "sekret")
	_, err := client.ExtractURL(context.Background(), "https://example.com/a")
	require.Error(t, err)
	assert.False(t, IsRetryable(err))
	var se *SidecarError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, "sidecar_bad_response", se.Code)
}

// --- ConnectionResolver (summarize connection choice) ---

type fakeConnectionLister struct {
	views       []providers.ConnectionView
	providers   map[string]providers.Provider
	resolveErrs map[string]error
}

func (f *fakeConnectionLister) List(context.Context, pgtype.UUID) ([]providers.ConnectionView, error) {
	return f.views, nil
}

func (f *fakeConnectionLister) Resolve(_ context.Context, _ pgtype.UUID, id pgtype.UUID) (providers.Provider, providers.ConnectionView, error) {
	if err := f.resolveErrs[id.String()]; err != nil {
		return nil, providers.ConnectionView{}, err
	}
	provider, ok := f.providers[id.String()]
	if !ok {
		return nil, providers.ConnectionView{}, errors.New("unknown connection")
	}
	for _, v := range f.views {
		if v.ID == id {
			return provider, v, nil
		}
	}
	return nil, providers.ConnectionView{}, errors.New("unknown connection")
}

func connView(id byte, status string, created time.Time, lastUsed *time.Time, model string) providers.ConnectionView {
	return providers.ConnectionView{
		ID: testUUID(id), Status: status, CreatedAt: created,
		LastUsedAt: lastUsed, DefaultModel: model,
	}
}

func TestResolveDefaultMostRecentlyUsedNotOldest(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)
	t3 := t0.Add(3 * time.Hour)
	recent := t3
	// List order is creation order (oldest first), as the DB returns.
	views := []providers.ConnectionView{
		connView(1, "active", t0, nil, "old-model"),
		connView(3, "active", t1, &recent, "mru-model"),
		connView(2, "active", t2, nil, "new-model"),
		connView(4, "disabled", t2, &t3, "disabled-model"),
	}
	svc := &fakeConnectionLister{
		views: views,
		providers: map[string]providers.Provider{
			testUUID(1).String(): fakeProvider{},
			testUUID(2).String(): fakeProvider{},
			testUUID(3).String(): fakeProvider{},
			testUUID(4).String(): fakeProvider{},
		},
		resolveErrs: map[string]error{},
	}
	_, model, err := ConnectionResolver{Svc: svc}.ResolveDefault(context.Background(), testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "mru-model", model, "most recently used active connection wins")

	// With nothing ever used, the most recently connected wins (not
	// the oldest, which the previous first-active-wins logic picked).
	views[1].LastUsedAt = nil
	_, model, err = ConnectionResolver{Svc: svc}.ResolveDefault(context.Background(), testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "new-model", model)
}

func TestResolveDefaultModelFallbackViaListModels(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc := &fakeConnectionLister{
		views: []providers.ConnectionView{connView(1, "active", t0, nil, "")},
		providers: map[string]providers.Provider{
			testUUID(1).String(): fakeProvider{models: []providers.Model{
				{ID: "paid-model"},
				{ID: "free-model", Free: true},
				{ID: "later-free-model", Free: true},
			}},
		},
		resolveErrs: map[string]error{},
	}
	_, model, err := ConnectionResolver{Svc: svc}.ResolveDefault(context.Background(), testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "free-model", model, "first free model is the sane background choice")

	svc.providers[testUUID(1).String()] = fakeProvider{models: []providers.Model{{ID: "only-model"}}}
	_, model, err = ConnectionResolver{Svc: svc}.ResolveDefault(context.Background(), testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "only-model", model, "falls back to first listed model")
}

func TestResolveDefaultSkipsUnusableCandidates(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := t0.Add(time.Hour)
	// MRU candidate has no default model and lists none; the older
	// candidate has a default model and must be used instead.
	svc := &fakeConnectionLister{
		views: []providers.ConnectionView{
			connView(2, "active", t0, nil, "fallback-model"),
			connView(1, "active", t0, &recent, ""),
		},
		providers: map[string]providers.Provider{
			testUUID(1).String(): fakeProvider{models: nil},
			testUUID(2).String(): fakeProvider{},
		},
		resolveErrs: map[string]error{},
	}
	_, model, err := ConnectionResolver{Svc: svc}.ResolveDefault(ctx, testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "fallback-model", model)

	// A resolve failure on the MRU candidate also falls through.
	svc.resolveErrs[testUUID(1).String()] = errors.New("needs reconnect")
	svc.views[1].DefaultModel = "mru-model"
	_, model, err = ConnectionResolver{Svc: svc}.ResolveDefault(ctx, testUUID(9))
	require.NoError(t, err)
	assert.Equal(t, "fallback-model", model)
}

func TestResolveDefaultClearFailures(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	_, _, err := ConnectionResolver{}.ResolveDefault(ctx, testUUID(9))
	assert.ErrorIs(t, err, ErrNoConnection)

	svc := &fakeConnectionLister{
		views:       []providers.ConnectionView{connView(1, "needs_reconnect", t0, nil, "m")},
		providers:   map[string]providers.Provider{},
		resolveErrs: map[string]error{},
	}
	_, _, err = ConnectionResolver{Svc: svc}.ResolveDefault(ctx, testUUID(9))
	assert.ErrorIs(t, err, ErrNoConnection)

	svc.views = []providers.ConnectionView{connView(1, "active", t0, nil, "")}
	svc.providers[testUUID(1).String()] = fakeProvider{models: nil}
	_, _, err = ConnectionResolver{Svc: svc}.ResolveDefault(ctx, testUUID(9))
	assert.ErrorIs(t, err, ErrNoUsableModel)

	svc.providers[testUUID(1).String()] = fakeProvider{listErr: errors.New("upstream down")}
	_, _, err = ConnectionResolver{Svc: svc}.ResolveDefault(ctx, testUUID(9))
	assert.ErrorIs(t, err, ErrNoUsableModel)
	assert.ErrorContains(t, err, "upstream down")
}
