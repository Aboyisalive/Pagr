-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateChunk :one
INSERT INTO chunks (source_id, position, text, page, char_start, char_end, embedding, embedding_model)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetChunk :one
SELECT * FROM chunks WHERE id = $1;

-- name: ListChunksBySource :many
SELECT * FROM chunks WHERE source_id = $1 ORDER BY position;

-- name: DeleteChunk :exec
DELETE FROM chunks WHERE id = $1;

-- name: DeleteChunksBySource :exec
DELETE FROM chunks WHERE source_id = $1;

-- name: SearchChunksByVector :many
SELECT *
FROM chunks
WHERE source_id = ANY(sqlc.arg('source_ids')::uuid[])
  AND embedding IS NOT NULL
ORDER BY embedding <=> sqlc.arg('query_embedding')::vector(384)
LIMIT sqlc.arg('limit_count');

-- name: SearchChunksByFullText :many
SELECT c.*, ts_rank_cd(c.tsv, websearch_to_tsquery('english', sqlc.arg('query_text'))) AS search_rank
FROM chunks c
WHERE c.source_id = ANY(sqlc.arg('source_ids')::uuid[])
  AND c.tsv @@ websearch_to_tsquery('english', sqlc.arg('query_text'))
ORDER BY search_rank DESC
LIMIT sqlc.arg('limit_count');
