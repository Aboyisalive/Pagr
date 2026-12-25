-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateProviderOAuthState :one
INSERT INTO provider_oauth_states (
    user_id, session_id, provider, state_hash, code_verifier_enc,
    verifier_nonce, verifier_key_id, nonce_hash, redirect_uri, client_id,
    expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: ConsumeProviderOAuthState :one
-- Atomic single-use consumption: the DELETE ... RETURNING means exactly
-- one callback can redeem a given state, even under concurrent replays.
DELETE FROM provider_oauth_states WHERE state_hash = $1
RETURNING *;

-- name: DeleteExpiredProviderOAuthStates :exec
DELETE FROM provider_oauth_states WHERE expires_at <= $1;
