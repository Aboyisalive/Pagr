-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateChunk :one
INSERT INTO chunks (source_id, position, text, page, char_start, char_end)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetChunk :one
SELECT * FROM chunks WHERE id = $1;

-- name: ListChunksBySource :many
SELECT * FROM chunks WHERE source_id = $1 ORDER BY position;

-- name: DeleteChunk :exec
DELETE FROM chunks WHERE id = $1;

-- name: DeleteChunksBySource :exec
DELETE FROM chunks WHERE source_id = $1;

-- Vector search runs over child embeddings (chunk_embeddings.sql);
-- parents have no embedding column since migration 0010.
-- name: SearchChunksByFullText :many
-- Retrieval full-text search (Phase 5): parent chunks in one notebook's
-- enabled sources (an empty source_ids list means every enabled source
-- in the notebook; a non-empty list restricts to those sources, still
-- requiring enabled so a toggled-off source never reaches the context),
-- ranked by ts_rank_cd over websearch_to_tsquery. Ordering is fully
-- deterministic (rank, then source, then position) so RRF ranks are
-- stable across calls.
SELECT c.id, c.source_id, s.title AS source_title, c.position, c.text,
       c.page, c.char_start, c.char_end,
       ts_rank_cd(c.tsv, websearch_to_tsquery('english', sqlc.arg('query_text')))::float8 AS search_rank
FROM chunks c
JOIN sources s ON s.id = c.source_id
WHERE s.notebook_id = sqlc.arg('notebook_id')
  AND s.enabled
  AND (COALESCE(cardinality(sqlc.arg('source_ids')::uuid[]), 0) = 0
       OR c.source_id = ANY(sqlc.arg('source_ids')::uuid[]))
  AND c.tsv @@ websearch_to_tsquery('english', sqlc.arg('query_text'))
ORDER BY search_rank DESC, c.source_id, c.position
LIMIT sqlc.arg('limit_count');

-- name: GetChunkInNotebook :one
-- Citation validation (Phase 5B client messages): resolve a chunk only
-- when its source belongs to the given notebook, returning the fields
-- the Appendix C citation payload needs. A chunk from another notebook
-- is indistinguishable from a missing one.
SELECT c.id, c.source_id, s.title AS source_title, c.page,
       c.char_start, c.char_end, c.text
FROM chunks c
JOIN sources s ON s.id = c.source_id
WHERE c.id = sqlc.arg('chunk_id')
  AND s.notebook_id = sqlc.arg('notebook_id');

-- name: ListGenerationChunks :many
-- Plan 6.1 generation context: chunks of ready, enabled sources in one
-- notebook (empty source_ids means every such source), in reading
-- order. The handler caps tokens; this only bounds the row count.
SELECT c.id, c.source_id, s.title AS source_title, c.position, c.text,
       c.page, c.char_start, c.char_end
FROM chunks c
JOIN sources s ON s.id = c.source_id
WHERE s.notebook_id = sqlc.arg('notebook_id')
  AND s.enabled
  AND s.status = 'ready'
  AND (COALESCE(cardinality(sqlc.arg('source_ids')::uuid[]), 0) = 0
       OR c.source_id = ANY(sqlc.arg('source_ids')::uuid[]))
ORDER BY s.created_at, c.source_id, c.position
LIMIT sqlc.arg('limit_count');

-- name: CountGenerationChunks :one
-- Phase 10 pre-enqueue validation: generation needs at least one
-- non-blank chunk in ready, enabled sources (empty source_ids means
-- every such source) before a queued row is persisted.
SELECT COUNT(*)::int AS chunk_count
FROM chunks c
JOIN sources s ON s.id = c.source_id
WHERE s.notebook_id = sqlc.arg('notebook_id')
  AND s.enabled
  AND s.status = 'ready'
  AND btrim(c.text) <> ''
  AND (COALESCE(cardinality(sqlc.arg('source_ids')::uuid[]), 0) = 0
       OR c.source_id = ANY(sqlc.arg('source_ids')::uuid[]));
