-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateChunkEmbedding :one
INSERT INTO chunk_embeddings (chunk_id, source_id, notebook_id, child_index, char_start, char_end, embedding, embedding_model)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetChunkEmbedding :one
SELECT * FROM chunk_embeddings WHERE id = $1;

-- name: ListChunkEmbeddingsByChunk :many
SELECT * FROM chunk_embeddings WHERE chunk_id = $1 ORDER BY child_index;

-- name: ListChunkEmbeddingsBySource :many
SELECT * FROM chunk_embeddings WHERE source_id = $1 ORDER BY chunk_id, child_index;

-- name: DeleteChunkEmbeddingsBySource :exec
DELETE FROM chunk_embeddings WHERE source_id = $1;

-- name: SearchParentChunksByVector :many
-- Retrieval-ready vector search (Phase 5): rank child embeddings by
-- cosine distance within one notebook and its enabled sources (an
-- empty source_ids list means every enabled source in the notebook),
-- keep only the best child per parent chunk (DISTINCT ON), then return
-- the deduped parents best-first. Callers get the parent citation unit
-- plus the winning child's anchors and distance.
WITH best_child AS (
    SELECT DISTINCT ON (ce.chunk_id)
        ce.chunk_id,
        ce.id AS child_id,
        ce.child_index,
        ce.char_start AS child_char_start,
        ce.char_end AS child_char_end,
        (ce.embedding <=> sqlc.arg('query_embedding')::vector(384))::float8 AS distance,
        ce.embedding_model
    FROM chunk_embeddings ce
    JOIN sources s ON s.id = ce.source_id
    WHERE ce.notebook_id = sqlc.arg('notebook_id')
      AND ce.embedding IS NOT NULL
      AND s.enabled
      AND (COALESCE(cardinality(sqlc.arg('source_ids')::uuid[]), 0) = 0
           OR ce.source_id = ANY(sqlc.arg('source_ids')::uuid[]))
    ORDER BY ce.chunk_id, ce.embedding <=> sqlc.arg('query_embedding')::vector(384)
)
SELECT c.id AS chunk_id, c.source_id, s.title AS source_title,
       c.position, c.text, c.page,
       c.char_start, c.char_end,
       b.child_id, b.child_index, b.child_char_start, b.child_char_end,
       b.distance, b.embedding_model
FROM best_child b
JOIN chunks c ON c.id = b.chunk_id
JOIN sources s ON s.id = c.source_id
ORDER BY b.distance ASC, c.source_id, c.position
LIMIT sqlc.arg('limit_count');
