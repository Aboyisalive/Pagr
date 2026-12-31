-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateSource :one
INSERT INTO sources (
    notebook_id, type, title, original_ref, blob_key, status, "error",
    summary, key_topics, page_count, char_count, embedding_model, created_by,
    transcript, audio_duration_ms, audio_mime_type, audio_size_bytes
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING *;

-- name: GetSource :one
SELECT * FROM sources WHERE id = $1;

-- name: ListSourcesByNotebook :many
SELECT * FROM sources WHERE notebook_id = $1 ORDER BY created_at;

-- name: ListSourcesByNotebookPage :many
SELECT * FROM sources WHERE notebook_id = $1
ORDER BY created_at, id
LIMIT $2 OFFSET $3;

-- name: ListReadySourcesByNotebook :many
SELECT * FROM sources
WHERE notebook_id = $1 AND status = 'ready'
ORDER BY created_at;

-- name: UpdateSource :one
UPDATE sources
SET title           = $2,
    original_ref    = $3,
    blob_key        = $4,
    status          = $5,
    "error"         = $6,
    summary         = $7,
    key_topics      = $8,
    page_count      = $9,
    char_count      = $10,
    embedding_model = $11,
    updated_at      = now()
WHERE id = $1
RETURNING *;

-- name: UpdateSourceStatus :one
UPDATE sources
SET status     = $2,
    "error"    = $3,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: SetSourceSummary :one
UPDATE sources
SET summary       = $2,
    key_topics    = $3,
    summary_model = $4,
    updated_at    = now()
WHERE id = $1
RETURNING *;

-- name: DeleteSource :exec
DELETE FROM sources WHERE id = $1;

-- name: SetSourceEnabled :one
UPDATE sources SET enabled = $2, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetSourceExtractedBlobKey :one
-- Capture sources (type 'capture') pre-write extracted.json at
-- creation; this records the key before the ingest job is enqueued.
UPDATE sources SET extracted_blob_key = $2, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetSourceIngested :one
UPDATE sources
SET status = 'ready', "error" = NULL, title = $2, page_count = $3,
    char_count = $4, embedding_model = $5, extracted_blob_key = $6,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: CountSourcesInNotebook :one
-- Validates client-supplied source_ids: every id must be a source of
-- this notebook (foreign ids count as missing, never leak).
SELECT COUNT(*)::int AS found
FROM sources
WHERE notebook_id = sqlc.arg('notebook_id')
  AND id = ANY(sqlc.arg('source_ids')::uuid[]);
