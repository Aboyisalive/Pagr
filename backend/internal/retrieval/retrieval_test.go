// SPDX-License-Identifier: AGPL-3.0-only

package retrieval

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
)

func uuid(b byte) pgtype.UUID {
	var u pgtype.UUID
	u.Bytes[15] = b
	u.Valid = true
	return u
}

func parentHit(chunk, source byte, position int32) ingest.ParentHit {
	return ingest.ParentHit{
		ChunkID: uuid(chunk), SourceID: uuid(source), SourceTitle: "Vector source",
		Position: position, Text: "vector text", Page: pgtype.Int4{Int32: 3, Valid: true},
		CharStart: 10, CharEnd: 60, Distance: 0.25,
	}
}

func ftsRow(chunk, source byte, position int32) db.SearchChunksByFullTextRow {
	return db.SearchChunksByFullTextRow{
		ID: uuid(chunk), SourceID: uuid(source), SourceTitle: "FTS source",
		Position: position, Text: "fts text", CharStart: 0, CharEnd: 40,
		SearchRank: 0.5,
	}
}

func TestFuseRRFOrderingAndDedupe(t *testing.T) {
	// Chunk 2 is rank 2 in both legs: 2/(62) beats chunk 1 (vector
	// rank 1 only, 1/61) and chunk 3 (FTS rank 1 only, 1/61).
	vector := []ingest.ParentHit{parentHit(1, 9, 0), parentHit(2, 9, 1)}
	fts := []db.SearchChunksByFullTextRow{ftsRow(3, 8, 0), ftsRow(2, 9, 1)}

	hits := fuse(vector, fts, nil, nil, 8)
	require.Len(t, hits, 3, "chunk in both legs appears once")
	assert.Equal(t, uuid(2), hits[0].ChunkID)
	assert.InDelta(t, 2.0/62, hits[0].Score, 1e-12)
	assert.Equal(t, 2, hits[0].VectorRank)
	assert.Equal(t, 2, hits[0].FTSRank)
	require.NotNil(t, hits[0].VectorDistance)
	assert.InDelta(t, 0.25, *hits[0].VectorDistance, 1e-9)

	// Chunks 1 and 3 tie on score (1/61) and best rank (1); the
	// tie-break is source id, so source 8 (chunk 3) precedes source 9.
	assert.Equal(t, uuid(3), hits[1].ChunkID)
	assert.Equal(t, 0, hits[1].VectorRank)
	assert.Equal(t, 1, hits[1].FTSRank)
	assert.Equal(t, "FTS source", hits[1].SourceTitle)
	assert.Nil(t, hits[1].VectorDistance)
	assert.Equal(t, uuid(1), hits[2].ChunkID)
	assert.Equal(t, 1, hits[2].VectorRank)
	assert.Equal(t, 0, hits[2].FTSRank)
}

func TestFuseDeterministicAndLimit(t *testing.T) {
	vector := []ingest.ParentHit{parentHit(1, 9, 0), parentHit(2, 9, 1), parentHit(3, 9, 2)}
	fts := []db.SearchChunksByFullTextRow{ftsRow(3, 9, 2), ftsRow(2, 9, 1), ftsRow(1, 9, 0)}

	first := fuse(vector, fts, nil, nil, 2)
	require.Len(t, first, 2)
	for i := 0; i < 20; i++ {
		assert.Equal(t, first, fuse(vector, fts, nil, nil, 2),
			"fusion must be deterministic across calls")
	}
	// Chunk 1 (ranks 1+3) and chunk 3 (3+1) tie at 1/61+1/63, just
	// above chunk 2 (2+2 = 2/62); the tie breaks by position.
	assert.Equal(t, uuid(1), first[0].ChunkID)
	assert.Equal(t, uuid(3), first[1].ChunkID)
}

func TestFuseSelectionBoost(t *testing.T) {
	vector := []ingest.ParentHit{parentHit(1, 9, 0), parentHit(2, 9, 1)}
	// Without boost chunk 1 wins; boosting chunk 2 adds 1/61 and
	// flips the order.
	hits := fuse(vector, nil, []pgtype.UUID{uuid(2)}, nil, 8)
	require.Len(t, hits, 2)
	assert.Equal(t, uuid(2), hits[0].ChunkID)
	assert.InDelta(t, 1.0/62+1.0/61, hits[0].Score, 1e-12)

	// Source boost: both hits share source 9, so both gain equally
	// and relative order is unchanged. A boost for a chunk neither
	// leg returned fabricates nothing.
	hits = fuse(vector, nil, []pgtype.UUID{uuid(99)}, []pgtype.UUID{uuid(9)}, 8)
	require.Len(t, hits, 2)
	assert.Equal(t, uuid(1), hits[0].ChunkID)
}

type fakeEmbedder struct {
	vectors [][]float32
	err     error
	last    []string
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) (string, [][]float32, error) {
	f.last = texts
	return "fake-model", f.vectors, f.err
}

type fakeQuerier struct {
	vectorRows []db.SearchParentChunksByVectorRow
	ftsRows    []db.SearchChunksByFullTextRow
	vectorArg  db.SearchParentChunksByVectorParams
	ftsArg     db.SearchChunksByFullTextParams
}

func (f *fakeQuerier) SearchParentChunksByVector(_ context.Context, arg db.SearchParentChunksByVectorParams) ([]db.SearchParentChunksByVectorRow, error) {
	f.vectorArg = arg
	return f.vectorRows, nil
}

func (f *fakeQuerier) SearchChunksByFullText(_ context.Context, arg db.SearchChunksByFullTextParams) ([]db.SearchChunksByFullTextRow, error) {
	f.ftsArg = arg
	return f.ftsRows, nil
}

func TestSearchWiringAndValidation(t *testing.T) {
	emb := &fakeEmbedder{vectors: [][]float32{make([]float32, ingest.EmbeddingDim)}}
	q := &fakeQuerier{
		vectorRows: []db.SearchParentChunksByVectorRow{{
			ChunkID: uuid(1), SourceID: uuid(9), SourceTitle: "Cells",
			Position: 0, Text: "mitochondria", Distance: 0.1,
		}},
		ftsRows: []db.SearchChunksByFullTextRow{ftsRow(2, 9, 1)},
	}
	svc := &Service{Queries: q, Embedder: emb}

	hits, err := svc.Search(context.Background(), Params{
		NotebookID: uuid(7), Query: "  mitochondria ATP ",
		SourceIDs: []pgtype.UUID{uuid(9), uuid(9)}, Limit: 100,
	})
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, []string{"mitochondria ATP"}, emb.last, "query is trimmed before embedding")
	assert.Equal(t, int32(CandidateLimit), q.vectorArg.LimitCount)
	assert.Equal(t, int32(CandidateLimit), q.ftsArg.LimitCount)
	assert.Equal(t, uuid(7), q.ftsArg.NotebookID)
	assert.Equal(t, []pgtype.UUID{uuid(9)}, q.ftsArg.SourceIds, "source ids deduped")
	assert.Equal(t, "mitochondria ATP", q.ftsArg.QueryText)

	_, err = svc.Search(context.Background(), Params{NotebookID: uuid(7), Query: "   "})
	assert.ErrorContains(t, err, "query is required")
	_, err = svc.Search(context.Background(), Params{Query: "x"})
	assert.ErrorContains(t, err, "notebook id is required")
	_, err = (&Service{Queries: q}).Search(context.Background(), Params{NotebookID: uuid(7), Query: "x"})
	assert.ErrorContains(t, err, "embedder is required")

	emb.err = errors.New("sidecar down")
	_, err = svc.Search(context.Background(), Params{NotebookID: uuid(7), Query: "x"})
	assert.ErrorContains(t, err, "sidecar down")
}
