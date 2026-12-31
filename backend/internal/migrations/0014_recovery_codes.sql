-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Stage 0.4 password recovery codes: single-use codes a user can redeem
-- (with their email) to set a new password without the old one. Only the
-- SHA-256 hash of each code is stored; plain codes are shown once. Rows
-- cascade away with the user, and account export reads only
-- created_at/used_at metadata through the selective query below.
CREATE TABLE recovery_codes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  text NOT NULL UNIQUE,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Partial index: recovery flows and the remaining-count query only ever
-- touch a user's unused codes, so indexing just those rows keeps the
-- index small and exactly matches the hot query shape. It is the
-- justification for not indexing user_id over the whole history.
CREATE INDEX recovery_codes_unused_user_idx
    ON recovery_codes (user_id) WHERE used_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS recovery_codes_unused_user_idx;
DROP TABLE IF EXISTS recovery_codes;
