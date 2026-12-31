-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateNote :one
INSERT INTO notes (notebook_id, author_id, title, content, plain_text, from_message_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetNote :one
SELECT * FROM notes WHERE id = $1;

-- name: ListNotesByNotebook :many
SELECT * FROM notes WHERE notebook_id = $1 ORDER BY updated_at DESC;

-- name: ListNotesByNotebookPage :many
SELECT * FROM notes WHERE notebook_id = $1
ORDER BY updated_at DESC, id DESC
LIMIT $2 OFFSET $3;

-- name: SearchNotesByNotebook :many
SELECT * FROM notes
WHERE notebook_id = $1 AND plain_text ILIKE '%' || $2 || '%'
ORDER BY updated_at DESC;

-- name: UpdateNote :one
UPDATE notes
SET title      = $2,
    content    = $3,
    plain_text = $4,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteNote :exec
DELETE FROM notes WHERE id = $1;
