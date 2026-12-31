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

-- name: ListNotebooksForUserPage :many
-- Paged list-endpoint variant. The role filter (every role that
-- access.Allowed grants ActionView) and the role itself are resolved
-- in this one query, before LIMIT/OFFSET, so paging never returns
-- short pages and the handler needs no per-row role lookup (N+1).
SELECT n.id, n.owner_id, n.title, n.instructions, n.output_language,
       n.access_mode, n.archived_at, n.created_at, n.updated_at,
       na.role AS role
FROM notebooks n
JOIN notebook_access na ON na.notebook_id = n.id
WHERE na.user_id = $1
  AND na.role IN ('owner', 'member', 'recipient')
ORDER BY n.created_at DESC, n.id DESC
LIMIT $2 OFFSET $3;

-- name: DeleteNotebookAccess :exec
DELETE FROM notebook_access WHERE notebook_id = $1 AND user_id = $2;
