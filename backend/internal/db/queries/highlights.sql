-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateHighlight :one
INSERT INTO highlights (source_id, user_id, color, anchor, note, shared)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetHighlight :one
SELECT * FROM highlights WHERE id = $1;

-- name: ListHighlightsBySource :many
SELECT * FROM highlights WHERE source_id = $1 ORDER BY created_at;

-- name: ListHighlightsBySourceForUser :many
SELECT * FROM highlights
WHERE source_id = $1 AND user_id = $2
ORDER BY created_at;

-- name: ListHighlightsByUser :many
SELECT * FROM highlights WHERE user_id = $1 ORDER BY created_at DESC;

-- name: UpdateHighlight :one
UPDATE highlights
SET color      = $2,
    anchor     = $3,
    note       = $4,
    shared     = $5,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteHighlight :exec
DELETE FROM highlights WHERE id = $1;
