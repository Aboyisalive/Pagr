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
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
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
}

func (f *fakeSidecar) ExtractPDF(context.Context, string, []byte) (Extracted, error) {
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

type fakeStore struct {
	src      db.Source
	chunks   []db.CreateChunkParams
	events   []string
	summary  db.SetSourceSummaryParams
	notebook db.Notebook
	user     db.User
}

func (s *fakeStore) GetSource(context.Context, pgtype.UUID) (db.Source, error) { return s.src, nil }
func (s *fakeStore) UpdateSourceStatus(_ context.Context, arg db.UpdateSourceStatusParams) (db.Source, error) {
	s.src.Status = arg.Status
	s.src.Error = arg.Error
	return s.src, nil
}
func (s *fakeStore) SetSourceIngested(_ context.Context, arg db.SetSourceIngestedParams) (db.Source, error) {
	s.src.Status = "ready"
	s.src.Title = arg.Title
	s.src.PageCount = arg.PageCount
	s.src.CharCount = arg.CharCount
	s.src.EmbeddingModel = arg.EmbeddingModel
	s.src.ExtractedBlobKey = arg.ExtractedBlobKey
	return s.src, nil
}
func (s *fakeStore) SetSourceSummary(_ context.Context, arg db.SetSourceSummaryParams) (db.Source, error) {
	s.summary = arg
	s.src.Summary = arg.Summary
	return s.src, nil
}
func (s *fakeStore) DeleteChunksBySource(context.Context, pgtype.UUID) error {
	s.chunks = nil
	return nil
}
func (s *fakeStore) CreateChunk(_ context.Context, arg db.CreateChunkParams) (db.Chunk, error) {
	s.chunks = append(s.chunks, arg)
	return db.Chunk{}, nil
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
	assert.NotEmpty(t, store.chunks)
	assert.Equal(t, "fake-model", store.src.EmbeddingModel.String)
	assert.Contains(t, store.events, "source_ready")
	_, ok := blobs.data[store.src.ExtractedBlobKey.String]
	assert.True(t, ok, "extracted text blob stored")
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

type fakeProvider struct{ text string }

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
func (f fakeProvider) ListModels(context.Context) ([]providers.Model, error) { return nil, nil }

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
