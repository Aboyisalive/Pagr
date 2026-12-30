-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Alpha document uploads: Word/LibreOffice/Markdown/text files join PDFs
-- as file-backed sources. original_ref stores the uploaded filename so
-- the worker/download endpoint know the exact document format.
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'document', 'url', 'text', 'youtube'));

-- +goose Down
ALTER TABLE sources DROP CONSTRAINT sources_type_check;
ALTER TABLE sources
    ADD CONSTRAINT sources_type_check
    CHECK (type IN ('pdf', 'url', 'text', 'youtube'));
