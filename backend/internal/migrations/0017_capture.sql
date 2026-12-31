-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Phase 1B camera capture (flag PAGR_FEATURE_CAPTURE_ENABLED, off by
-- default; also requires PAGR_FEATURE_OCR_ENABLED): one captures row
-- per saved multi-page capture, linked to the note or source it
-- created, with one capture_pages row per original page image and
-- its user-reviewed (edited) OCR text. (owner_id, client_id) is the
-- idempotency key for offline retries; page bytes live in BlobStore
-- under captures/{capture_id}/{page}.{ext} and count against the
-- per-user capture quota (capture_pages.owner_id denormalises the
-- owner for the quota sum, account export and deletion).
CREATE TABLE captures (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    notebook_id uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    client_id   text NOT NULL CHECK (char_length(client_id) BETWEEN 1 AND 200),
    save_as     text NOT NULL CHECK (save_as IN ('note', 'source')),
    title       text,
    source_id   uuid REFERENCES sources (id) ON DELETE SET NULL,
    note_id     uuid REFERENCES notes (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_id, client_id)
);

CREATE TABLE capture_pages (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    capture_id   uuid NOT NULL REFERENCES captures (id) ON DELETE CASCADE,
    owner_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    page_number  integer NOT NULL CHECK (page_number >= 1),
    blob_key     text NOT NULL,
    content_type text NOT NULL,
    byte_size    bigint NOT NULL CHECK (byte_size > 0),
    ocr_text     text NOT NULL DEFAULT '',
    confidence   double precision,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (capture_id, page_number)
);

CREATE INDEX captures_notebook_idx ON captures (notebook_id);
CREATE INDEX captures_owner_idx ON captures (owner_id);
CREATE INDEX capture_pages_owner_idx ON capture_pages (owner_id);

-- Capture sources join voice in the type check. The extracted text
-- is written by the capture create handler before enqueueing, so
-- ingestion reads it back instead of re-OCRing (see worker.go).
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'document', 'url', 'text', 'youtube', 'voice', 'capture'));

-- +goose Down
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
DELETE FROM sources WHERE type = 'capture';
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'document', 'url', 'text', 'youtube', 'voice'));
DROP INDEX IF EXISTS capture_pages_owner_idx;
DROP INDEX IF EXISTS captures_owner_idx;
DROP INDEX IF EXISTS captures_notebook_idx;
DROP TABLE IF EXISTS capture_pages;
DROP TABLE IF EXISTS captures;
