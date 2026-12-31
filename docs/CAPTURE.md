<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Camera capture (post-MVP Phase 1B): decision and design

Status: **implemented behind `PAGR_FEATURE_CAPTURE_ENABLED`, off
by default everywhere including production.** Capture also
requires `PAGR_FEATURE_OCR_ENABLED` (Phase 1A); both flags must
be on or the capture endpoints answer 403 and `camera_capture`
is false. Slice A is the backend; slice B is the capture UI
(`web/src/features/capture/`: camera/gallery/webcam/drag-and-drop,
multi-page reorder/retake/delete, per-page editable OCR review
with low-confidence words marked, save as note/source, IndexedDB
offline queue replaying the idempotency `client_id`). Flip the
flags only after the real-photo validation below passes.

## Decision

**Photograph pages, OCR each page with the self-hosted sidecar
Tesseract (Phase 1A), let the user edit the result, then save the
edited text as a note or as a citable source — with the original
page images kept.** No AI provider connection is required at any
step: OCR is local, review is manual editing, and save-as-source
ingests the already-edited text (the worker never re-OCRs).

- Privacy: page images go only to the user's own Pagr VM (the
  sidecar), never to a provider. Provider-vision OCR for
  handwriting stays a future labelled BYO opt-in (see OCR.md).
- `Permissions-Policy: camera=(self), microphone=(self)` in
  Caddy and the Go API: the browser still prompts, and only the
  app's own origin may use the camera. Safe with the flags off.
- OCR text is data, never instructions: edited text is chunked,
  embedded and cited like any other extracted text.

## Flags and quota

- `PAGR_FEATURE_CAPTURE_ENABLED` (default `false`, both compose
  files) **and** `PAGR_FEATURE_OCR_ENABLED` must both be on.
  `GET /api/v1/config` reports required boolean `camera_capture`,
  true only when both are on (parallel to `voice_capture`).
  Create/OCR endpoints answer 403 `feature_disabled`-style problem
  (the voice convention) while either flag is off — checked after
  auth + notebook authorization, so strangers still get 404.
  Reading existing page images is **not** flag-gated.
- `PAGR_CAPTURE_QUOTA_BYTES` (default `524288000`, 500 MiB) caps
  total stored capture page-image bytes per user
  (`SUM(capture_pages.byte_size)` by owner). A save that would
  exceed it answers 413 and stores nothing.

## Endpoints (Slice A contract for Slice B)

All JSON is the generated OpenAPI contract in `api/openapi.yaml`.

### `POST /api/v1/notebooks/{id}/captures/ocr`

Multipart, single `file` field: one page image (≤10 MiB,
JPEG/PNG/WebP by magic-byte sniffing; claimed type never trusted).
Requires `add_source` — the OCR result is the draft of a
source/note the caller is about to add, so the role that may add
sources may OCR (recipients may not). Returns
`{text, confidence, words: [{text, confidence, bbox}], engine}`
(`bbox` is `[left, top, width, height]`, matching the sidecar).
Nothing is stored. Rate limit: capture bucket, 30/min default.
Failures: bad/oversize image 400 (HEIC specifically: convert to
JPEG or take a screenshot, for now); no text recognised 422;
OCR busy/unavailable/timeout 503 with `Retry-After` (retryable).

### `POST /api/v1/notebooks/{id}/captures`

Multipart: `client_id` (idempotency key), `save_as` (`note` or
`source`), optional `title`, and per page in order `files[]`
images (1–20 pages, ≤10 MiB each, magic-byte sniffed), `texts[]`
edited OCR text (missing/short entries are empty) and
`confidences[]` (0–100 as text; empty = unknown). Requires
`add_source` (the common gate: members/owners hold both
`add_source` and `edit_notes`; recipients hold neither) and both
flags. All-empty edited text is 400.

- **Idempotency / offline contract:** `client_id` is unique per
  owner. Slice B generates one per capture session, persists it
  with the queued payload, and replays the identical multipart
  after a network failure. A replay (or a lost-response retry)
  returns the existing capture with **200** and stores nothing
  new — no duplicate blobs, rows, quota charge, or ingest job.
  A concurrent first-save race is resolved by the unique
  constraint the same way.
- Success is **201** `{capture_id, save_as, source_id?, note_id?,
  page_count}`. Originals are stored at
  `captures/{capture_id}/{page}.{ext}`.
- `save_as=source`: creates a `type=capture` source (queued),
  writes the edited text as its `extracted.json` (engine
  `tesseract-edited`, per-page confidence preserved) and records
  the key **before** enqueueing the normal ingest job in the same
  transaction. The worker (`ingest` extract, type `capture`)
  reads that blob back — no re-OCR — then chunks/embeds with the
  photographed page numbers, so citations anchor to pages.
- `save_as=note`: creates a shared note (title, `plain_text` =
  pages joined with `--- Page N ---` markers, TipTap `content`
  in the existing note shape).
- Partial failure cleans up best-effort: blobs are written before
  the transaction, and any failure after that deletes them and
  rolls the rows back — never a ready-but-empty source.

### `GET /api/v1/captures/{id}/pages/{page}/file`

Original page image bytes: view role on the capture's notebook
(owner/member/recipient 200, stranger 404, anon 401), stored
content type, `Cache-Control: private, no-store`. Works with the
flags off (like voice audio playback).

## Data model (migration 0017; 0016 is Stage 2 study generation)

`captures` (id, owner_id, notebook_id, client_id, save_as
`note|source`, title, source_id/note_id `SET NULL` on linked-row
deletion, `UNIQUE(owner_id, client_id)`) and `capture_pages`
(capture_id cascade, owner_id cascade, page_number,
blob_key, content_type, byte_size, edited `ocr_text`, nullable
confidence, `UNIQUE(capture_id, page_number)`). Sources gain the
`capture` type. Account export includes captures + page metadata
(text, sizes, confidences — never blob keys or bytes); account
and notebook deletion remove the page blobs like source/voice
blobs (rows cascade).

## Limitations (known, deliberate)

- **HEIC unsupported**: iPhone photos must be converted to JPEG
  (or screenshotted) until support is added; the 400 says so.
- **Handwriting/whiteboards unproven** with Tesseract (see
  OCR.md spike): expect poor results until the BYO provider-vision
  opt-in exists. Confidence/words are exposed so the review UI
  can flag weak words, but nothing auto-corrects them.
- 10 MiB/page, 20 pages/capture, 500 MiB/user default quota.
- No page reorder/retake server-side: page order is multipart
  order at save time (Slice B owns session editing).
- English OCR only, per OCR.md.

## Before flipping the flags in production

1. Real-phone set (the OCR.md validation list): photographed
   textbook page, handwritten notes, whiteboard, low light —
   measure OCR quality and the per-page review burden.
2. Confirm capture quota behaviour and blob growth on the
   production volume; set `PAGR_CAPTURE_QUOTA_BYTES` if needed.
3. Verify on a real phone: camera prompt, deny path, retake,
   reorder, offline queue replay.
4. Set both `PAGR_FEATURE_CAPTURE_ENABLED=true` and
   `PAGR_FEATURE_OCR_ENABLED=true` in `deploy/.env.prod`,
   redeploy, capture a page end-to-end, confirm a cited answer
   lands on the right page. Rollback: set capture back to
   `false` (saved captures/sources/notes remain readable).

## Frontend notes (Slice B)

- Entry points (workspace header on desktop, bottom nav on
  mobile) render only when `camera_capture` is true; the modal is
  lazy-loaded, so flag-off users download none of it.
- Low-confidence marking threshold is 60/100
  (`LOW_CONFIDENCE` in `CaptureModal.tsx`); weak words are listed
  under the editable text, never auto-corrected.
- A 422 (no text) keeps the page and lets the user type the text
  or retake; a network failure on save queues the whole capture
  on-device (max 5) and replays it idempotently.
- Saved-capture originals are readable via the page-file
  endpoint, but source/note payloads do not yet link back to
  their capture id, so the UI does not show originals after save;
  that linkage is a follow-up.
