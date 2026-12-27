-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateOutput :one
INSERT INTO outputs (
    notebook_id, created_by, kind, title, language, payload, source_ids,
    model, version, status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: GetOutput :one
SELECT * FROM outputs WHERE id = $1;

-- name: ListOutputsByNotebook :many
SELECT * FROM outputs WHERE notebook_id = $1 ORDER BY created_at DESC;

-- name: UpdateOutput :one
UPDATE outputs
SET title      = $2,
    language   = $3,
    payload    = $4,
    source_ids = $5,
    model      = $6,
    version    = $7,
    status     = $8,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteOutput :exec
DELETE FROM outputs WHERE id = $1;

-- name: MaxOutputVersion :one
-- Next version for a kind in a notebook (versions coexist, plan F7).
SELECT COALESCE(MAX(version), 0)::int AS max_version
FROM outputs
WHERE notebook_id = $1 AND kind = $2;
