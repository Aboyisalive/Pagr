-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateOutput :one
INSERT INTO outputs (
    notebook_id, created_by, kind, title, language, payload, source_ids,
    model, version, status, focus, error, connection_id,
    item_count, difficulty
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING *;

-- name: GetOutput :one
SELECT * FROM outputs WHERE id = $1;

-- name: ListOutputsByNotebook :many
SELECT * FROM outputs WHERE notebook_id = $1 ORDER BY created_at DESC, id DESC;

-- name: ListOutputsByNotebookPage :many
-- Payload is returned whole: the Studio panel opens an output from
-- this list and there is no GET /outputs/{id}, so eliding payload
-- here would break opening ready outputs while polling. The page
-- bound caps how many payloads one poll can carry.
SELECT * FROM outputs WHERE notebook_id = $1
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3;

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

-- name: SetOutputStatus :one
-- Worker status transitions (queued/running/failed) with the last
-- error for the UI; error is cleared by passing NULL.
UPDATE outputs
SET status     = $2,
    error      = $3,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: CompleteOutput :one
-- Worker success: persist the generated payload, model, and the
-- sources actually used, and mark ready in one write.
UPDATE outputs
SET payload    = $2,
    source_ids = $3,
    model      = $4,
    status     = 'ready',
    error      = NULL,
    updated_at = now()
WHERE id = $1
RETURNING *;

-- name: RequeueOutput :one
-- Retry of a failed output: back to queued on (possibly) a new
-- connection/model, error cleared. Only failed rows requeue; the
-- handler checks status first for the 409.
UPDATE outputs
SET status        = 'queued',
    error         = NULL,
    connection_id = $2,
    model         = $3,
    language      = $4,
    focus         = $5,
    updated_at    = now()
WHERE id = $1
RETURNING *;

-- name: DeleteOutput :exec
DELETE FROM outputs WHERE id = $1;

-- name: MaxOutputVersion :one
-- Next version for a title+kind in a notebook: regenerate creates a
-- new version linked by title and kind, versions coexist (Phase 10).
SELECT COALESCE(MAX(version), 0)::int AS max_version
FROM outputs
WHERE notebook_id = $1 AND kind = $2 AND title = $3;
