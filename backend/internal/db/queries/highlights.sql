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

-- name: ListHighlightsBySourceForUserPage :many
SELECT * FROM highlights
WHERE source_id = $1 AND user_id = $2
ORDER BY created_at, id
LIMIT $3 OFFSET $4;

-- name: ListHighlightsByUser :many
SELECT * FROM highlights WHERE user_id = $1 ORDER BY created_at DESC;

-- name: ListHighlightsByNotebookForUser :many
SELECT h.id, h.source_id, h.user_id, h.color, h.anchor, h.note, h.shared,
       h.created_at, h.updated_at, s.title AS source_title
FROM highlights h
JOIN sources s ON s.id = h.source_id
WHERE s.notebook_id = $1 AND h.user_id = $2
ORDER BY h.created_at DESC;

-- name: ListHighlightsByNotebookForUserPage :many
SELECT h.id, h.source_id, h.user_id, h.color, h.anchor, h.note, h.shared,
       h.created_at, h.updated_at, s.title AS source_title
FROM highlights h
JOIN sources s ON s.id = h.source_id
WHERE s.notebook_id = $1 AND h.user_id = $2
ORDER BY h.created_at DESC, h.id DESC
LIMIT $3 OFFSET $4;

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
