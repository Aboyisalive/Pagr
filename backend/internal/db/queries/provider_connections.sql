-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateProviderConnection :one
INSERT INTO provider_connections (
    user_id, provider, kind, base_url, credential_enc, nonce, label
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetProviderConnection :one
SELECT * FROM provider_connections WHERE id = $1;

-- name: ListProviderConnectionsByUser :many
SELECT * FROM provider_connections WHERE user_id = $1 ORDER BY created_at;

-- name: UpdateProviderConnection :one
UPDATE provider_connections
SET provider       = $2,
    kind           = $3,
    base_url       = $4,
    credential_enc = $5,
    nonce          = $6,
    label          = $7,
    updated_at     = now()
WHERE id = $1
RETURNING *;

-- name: TouchProviderConnection :one
UPDATE provider_connections
SET last_used_at = now(),
    updated_at   = now()
WHERE id = $1
RETURNING *;

-- name: DeleteProviderConnection :exec
DELETE FROM provider_connections WHERE id = $1;
