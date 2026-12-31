-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Phase 1C voice capture (flag PAGR_FEATURE_VOICE_ENABLED, off by
-- default): a voice source stores the audio as its original blob and
-- the user-reviewed transcript on the row, so ingestion chunks/embeds
-- the transcript without a sidecar call. A voice note carries its
-- audio attachment metadata on the note row. All new columns are
-- nullable: existing rows and the previous release are unaffected.
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'document', 'url', 'text', 'youtube', 'voice')),
    ADD COLUMN transcript        text,
    ADD COLUMN audio_duration_ms integer
        CHECK (audio_duration_ms IS NULL
               OR (audio_duration_ms > 0 AND audio_duration_ms <= 600000)),
    ADD COLUMN audio_mime_type   text,
    ADD COLUMN audio_size_bytes  bigint
        CHECK (audio_size_bytes IS NULL
               OR (audio_size_bytes > 0 AND audio_size_bytes <= 15728640));

ALTER TABLE notes
    ADD COLUMN audio_blob_key    text,
    ADD COLUMN audio_mime_type   text,
    ADD COLUMN audio_duration_ms integer
        CHECK (audio_duration_ms IS NULL
               OR (audio_duration_ms > 0 AND audio_duration_ms <= 600000)),
    ADD COLUMN audio_size_bytes  bigint
        CHECK (audio_size_bytes IS NULL
               OR (audio_size_bytes > 0 AND audio_size_bytes <= 15728640));

-- +goose Down
ALTER TABLE notes
    DROP COLUMN IF EXISTS audio_size_bytes,
    DROP COLUMN IF EXISTS audio_duration_ms,
    DROP COLUMN IF EXISTS audio_mime_type,
    DROP COLUMN IF EXISTS audio_blob_key;
-- Voice sources cannot survive the restored type check.
DELETE FROM sources WHERE type = 'voice';
ALTER TABLE sources
    DROP COLUMN IF EXISTS audio_size_bytes,
    DROP COLUMN IF EXISTS audio_mime_type,
    DROP COLUMN IF EXISTS audio_duration_ms,
    DROP COLUMN IF EXISTS transcript;
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'document', 'url', 'text', 'youtube'));
