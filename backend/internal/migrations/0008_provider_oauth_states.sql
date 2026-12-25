-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Pending OAuth flows for provider connections (Phase 3B): OpenRouter PKCE
-- (AI plan 5.3) and Sign in with ChatGPT (AI plan 5.2). One row per
-- authorization attempt, bound to the initiating user and session. Only
-- the SHA-256 hash of the random state is stored (never the raw state);
-- the PKCE code_verifier is stored encrypted with the provider credential
-- cipher. Rows are deleted atomically on callback consumption (single-use,
-- replay-safe) and expire after 10 minutes. session_id cascades with the
-- session row, so logout discards any pending flow.
CREATE TABLE provider_oauth_states (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_id        uuid REFERENCES sessions (id) ON DELETE CASCADE,
    provider          text NOT NULL CHECK (provider IN ('openrouter', 'chatgpt')),
    state_hash        text NOT NULL UNIQUE,
    code_verifier_enc bytea NOT NULL,
    verifier_nonce    bytea NOT NULL,
    verifier_key_id   text NOT NULL,
    nonce_hash        text,
    redirect_uri      text,
    client_id         text,
    expires_at        timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX provider_oauth_states_user_provider_idx
    ON provider_oauth_states (user_id, provider, expires_at);
CREATE INDEX provider_oauth_states_expires_idx
    ON provider_oauth_states (expires_at);

-- +goose Down
DROP INDEX IF EXISTS provider_oauth_states_expires_idx;
DROP INDEX IF EXISTS provider_oauth_states_user_provider_idx;
DROP TABLE IF EXISTS provider_oauth_states;
