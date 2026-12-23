-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateNotebookAccess :one
INSERT INTO notebook_access (notebook_id, user_id, role, added_by)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: UpsertNotebookAccess :one
INSERT INTO notebook_access (notebook_id, user_id, role, added_by)
VALUES ($1, $2, $3, $4)
ON CONFLICT (notebook_id, user_id)
DO UPDATE SET role = EXCLUDED.role, added_by = EXCLUDED.added_by
RETURNING *;

-- name: GetNotebookAccess :one
SELECT * FROM notebook_access WHERE notebook_id = $1 AND user_id = $2;

-- name: ListNotebookAccessByNotebook :many
SELECT * FROM notebook_access WHERE notebook_id = $1 ORDER BY created_at;

-- name: ListNotebookAccessByUser :many
SELECT * FROM notebook_access WHERE user_id = $1 ORDER BY created_at;

-- name: ListNotebooksForUser :many
SELECT n.*
FROM notebooks n
JOIN notebook_access na ON na.notebook_id = n.id
WHERE na.user_id = $1
ORDER BY n.created_at DESC;

-- name: DeleteNotebookAccess :exec
DELETE FROM notebook_access WHERE notebook_id = $1 AND user_id = $2;
