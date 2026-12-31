# SPDX-License-Identifier: AGPL-3.0-only
"""OCR for scanned PDFs and page images (Phase 1A).

Tesseract runs self-hosted in this sidecar (see docs/OCR.md for the
decision and spike data). The Go worker only routes near-zero-text
PDFs here; this module accepts a PDF (detected by ``%PDF`` magic) or a
single image and returns per-page text with word-level confidence and
bounding boxes, preserving every page number including blank pages.

OCR text is data, never instructions: recognised text comes from
untrusted source material, so it is chunked/embedded/cited like any
other extracted text and must never be treated as commands.

Concurrency: the River ``ocr`` queue (one worker) is the primary
gate. A module-level semaphore of one is belt-and-braces so a direct
caller cannot run two OCR jobs (each up to 2 tesseract threads)
against the embedding session on the same small VM.
"""

import csv
import io
import math
import os
import subprocess
import threading
import time
from typing import Any

import pymupdf

from app.config import MAX_EXTRACTED_TEXT_CHARS, ocr_lang
from app.errors import ApiError

# Mirrors the Go-side upload cap (PAGR_MAX_PDF_MB=25). The sidecar
# enforces it again so a direct caller cannot exhaust memory here.
MAX_OCR_BYTES = 25 * 1024 * 1024

# Page cap for scanned inputs: at ~0.6s/page a 100-page scan is already
# a ~1m OCR job; the total deadline below bounds it absolutely.
MAX_OCR_PAGES = 100

# Render cap: 25M grayscale pixels is ~25 MB in memory per page.
MAX_OCR_PIXELS_PER_PAGE = 25_000_000

OCR_RENDER_DPI = 200

# Per-page tesseract budget, and the whole-document deadline (the Go
# client's OCR budget is 600s; this must nest inside it).
OCR_PAGE_TIMEOUT_SECONDS = 30
OCR_TOTAL_TIMEOUT_SECONDS = 540

# Words kept per page (text and confidences beyond this are dropped,
# not the page). Guards the response payload against pathological
# dense pages.
MAX_WORDS_PER_PAGE = 5000

# Minimum total non-whitespace characters for OCR to count as having
# read the scan at all; below this the page(s) are blank or illegible
# and the failure must be visible, not an empty ready source.
MIN_OCR_CHARS = 10

# How long a second OCR request waits for the semaphore before the
# caller is told to retry (503 ocr_busy) instead of queueing unbounded.
OCR_SEMAPHORE_TIMEOUT_SECONDS = 60

_OCR_SEMAPHORE = threading.BoundedSemaphore(1)


def _render_zoom(page: pymupdf.Page, is_pdf: bool) -> float:
    """Zoom for rendering ``page`` at OCR_RENDER_DPI within the pixel cap.

    Huge pages scale down so pixels stay under the cap. A small image
    (rendered width under 1200px) scales up by up to 2x the render
    zoom, still within the pixel cap: tesseract is markedly worse on
    small renders, and upscaling a scan costs no accuracy the way
    downscaling a huge page does.
    """
    zoom = OCR_RENDER_DPI / 72.0
    rect = page.rect
    width, height = rect.width, rect.height
    if width <= 0 or height <= 0:
        return zoom
    pixels = width * height * zoom * zoom
    if pixels > MAX_OCR_PIXELS_PER_PAGE:
        return math.sqrt(MAX_OCR_PIXELS_PER_PAGE / (width * height))
    if not is_pdf and width * zoom < 1200:
        upscale = min(zoom * 2, math.sqrt(MAX_OCR_PIXELS_PER_PAGE / (width * height)))
        if upscale > zoom:
            return upscale
    return zoom


def _tsv_int(row: dict[str, str], name: str) -> int:
    try:
        return int(float(row.get(name) or 0))
    except ValueError:
        return 0


def _parse_tsv(tsv_text: str) -> tuple[list[dict[str, Any]], str, float | None]:
    """Parse tesseract TSV into (words, page text, mean confidence).

    Words with conf < 0 (structural rows) or empty text are dropped.
    Page text is grouped by (block, paragraph, line): words joined
    with spaces, lines with newlines, blocks with a blank line.
    """
    words: list[dict[str, Any]] = []
    # Ordered line groups: (block, par, line) -> word texts, with the
    # block number kept alongside so block breaks render as "\n\n".
    lines: list[tuple[int, list[str]]] = []
    line_index: dict[tuple[str, str, str], int] = {}
    reader = csv.DictReader(io.StringIO(tsv_text), delimiter="\t")
    for row in reader:
        if len(words) >= MAX_WORDS_PER_PAGE:
            break
        text = (row.get("text") or "").strip()
        if not text:
            continue
        try:
            confidence = float(row.get("conf") or -1)
        except ValueError:
            continue
        if confidence < 0:
            continue

        words.append(
            {
                "text": text,
                "confidence": confidence,
                "bbox": [_tsv_int(row, "left"), _tsv_int(row, "top"),
                         _tsv_int(row, "width"), _tsv_int(row, "height")],
            }
        )
        key = (row.get("block_num") or "", row.get("par_num") or "", row.get("line_num") or "")
        try:
            block_num = int(key[0])
        except ValueError:
            block_num = 0
        position = line_index.get(key)
        if position is None:
            line_index[key] = len(lines)
            lines.append((block_num, [text]))
        else:
            lines[position][1].append(text)

    parts: list[str] = []
    previous_block: int | None = None
    for block_num, line_words in lines:
        if previous_block is not None and block_num != previous_block:
            parts.append("\n\n")
        elif parts:
            parts.append("\n")
        parts.append(" ".join(line_words))
        previous_block = block_num
    page_text = "".join(parts)

    mean_confidence = (
        sum(word["confidence"] for word in words) / len(words) if words else None
    )
    return words, page_text, mean_confidence


def _run_tesseract(png_bytes: bytes, language: str, timeout: float) -> str:
    """Run tesseract on one rendered page; return its TSV output."""
    env = dict(os.environ)
    env["OMP_THREAD_LIMIT"] = "2"
    try:
        result = subprocess.run(
            ["tesseract", "stdin", "stdout", "--psm", "3", "-l", language, "tsv"],
            input=png_bytes,
            capture_output=True,
            timeout=timeout,
            env=env,
            check=False,
        )
    except FileNotFoundError as exc:
        raise ApiError(503, "ocr_unavailable", "OCR engine is not available") from exc
    except subprocess.TimeoutExpired as exc:
        raise ApiError(504, "ocr_timeout", "OCR timed out on a page") from exc
    if result.returncode != 0:
        # Never leak stderr (paths, argv) to the caller.
        raise ApiError(503, "ocr_unavailable", "OCR engine failed on a page")
    return result.stdout.decode("utf-8", errors="replace")


def ocr_file(data: bytes) -> dict[str, Any]:
    """OCR a scanned PDF or a single image.

    Returns ``{engine, language, pages: [{page, text, confidence,
    words}], page_count, mean_confidence}`` preserving every page
    (blank pages keep their page number with empty text). Raises
    ApiError with the stable codes the Go worker branches on.
    """
    if not _OCR_SEMAPHORE.acquire(timeout=OCR_SEMAPHORE_TIMEOUT_SECONDS):
        raise ApiError(503, "ocr_busy", "OCR is busy; please try again")
    try:
        return _ocr_file_locked(data)
    finally:
        _OCR_SEMAPHORE.release()


def _ocr_file_locked(data: bytes) -> dict[str, Any]:
    is_pdf = data.startswith(b"%PDF-")
    invalid_code = "invalid_pdf" if is_pdf else "invalid_image"
    invalid_detail = (
        "could not parse file as a PDF" if is_pdf else "could not parse file as an image"
    )
    if not data:
        raise ApiError(422, invalid_code, invalid_detail)
    try:
        document = pymupdf.open(stream=data, filetype="pdf" if is_pdf else None)
    except Exception as exc:
        raise ApiError(422, invalid_code, invalid_detail) from exc

    language = ocr_lang()
    pages: list[dict[str, Any]] = []
    total_chars = 0
    non_whitespace_chars = 0
    confidence_sum = 0.0
    confidence_words = 0
    deadline = time.monotonic() + OCR_TOTAL_TIMEOUT_SECONDS
    with document:
        if document.needs_pass:
            raise ApiError(
                422, invalid_code, "password-protected files are not supported"
            )
        if is_pdf and not document.is_pdf:
            raise ApiError(422, "invalid_pdf", "file is not a PDF")
        if document.page_count == 0:
            raise ApiError(422, invalid_code, invalid_detail)
        if document.page_count > MAX_OCR_PAGES:
            raise ApiError(413, "too_large", "file has too many pages")

        for index, page in enumerate(document):
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise ApiError(504, "ocr_timeout", "OCR exceeded its total time budget")
            zoom = _render_zoom(page, document.is_pdf)
            pixmap = page.get_pixmap(
                matrix=pymupdf.Matrix(zoom, zoom), colorspace=pymupdf.Colorspace(pymupdf.CS_GRAY)
            )
            timeout = min(float(OCR_PAGE_TIMEOUT_SECONDS), remaining)
            tsv_text = _run_tesseract(pixmap.tobytes("png"), language, timeout)
            words, page_text, confidence = _parse_tsv(tsv_text)
            pages.append(
                {
                    "page": index + 1,
                    "text": page_text,
                    "confidence": confidence,
                    "words": words,
                }
            )
            confidence_sum += sum(word["confidence"] for word in words)
            confidence_words += len(words)
            total_chars += len(page_text)
            if total_chars > MAX_EXTRACTED_TEXT_CHARS:
                # Abort during OCR instead of accumulating an unbounded
                # text payload; non-retryable too_large.
                raise ApiError(
                    413, "too_large", "OCR text exceeds the extraction limit"
                )
            non_whitespace_chars += sum(1 for char in page_text if not char.isspace())

    if non_whitespace_chars < MIN_OCR_CHARS:
        raise ApiError(
            422, "ocr_no_text", "OCR could not read any text from this scan"
        )
    mean_confidence = (
        confidence_sum / confidence_words if confidence_words else None
    )
    return {
        "engine": "tesseract",
        "language": language,
        "pages": pages,
        "page_count": len(pages),
        "mean_confidence": mean_confidence,
    }
