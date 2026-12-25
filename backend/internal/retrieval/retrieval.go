// SPDX-License-Identifier: AGPL-3.0-only

// Package retrieval is Phase 5A hybrid retrieval: embed the query via
// the sidecar, run vector search over child embeddings (deduped to
// parent chunks) and Postgres full-text search over parents, then merge
// the two ranked lists with Reciprocal Rank Fusion. It backs
// POST /notebooks/{id}/retrieve (the on-device path) and, in Phase 5B,
// server-side cited chat.
package retrieval

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
)

const (
	// CandidateLimit is how many parents each leg (vector, FTS)
	// contributes before fusion (build plan Phase 5: top 30 + top 30).
	CandidateLimit = 30
	// DefaultLimit is the fused result size when Params.Limit is 0
	// (build plan: keep the top 8).
	DefaultLimit = 8
	// MaxLimit caps Params.Limit; larger values are clamped here and
	// rejected at the HTTP layer.
	MaxLimit = 20
	// RRFK is the Reciprocal Rank Fusion constant: a hit at 1-based
	// rank r in a list contributes 1/(RRFK+r) to its score.
	RRFK = 60
	// MaxQueryChars bounds the query text (HTTP layer enforces too).
	MaxQueryChars = 2000
)

// Embedder is the sidecar surface retrieval needs (ingest.SidecarClient
// in production, fakes in tests).
type Embedder interface {
	Embed(ctx context.Context, texts []string) (model string, vectors [][]float32, err error)
}

// Querier is the sqlc surface retrieval needs (*db.Queries in
// production). It must also satisfy ingest.ParentSearcher for the
// vector leg.
type Querier interface {
	ingest.ParentSearcher
	SearchChunksByFullText(ctx context.Context, arg db.SearchChunksByFullTextParams) ([]db.SearchChunksByFullTextRow, error)
}

// Params is one retrieval request.
type Params struct {
	NotebookID pgtype.UUID
	Query      string
	// SourceIDs restricts retrieval to these sources. Empty means
	// every enabled source in the notebook. Either way a disabled
	// (toggled-off) source never contributes, and sources from other
	// notebooks never leak in: both SQL legs filter on notebook +
	// enabled.
	SourceIDs []pgtype.UUID
	// Limit is the fused result size: 0 means DefaultLimit, values
	// above MaxLimit are clamped.
	Limit int
	// BoostChunkIDs / BoostSourceIDs implement selection priority
	// (specific replying / highlighted passage): they form a third
	// RRF list. A retrieved hit whose chunk is boosted gets an extra
	// 1/(60+rank) by its position in BoostChunkIDs; a hit from a
	// boosted source (and not itself chunk-boosted) gets
	// 1/(60+len(BoostChunkIDs)+position). Boosting only re-ranks
	// retrieved hits; it never fabricates a hit that neither leg
	// returned. The selected passage text itself is carried
	// separately into the assembled context (see AssembleContext).
	BoostChunkIDs  []pgtype.UUID
	BoostSourceIDs []pgtype.UUID
}

// Hit is one fused retrieval result: the parent chunk to quote, its
// source, the RRF score, and the 1-based rank in each leg (0 when the
// leg did not return it).
type Hit struct {
	ChunkID     pgtype.UUID
	SourceID    pgtype.UUID
	SourceTitle string
	Position    int32
	Text        string
	Page        pgtype.Int4
	CharStart   int32
	CharEnd     int32
	Score       float64
	VectorRank  int
	FTSRank     int
	// VectorDistance is the best child's cosine distance when the
	// vector leg returned this chunk.
	VectorDistance *float64
}

// Service runs hybrid retrieval over a Querier + Embedder.
type Service struct {
	Queries  Querier
	Embedder Embedder
}

// Search embeds the query, runs both legs at CandidateLimit, fuses
// with RRF, applies selection boosts, and returns the top hits.
func (s *Service) Search(ctx context.Context, p Params) ([]Hit, error) {
	if s == nil || s.Queries == nil {
		return nil, fmt.Errorf("retrieval: queries are required")
	}
	if s.Embedder == nil {
		return nil, fmt.Errorf("retrieval: embedder is required")
	}
	if !p.NotebookID.Valid {
		return nil, fmt.Errorf("retrieval: notebook id is required")
	}
	query := strings.TrimSpace(p.Query)
	if query == "" {
		return nil, fmt.Errorf("retrieval: query is required")
	}
	if len([]rune(query)) > MaxQueryChars {
		return nil, fmt.Errorf("retrieval: query exceeds %d characters", MaxQueryChars)
	}
	limit := p.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	sourceIDs := dedupeUUIDs(p.SourceIDs)

	_, vectors, err := s.Embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, fmt.Errorf("retrieval: embed query: %w", err)
	}
	if len(vectors) != 1 {
		return nil, fmt.Errorf("retrieval: embed query: got %d vectors, want 1", len(vectors))
	}

	vectorHits, err := ingest.SearchParents(ctx, s.Queries, p.NotebookID, sourceIDs, vectors[0], CandidateLimit)
	if err != nil {
		return nil, fmt.Errorf("retrieval: vector search: %w", err)
	}
	ftsRows, err := s.Queries.SearchChunksByFullText(ctx, db.SearchChunksByFullTextParams{
		NotebookID: p.NotebookID,
		SourceIds:  sourceIDs,
		QueryText:  query,
		LimitCount: CandidateLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("retrieval: full-text search: %w", err)
	}

	return fuse(vectorHits, ftsRows, p.BoostChunkIDs, p.BoostSourceIDs, limit), nil
}

// fuse merges the two ranked legs (and the selection-boost list) with
// Reciprocal Rank Fusion. Pure and deterministic: score ties break by
// best single-leg rank, then source id, chunk position, chunk id, so
// repeated calls over the same lists return identical orderings.
func fuse(vectorHits []ingest.ParentHit, ftsRows []db.SearchChunksByFullTextRow, boostChunks, boostSources []pgtype.UUID, limit int) []Hit {
	byChunk := make(map[pgtype.UUID]*Hit, len(vectorHits)+len(ftsRows))
	order := make([]*Hit, 0, len(vectorHits)+len(ftsRows))
	get := func(id pgtype.UUID) *Hit {
		if h, ok := byChunk[id]; ok {
			return h
		}
		h := &Hit{ChunkID: id}
		byChunk[id] = h
		order = append(order, h)
		return h
	}

	for i, vh := range vectorHits {
		h := get(vh.ChunkID)
		if h.VectorRank != 0 {
			continue // duplicate parent from the vector leg: best rank wins
		}
		rank := i + 1
		h.VectorRank = rank
		h.Score += 1 / float64(RRFK+rank)
		h.SourceID = vh.SourceID
		h.SourceTitle = vh.SourceTitle
		h.Position = vh.Position
		h.Text = vh.Text
		h.Page = vh.Page
		h.CharStart = vh.CharStart
		h.CharEnd = vh.CharEnd
		d := float64(vh.Distance)
		h.VectorDistance = &d
	}
	for i, row := range ftsRows {
		h := get(row.ID)
		if h.FTSRank != 0 {
			continue
		}
		rank := i + 1
		h.FTSRank = rank
		h.Score += 1 / float64(RRFK+rank)
		if h.VectorRank == 0 {
			// FTS-only hit: fill the citation fields from this leg.
			h.SourceID = row.SourceID
			h.SourceTitle = row.SourceTitle
			h.Position = row.Position
			h.Text = row.Text
			h.Page = row.Page
			h.CharStart = row.CharStart
			h.CharEnd = row.CharEnd
		}
	}

	// Selection boost as a third RRF list (see Params).
	chunkBoostRank := make(map[pgtype.UUID]int, len(boostChunks))
	for i, id := range dedupeUUIDs(boostChunks) {
		chunkBoostRank[id] = i + 1
	}
	sourceBoostRank := make(map[pgtype.UUID]int, len(boostSources))
	for i, id := range dedupeUUIDs(boostSources) {
		sourceBoostRank[id] = len(chunkBoostRank) + i + 1
	}
	for _, h := range order {
		if rank, ok := chunkBoostRank[h.ChunkID]; ok {
			h.Score += 1 / float64(RRFK+rank)
		} else if rank, ok := sourceBoostRank[h.SourceID]; ok {
			h.Score += 1 / float64(RRFK+rank)
		}
	}

	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if ba, bb := bestRank(a), bestRank(b); ba != bb {
			return ba < bb
		}
		if c := bytes.Compare(a.SourceID.Bytes[:], b.SourceID.Bytes[:]); c != 0 {
			return c < 0
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return bytes.Compare(a.ChunkID.Bytes[:], b.ChunkID.Bytes[:]) < 0
	})

	if limit > len(order) {
		limit = len(order)
	}
	hits := make([]Hit, 0, limit)
	for _, h := range order[:limit] {
		hits = append(hits, *h)
	}
	return hits
}

func bestRank(h *Hit) int {
	best := 0
	for _, r := range []int{h.VectorRank, h.FTSRank} {
		if r > 0 && (best == 0 || r < best) {
			best = r
		}
	}
	if best == 0 {
		return CandidateLimit + 1
	}
	return best
}

func dedupeUUIDs(ids []pgtype.UUID) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	seen := make(map[pgtype.UUID]bool, len(ids))
	for _, id := range ids {
		if !id.Valid || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
