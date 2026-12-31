<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# OCR (post-MVP Phase 1A): decision and design

Status: **implemented behind `PAGR_FEATURE_OCR_ENABLED`, off by
default everywhere including production.** Flip it only after the
real-photo validation below passes. Camera capture is Phase 1B and is
not part of this slice.

## Decision

**Tesseract, self-hosted in the sidecar, is the default OCR engine.**
PaddleOCR is deferred. Provider vision is a future explicit BYO
opt-in (Phase 1B), never the default and never Pagr-paid.

Likely final shape, unchanged from the plan: self-hosted default for
scanned print, BYO vision as an opt-in upgrade for handwriting and
whiteboards, chosen per capture by the user with the privacy cost
stated in the UI.

## Spike (2026-12-31)

Method: a synthetic set rendered at 1654px wide (print, multi-column,
low-light + noise + 1.2° skew, whiteboard proxy, handwriting proxy,
course-notes proxy), run on Amethyst constrained to 2 CPUs
(`taskset -c 0,1`, `OMP_THREAD_LIMIT=2`) to approximate the 2 vCPU /
8 GiB production VM. It is not the VM: absolute times will differ
there, and the set is synthetic. CER/WER are against the known text,
normalised (lowercase, punctuation stripped). The handwriting case is
an italic-font proxy with per-word jitter, **not real handwriting** —
it proves nothing about cursive notes.

| Case | Tesseract 5.5.6 (`eng`, psm 3) | PaddleOCR 3.8 mobile (PP-OCRv5 mobile det+rec) |
|---|---|---|
| Print | CER 0.000, WER 0.000, 0.63s | CER 0.000, WER 0.000, 15.1s |
| Multi-column | CER 0.000, WER 0.000, 0.64s (psm 3; psm 6/4 interleave columns, CER 0.589) | CER 0.589, WER 0.743, 15.4s (columns interleaved) |
| Low light/noise/skew | CER 0.004, WER 0.054, 0.62s | CER 0.004, WER 0.054, 13.1s |
| Whiteboard proxy | CER 0.020, WER 0.222, 0.40s (equation spacing, e.g. `F=ma`) | CER 0.020, WER 0.056, 9.3s |
| Handwriting proxy | CER 0.000, 0.46s (proxy only — see above) | CER 0.014, WER 0.045, 8.8s |
| Course notes proxy | CER 0.000, WER 0.000, 0.57s | CER 0.000, WER 0.000, 12.9s |
| Peak RSS | ~102 MB (child max) | 1.63–1.79 GB (in-process) |
| Install footprint | apt package + 4.1 MB `eng` tessdata | 1.4 GB venv (paddlepaddle 3.3.1 + paddleocr/paddlex + opencv) |
| Cold start | none (subprocess per page) | ~8–17s model init; first run crashed in oneDNN (`ConvertPirAttribute2RuntimeAttribute`) until `enable_mkldnn=False` |

Notes: Paddle times include per-call pipeline overhead on a
2-CPU constraint and would improve warm/unconstrained, but the gap is
an order of magnitude, and accuracy on this set was equal or worse
(reading order on multi-column is the failure that matters for
citations). Upstream PP-OCRv5 server models report ~1.83 GB average /
2.22 GB peak RAM on an 8-thread Xeon; the sidecar's production limit
is 2 GiB total (`mem_limit: 2g`, 1.0 CPU) and it already hosts the
fastembed embedding session. Paddle does not fit safely alongside it
on this VM size. Revisit if the VM grows or a much lighter runtime
(e.g. ONNX mobile models) is evaluated as its own spike.

| Criterion | Tesseract | PaddleOCR | Provider vision (BYO) |
|---|---|---|---|
| Printed scans | Excellent on the spike set | Equal on the spike set | Expected excellent |
| Handwriting / whiteboard | Known weakness: trained for print; cursive usually poor | Better models exist (server rec claims handwriting), unproven here, heavy | Expected best; layout/equations too |
| Time / RAM on 2 vCPU | ~0.5s/page, ~100 MB | ~9–15s/page, ~1.7 GB | Network + provider latency; no local RAM |
| Privacy | Images never leave the VM | Images never leave the VM | Page images sent to the user's provider |
| Cost | Free, no quota | Free, no quota | Burns the user's provider quota; needs a vision-capable model (not every BYO connection has one) |
| Works with no AI connection | Yes | Yes | No |
| Failure shape | Low-confidence words are visible in the output | Same, plus runtime fragility | Provider errors, model variance, hallucinated text risk |

Provider vision was not benchmarked with a real key in this spike:
doing so would send test images to a third party to prove a point the
table already makes, and its numbers would be model-specific anyway.
Benchmark it in 1B against the same real-photo set, per provider,
before offering it.

## What shipped in this slice

- Sidecar `POST /ocr` (secret-guarded like every sidecar endpoint,
  flag-gated): accepts a scanned PDF or a single image (≤ 25 MiB,
  ≤ 100 pages), renders pages grayscale at 200 DPI (pixel-capped,
  small images upscaled), runs tesseract `--psm 3` with a 30s
  per-page timeout and a 540s total deadline, one OCR job at a time
  (semaphore; a second caller waits 60s then gets retryable
  `ocr_busy`). Returns per-page text with mean confidence and
  word-level `{text, confidence, bbox}` regions, preserving every
  page number including blank pages. Almost no recognised text is a
  visible `422 ocr_no_text`, never an empty ready source.
- Go routing: ingestion extracts PDFs as before; a near-zero-text
  PDF (`scanned_pdf_unsupported`) is rerouted to a River `ocr` queue
  with **concurrency 1** when the flag is on, and fails visibly as
  before when it is off. The OCR job calls `/ocr`, then the existing
  chunk → embed → ready path runs unchanged, so citations carry the
  OCR page numbers. Page confidence and engine are stored in
  `extracted.json` for the 1B review UI.
- Failure visibility: `ocr_no_text` / `feature_disabled` /
  `too_large` are non-retryable and mark the source `failed` with a
  readable message; `ocr_unavailable` / `ocr_busy` / `ocr_timeout`
  retry within the normal 3-attempt budget, then fail visibly.
- Config: `PAGR_FEATURE_OCR_ENABLED` (default `false`; compose
  passes the same variable to worker and sidecar — both must agree)
  and `PAGR_OCR_LANG` (default `eng`; the sidecar image ships English
  tessdata only). The sidecar image installs `tesseract-ocr`; CI
  installs it too so the real-OCR tests cannot silently skip.
- OCR text is data, never instructions: it is chunked, embedded and
  cited like any other extracted text.

## Limitations (known, deliberate)

- English only until more tessdata packages are added to the image.
- Only near-zero-text PDFs route to OCR. A mixed PDF (text pages +
  scanned pages) keeps its text layer and its scanned pages stay
  blank; per-page routing is a follow-up.
- Handwriting is unproven and expected weak. Do not market OCR for
  handwritten notes until the real-photo set says otherwise.
- Equations lose spacing/structure (`F=ma`); tables become lines.
- 100-page cap per scan; larger scans fail visibly as `too_large`.

## Before flipping the flag in production

1. Real-photo set from Col: photographed textbook page, his own
   handwritten course notes, whiteboard, low light, multi-column
   handout. Measure CER/WER and time on the production VM size.
2. Confirm sidecar memory headroom with embedding + OCR together
   under the 2 GiB limit.
3. Set `PAGR_FEATURE_OCR_ENABLED=true` in `deploy/.env.prod`,
   redeploy, upload a scanned PDF, confirm it reaches `ready` and a
   cited answer lands on the right page. Rollback is setting it back
   to `false` (already-OCR'd sources stay ready).

## What remains for Phase 1B (camera)

Slice A (backend) has landed behind
`PAGR_FEATURE_CAPTURE_ENABLED` (off by default; also requires this
OCR flag) — see `docs/CAPTURE.md` for the endpoints, quota,
idempotency contract and data model. Still to do in 1B:

- Capture UI (Slice B): mobile camera/gallery, desktop
  webcam/drag-and-drop; multi-page session with
  reorder/retake/delete. Permissions-Policy now allows camera
  for self only (`camera=(self)` in Caddy and the Go API).
- Per-page OCR review UI (Slice B): editable text, low-confidence
  words marked — the backend now preserves the `/ocr` word
  regions/confidences through the Go client (`ingest.Word`) and
  returns them from `POST .../captures/ocr`.
- Save as note or source (backend done): originals kept in
  BlobStore with a per-user quota; offline queue is Slice B (the
  backend contract is the `(owner, client_id)` idempotency key);
  no AI connection required.
- Image source type end-to-end (backend done for captures):
  upload validation, edited-text `extracted.json` before enqueue,
  worker ingest without re-OCR, citations on photographed pages.
- BYO provider-vision opt-in for handwriting/whiteboard, with the
  privacy/cost copy and per-provider benchmark above.
- Mixed-PDF per-page OCR routing, and more OCR languages on demand.
