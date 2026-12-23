-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateNotebook :one
INSERT INTO notebooks (owner_id, title, instructions, output_language, access_mode)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetNotebook :one
SELECT * FROM notebooks WHERE id = $1;

-- name: ListNotebooksByOwner :many
SELECT * FROM notebooks WHERE owner_id = $1 ORDER BY created_at DESC;

-- name: UpdateNotebook :one
UPDATE notebooks
SET title           = $2,
    instructions    = $3,
    output_language = $4,
    access_mode     = $5,
    archived_at     = $6,
    updated_at      = now()
WHERE id = $1
RETURNING *;

-- name: DeleteNotebook :exec
DELETE FROM notebooks WHERE id = $1;
