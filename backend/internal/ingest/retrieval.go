// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	pgvector "github.com/pgvector/pgvector-go"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
)

// EmbeddingDim is the dimension the sidecar embedder returns (and the
// vector(384) columns store). Query vectors for SearchParents must
// match it.
const EmbeddingDim = 384

// DefaultParentSearchLimit is SearchParents' page size when the caller
// passes a non-positive limit (Phase 5 keeps the top few parents).
const DefaultParentSearchLimit = 8

// Vector-search overfetch sizing. The SQL runs the HNSW scan first
// (ORDER BY distance LIMIT candidate_limit) and only then dedupes
// children to parents, so candidate_limit must cover the worst case
// where the closest children all belong to the same few parents: a
// ~3,200-char parent sliced into ~450-char children with 15% overlap
// has at most ~9 children, so 10x the parent limit (300 at the usual
// CandidateLimit of 30) leaves at least limit parents after dedupe
// whenever that many parents exist near the query. The cap bounds
// scan cost for direct callers asking for very large limits.
const (
	vectorOverfetchFactor = 10
	maxVectorCandidates   = 1000
	// minEfSearch floors hnsw.ef_search: pgvector's default (40) is
	// below even a small overfetch, and ef_search below the candidate
	// LIMIT caps HNSW recall. 1000 is pgvector's ef_search maximum.
	minEfSearch = 100
	maxEfSearch = 1000
)

// vectorCandidateLimit is the ANN overfetch LIMIT for a parent limit.
func vectorCandidateLimit(limit int32) int32 {
	candidates := limit * vectorOverfetchFactor
	if candidates > maxVectorCandidates {
		candidates = maxVectorCandidates
	}
	if candidates < limit {
		candidates = limit
	}
	return candidates
}

// vectorEfSearch sizes hnsw.ef_search for a candidate overfetch: at
// least the candidate count (so the dynamic candidate list can hold
// every row the scan is asked to return), floored and capped.
func vectorEfSearch(candidateLimit int32) int32 {
	ef := candidateLimit
	if ef < minEfSearch {
		ef = minEfSearch
	}
	if ef > maxEfSearch {
		ef = maxEfSearch
	}
	return ef
}

// ParentHit is one deduped retrieval result: the parent chunk that Phase
// 5 will quote as context/citation, plus the child embedding that
// matched best and the cosine distance to it. Score is the cosine
// similarity (1 - Distance) for callers that prefer a higher-is-better
// number.
type ParentHit struct {
	ChunkID            pgtype.UUID
	SourceID           pgtype.UUID
	SourceTitle        string
	Position           int32
	Text               string
	Page               pgtype.Int4
	CharStart          int32
	CharEnd            int32
	BestChildID        pgtype.UUID
	BestChildIndex     int32
	BestChildCharStart int32
	BestChildCharEnd   int32
	Distance           float32
	Score              float32
	EmbeddingModel     string
}

// ParentSearcher is the sqlc surface SearchParents needs.
type ParentSearcher interface {
	SearchParentChunksByVector(ctx context.Context, arg db.SearchParentChunksByVectorParams) ([]db.SearchParentChunksByVectorRow, error)
}

// SearchParents runs the retrieval-ready vector search over child
// embeddings: children in notebookID (and, when sourceIDs is non-empty,
// only in those sources; otherwise every enabled source in the
// notebook) are ranked by cosine distance, deduped to their best child
// per parent chunk, and the deduped parents are returned best-first.
// The SQL already dedupes; the Go layer dedupes again defensively (in
// case a searcher returns overlapping rows) and fills Score. No HTTP
// endpoint exposes this yet; Phase 5 retrieval builds on it.
func SearchParents(ctx context.Context, q ParentSearcher, notebookID pgtype.UUID, sourceIDs []pgtype.UUID, queryEmbedding []float32, limit int32) ([]ParentHit, error) {
	if q == nil {
		return nil, fmt.Errorf("ingest: search parents: nil searcher")
	}
	if !notebookID.Valid {
		return nil, fmt.Errorf("ingest: search parents: notebook id is required")
	}
	if len(queryEmbedding) != EmbeddingDim {
		return nil, fmt.Errorf("ingest: search parents: query embedding must have %d dimensions, got %d", EmbeddingDim, len(queryEmbedding))
	}
	if limit <= 0 {
		limit = DefaultParentSearchLimit
	}
	if sourceIDs == nil {
		sourceIDs = []pgtype.UUID{}
	}
	candidateLimit := vectorCandidateLimit(limit)
	rows, err := q.SearchParentChunksByVector(ctx, db.SearchParentChunksByVectorParams{
		LimitCount:     limit,
		CandidateLimit: candidateLimit,
		EfSearch:       vectorEfSearch(candidateLimit),
		QueryEmbedding: pgvector.NewVector(queryEmbedding),
		NotebookID:     notebookID,
		SourceIds:      sourceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("ingest: search parents: %w", err)
	}
	hits := make([]ParentHit, 0, len(rows))
	seen := make(map[pgtype.UUID]bool, len(rows))
	for _, row := range rows {
		if seen[row.ChunkID] {
			continue
		}
		seen[row.ChunkID] = true
		distance := float32(row.Distance)
		hits = append(hits, ParentHit{
			ChunkID:            row.ChunkID,
			SourceID:           row.SourceID,
			SourceTitle:        row.SourceTitle,
			Position:           row.Position,
			Text:               row.Text,
			Page:               row.Page,
			CharStart:          row.CharStart,
			CharEnd:            row.CharEnd,
			BestChildID:        row.ChildID,
			BestChildIndex:     row.ChildIndex,
			BestChildCharStart: row.ChildCharStart,
			BestChildCharEnd:   row.ChildCharEnd,
			Distance:           distance,
			Score:              1 - distance,
			EmbeddingModel:     row.EmbeddingModel.String,
		})
	}
	return hits, nil
}
