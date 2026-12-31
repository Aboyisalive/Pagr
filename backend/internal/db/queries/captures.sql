-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateCapture :one
INSERT INTO captures (
    id, owner_id, notebook_id, client_id, save_as, title
)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetCapture :one
SELECT * FROM captures WHERE id = $1;

-- name: GetCaptureByOwnerClientID :one
SELECT * FROM captures WHERE owner_id = $1 AND client_id = $2;

-- name: SetCaptureLink :one
UPDATE captures
SET source_id = $2, note_id = $3
WHERE id = $1
RETURNING *;

-- name: ListCapturesByNotebook :many
SELECT * FROM captures WHERE notebook_id = $1 ORDER BY created_at, id;

-- name: ListCapturesByOwner :many
SELECT * FROM captures WHERE owner_id = $1 ORDER BY created_at, id;

-- name: CreateCapturePage :one
INSERT INTO capture_pages (
    capture_id, owner_id, page_number, blob_key, content_type,
    byte_size, ocr_text, confidence
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetCapturePage :one
SELECT * FROM capture_pages WHERE capture_id = $1 AND page_number = $2;

-- name: ListCapturePagesByCapture :many
SELECT * FROM capture_pages WHERE capture_id = $1 ORDER BY page_number;

-- name: ListCapturePagesByOwner :many
SELECT * FROM capture_pages WHERE owner_id = $1 ORDER BY page_number, id;

-- name: SumCapturePageBytesByOwner :one
SELECT COALESCE(SUM(byte_size), 0)::bigint AS total
FROM capture_pages
WHERE owner_id = $1;
