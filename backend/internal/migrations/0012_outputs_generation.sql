-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Phase 10: generation runs as a River job on the triggering user's
-- connection. focus is the optional generation focus, error carries
-- the last failure for the UI retry state, and connection_id records
-- which connection to run on (no FK: deleting a connection must not
-- delete outputs; the job then fails honestly and can be retried).
ALTER TABLE outputs
    ADD COLUMN focus text NOT NULL DEFAULT '',
    ADD COLUMN error text,
    ADD COLUMN connection_id uuid;

-- +goose Down
ALTER TABLE outputs
    DROP COLUMN IF EXISTS connection_id,
    DROP COLUMN IF EXISTS error,
    DROP COLUMN IF EXISTS focus;
