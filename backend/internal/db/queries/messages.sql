-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateMessage :one
INSERT INTO messages (
    chat_id, role, content, citations, selection, model, connection_id,
    tokens_in, tokens_out
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetMessage :one
SELECT * FROM messages WHERE id = $1;

-- name: ListMessagesByChat :many
SELECT * FROM messages WHERE chat_id = $1 ORDER BY created_at, id;

-- name: ListMessagesByChatPage :many
SELECT * FROM messages WHERE chat_id = $1
ORDER BY created_at, id
LIMIT $2 OFFSET $3;

-- name: DeleteMessage :exec
DELETE FROM messages WHERE id = $1;
