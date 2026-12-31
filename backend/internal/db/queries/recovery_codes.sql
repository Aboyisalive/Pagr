-- SPDX-License-Identifier: AGPL-3.0-only

-- name: InsertRecoveryCode :one
INSERT INTO recovery_codes (user_id, code_hash)
VALUES ($1, $2)
RETURNING *;

-- name: DeleteUnusedRecoveryCodesByUser :exec
DELETE FROM recovery_codes
WHERE user_id = $1 AND used_at IS NULL;

-- name: CountUnusedRecoveryCodesByUser :one
SELECT count(*)
FROM recovery_codes
WHERE user_id = $1 AND used_at IS NULL;

-- name: ListRecoveryCodesByUser :many
-- Export metadata only: created_at/used_at, never code_hash.
SELECT created_at, used_at
FROM recovery_codes
WHERE user_id = $1
ORDER BY created_at, id;

-- name: BurnRecoveryCode :one
-- Atomic single-use burn: a concurrent or repeated attempt matches no
-- unused row and returns no rows.
UPDATE recovery_codes
SET used_at = now()
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL
RETURNING id;
