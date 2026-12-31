// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

type fakeParentSearcher struct {
	rows []db.SearchParentChunksByVectorRow
	err  error
	last db.SearchParentChunksByVectorParams
}

func (f *fakeParentSearcher) SearchParentChunksByVector(_ context.Context, arg db.SearchParentChunksByVectorParams) ([]db.SearchParentChunksByVectorRow, error) {
	f.last = arg
	return f.rows, f.err
}

func parentRow(chunkByte, childByte byte, childIndex, distance int) db.SearchParentChunksByVectorRow {
	chunk := testUUID(chunkByte)
	child := testUUID(childByte)
	return db.SearchParentChunksByVectorRow{
		ChunkID:        chunk,
		SourceID:       testUUID(9),
		Position:       int32(chunkByte),
		Text:           "parent text",
		Page:           pgtype.Int4{Int32: 1, Valid: true},
		CharStart:      0,
		CharEnd:        100,
		ChildID:        child,
		ChildIndex:     int32(childIndex),
		ChildCharStart: int32(childIndex * 10),
		ChildCharEnd:   int32(childIndex*10 + 10),
		Distance:       float64(distance) / 100,
		EmbeddingModel: pgtype.Text{String: "fake-model", Valid: true},
	}
}

func TestSearchParentsDedupesAndScores(t *testing.T) {
	// SQL dedupes in production; the Go layer must also dedupe if a
	// searcher returns several children of one parent, keeping the
	// first (best) occurrence.
	searcher := &fakeParentSearcher{rows: []db.SearchParentChunksByVectorRow{
		parentRow(1, 11, 0, 10),
		parentRow(1, 12, 1, 20), // same parent, worse child: dropped
		parentRow(2, 21, 3, 40),
	}}
	query := make([]float32, EmbeddingDim)
	hits, err := SearchParents(context.Background(), searcher, testUUID(7), nil, query, 0)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	assert.Equal(t, testUUID(1), hits[0].ChunkID)
	assert.Equal(t, testUUID(11), hits[0].BestChildID)
	assert.Equal(t, int32(0), hits[0].BestChildIndex)
	assert.InDelta(t, 0.1, hits[0].Distance, 1e-6)
	assert.InDelta(t, 0.9, hits[0].Score, 1e-6)
	assert.Equal(t, testUUID(2), hits[1].ChunkID)
	assert.Equal(t, int32(3), hits[1].BestChildIndex)
	// Defaults: limit falls back, nil sourceIDs becomes an explicit
	// empty list (meaning: all enabled sources in the notebook).
	assert.Equal(t, int32(DefaultParentSearchLimit), searcher.last.LimitCount)
	// Overfetch: 10x the parent limit, ef_search floored at 100.
	assert.Equal(t, int32(80), searcher.last.CandidateLimit)
	assert.Equal(t, int32(100), searcher.last.EfSearch)
	assert.NotNil(t, searcher.last.SourceIds)
	assert.Len(t, searcher.last.SourceIds, 0)
	assert.Equal(t, testUUID(7), searcher.last.NotebookID)
}

func TestSearchParentsValidationAndErrors(t *testing.T) {
	query := make([]float32, EmbeddingDim)
	_, err := SearchParents(context.Background(), nil, testUUID(7), nil, query, 8)
	assert.Error(t, err)
	_, err = SearchParents(context.Background(), &fakeParentSearcher{}, pgtype.UUID{}, nil, query, 8)
	assert.Error(t, err, "notebook id is required")
	_, err = SearchParents(context.Background(), &fakeParentSearcher{}, testUUID(7), nil, []float32{1, 2}, 8)
	assert.ErrorContains(t, err, "384")

	searcher := &fakeParentSearcher{err: errors.New("db down")}
	_, err = SearchParents(context.Background(), searcher, testUUID(7), []pgtype.UUID{testUUID(3)}, query, 5)
	assert.ErrorContains(t, err, "db down")
	assert.Equal(t, int32(5), searcher.last.LimitCount)
	assert.Equal(t, []pgtype.UUID{testUUID(3)}, searcher.last.SourceIds)
}

func TestVectorOverfetchSizing(t *testing.T) {
	// The usual retrieval leg asks for 30 parents: 300 candidates,
	// ef_search 300. Small limits floor ef_search at 100; huge limits
	// cap both so scan cost stays bounded.
	for _, tc := range []struct {
		limit, candidates, ef int32
	}{
		{1, 10, 100},
		{8, 80, 100},
		{30, 300, 300},
		{100, 1000, 1000},
		{500, 1000, 1000},
	} {
		candidates := vectorCandidateLimit(tc.limit)
		assert.Equal(t, tc.candidates, candidates, "limit %d", tc.limit)
		assert.Equal(t, tc.ef, vectorEfSearch(candidates), "limit %d", tc.limit)
		assert.GreaterOrEqual(t, candidates, tc.limit)
	}
}
