-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateProviderConnection :one
INSERT INTO provider_connections (
    user_id, kind, adapter, base_url, default_model, credential_enc, nonce, key_id, label, meta, status
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: GetProviderConnection :one
SELECT * FROM provider_connections WHERE id = $1;

-- name: ListProviderConnectionsByUser :many
SELECT * FROM provider_connections WHERE user_id = $1 ORDER BY created_at;

-- name: ListProviderConnectionsByUserPage :many
-- Paged list-endpoint variant: only the returned page is decrypted
-- for masked last-4 hints. The unbounded query stays for internal
-- callers that must scan every connection (default-connection
-- resolution, ChatGPT client-id lookup).
SELECT * FROM provider_connections WHERE user_id = $1
ORDER BY created_at, id
LIMIT $2 OFFSET $3;

-- name: UpdateProviderConnection :one
UPDATE provider_connections
SET kind           = $2,
    adapter        = $3,
    base_url       = $4,
    default_model  = $5,
    credential_enc = $6,
    nonce          = $7,
    key_id         = $8,
    label          = $9,
    meta           = $10,
    status         = $11,
    updated_at     = now()
WHERE id = $1
RETURNING *;

-- name: UpdateProviderConnectionStatus :one
UPDATE provider_connections
SET status     = $2,
    updated_at = now()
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

-- name: SetProviderConnectionDefaultModel :one
UPDATE provider_connections
SET default_model = $2,
    updated_at    = now()
WHERE id = $1
RETURNING *;
