-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Phase 4B ingestion: per-source chat toggle, extracted-text blob key,
-- creator (events + summarize run as the triggering user), and the
-- per-user auto_summarize setting (default off, plan Phase 4/11).
ALTER TABLE sources
    ADD COLUMN enabled            boolean NOT NULL DEFAULT true,
    ADD COLUMN extracted_blob_key text,
    ADD COLUMN created_by         uuid REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE users
    ADD COLUMN auto_summarize boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE users DROP COLUMN IF EXISTS auto_summarize;
ALTER TABLE sources
    DROP COLUMN IF EXISTS created_by,
    DROP COLUMN IF EXISTS extracted_blob_key,
    DROP COLUMN IF EXISTS enabled;
