-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateGroup :one
INSERT INTO groups (owner_id, name)
VALUES ($1, $2)
RETURNING *;

-- name: GetGroup :one
SELECT * FROM groups WHERE id = $1;

-- name: ListGroupsByOwner :many
SELECT * FROM groups WHERE owner_id = $1 ORDER BY created_at;

-- name: UpdateGroup :one
UPDATE groups
SET name       = $2,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteGroup :exec
DELETE FROM groups WHERE id = $1;
