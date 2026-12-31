-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateNote :one
INSERT INTO notes (
    notebook_id, author_id, title, content, plain_text, from_message_id,
    audio_blob_key, audio_mime_type, audio_duration_ms, audio_size_bytes
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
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

-- name: ListNotesByAuthor :many
-- Account deletion: the caller's notes cascade away wherever they
-- live, so their audio blobs must be collected first.
SELECT * FROM notes WHERE author_id = $1;
