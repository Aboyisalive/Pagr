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
-- keep only the best child per parent chunk, then return the deduped
-- parents best-first. Callers get the parent citation unit plus the
-- winning child's anchors and distance.
--
-- Shape matters for the HNSW index: it can only serve
-- ORDER BY embedding <=> query LIMIT n. The previous shape deduped
-- with DISTINCT ON (chunk_id) ORDER BY chunk_id, distance before any
-- LIMIT, so the planner could never use
-- chunk_embeddings_embedding_hnsw_idx and instead bitmap/seq-scanned
-- the notebook and sorted every child. Now the ANN scan runs first
-- with an overfetch LIMIT (candidate_limit, sized by the caller at
-- ~10x limit_count: a parent has at most ~9 children, so 10x covers
-- the worst case where the closest children all share parents and
-- dedupe would otherwise starve the result), then DISTINCT ON keeps
-- the best child per parent among the candidates, then the outer
-- LIMIT applies. On a small or very selective notebook the planner
-- may still legitimately prefer an exact bitmap scan + sort; this
-- shape makes HNSW available when the notebook is large.
--
-- cfg sets the pgvector HNSW knobs transaction-locally
-- (set_config(..., true); a single statement is its own transaction,
-- so nothing leaks to the pooled connection). The MATERIALIZED cfg
-- CTE plus CROSS JOIN LATERAL makes the candidate scan depend on cfg,
-- so the settings are applied before the index scan starts.
-- ef_search is sized by the caller to at least candidate_limit (the
-- dynamic candidate list must cover the rows asked for; the pgvector
-- default of 40 would cap recall well below a 300-row overfetch).
-- iterative_scan=relaxed_order (pgvector >= 0.8) keeps scanning past
-- rows the notebook/enabled/source filters reject instead of
-- returning a short candidate list; relaxed order is safe here
-- because distances are exact per row and the outer query re-sorts.
-- max_scan_tuples is raised from the 20000 default so a notebook
-- that is a small slice of a large table does not stop the iterative
-- scan before candidate_limit matches are found. On pgvector < 0.8
-- the unknown hnsw.* settings are accepted as placeholders and
-- ignored, so this degrades to the pre-iterative behaviour rather
-- than erroring.
WITH cfg AS MATERIALIZED (
    SELECT set_config('hnsw.ef_search', sqlc.arg('ef_search')::int::text, true) AS ef_search,
           set_config('hnsw.iterative_scan', 'relaxed_order', true) AS iterative_scan,
           set_config('hnsw.max_scan_tuples', '100000', true) AS max_scan_tuples
),
candidates AS MATERIALIZED (
    SELECT cand.chunk_id,
           cand.child_id,
           cand.child_index,
           cand.child_char_start,
           cand.child_char_end,
           cand.distance,
           cand.embedding_model
    FROM cfg CROSS JOIN LATERAL (
        SELECT ce.chunk_id,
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
        ORDER BY ce.embedding <=> sqlc.arg('query_embedding')::vector(384)
        LIMIT sqlc.arg('candidate_limit')
    ) cand
),
best_child AS (
    SELECT DISTINCT ON (chunk_id)
        chunk_id, child_id, child_index,
        child_char_start, child_char_end, distance, embedding_model
    FROM candidates
    ORDER BY chunk_id, distance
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
