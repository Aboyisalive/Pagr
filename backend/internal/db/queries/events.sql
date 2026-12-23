-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateEvent :one
INSERT INTO events (user_id, notebook_id, type, payload)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetEvent :one
SELECT * FROM events WHERE id = $1;

-- name: ListEventsByUser :many
SELECT * FROM events WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2;

-- name: ListEventsByNotebook :many
SELECT * FROM events WHERE notebook_id = $1 ORDER BY created_at DESC LIMIT $2;
