-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateUser :one
INSERT INTO users (email, password_hash, display_name, ui_language)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: UpdateUser :one
UPDATE users
SET display_name = $2,
    ui_language  = $3,
    auto_summarize = $4,
    updated_at   = now()
WHERE id = $1
RETURNING *;

-- name: UpdateUserPasswordHash :one
UPDATE users
SET password_hash = $2,
    updated_at    = now()
WHERE id = $1
RETURNING *;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = $1;
