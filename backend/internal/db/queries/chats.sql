-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateChat :one
INSERT INTO chats (notebook_id, user_id, title)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetChat :one
SELECT * FROM chats WHERE id = $1;

-- name: ListChatsByNotebook :many
SELECT * FROM chats WHERE notebook_id = $1 ORDER BY created_at;

-- name: ListChatsByNotebookAndUser :many
SELECT * FROM chats
WHERE notebook_id = $1 AND user_id = $2
ORDER BY created_at;

-- name: UpdateChatTitle :one
UPDATE chats
SET title      = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteChat :exec
DELETE FROM chats WHERE id = $1;
