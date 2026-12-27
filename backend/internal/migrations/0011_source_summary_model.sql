-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Plan 6.1: on-device summaries are saved by the browser with the
-- model that produced them, so the source records it like outputs do.
ALTER TABLE sources
    ADD COLUMN summary_model text;

-- +goose Down
ALTER TABLE sources
    DROP COLUMN IF EXISTS summary_model;
