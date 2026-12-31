# SPDX-License-Identifier: AGPL-3.0-only
"""Source text extraction: PDF (here) and URL (below in this module).

PDF extraction uses PyMuPDF and preserves the exact per-page text so the Go
ingestion worker can chunk with page/offset metadata that anchors back to
the source. A PDF whose total non-whitespace text is near zero is almost
certainly scanned images; OCR is post-MVP, so it is rejected with
``scanned_pdf_unsupported`` instead of silently producing no chunks.
"""

import asyncio
from typing import Any

import httpx
import pymupdf
import trafilatura

from app.config import MAX_EXTRACTED_TEXT_CHARS
from app.errors import ApiError
from app.ssrf import fetch_public_bytes

# Mirrors the Go-side default upload cap (PAGR_MAX_PDF_MB=25). The sidecar
# enforces it again so a direct caller cannot exhaust memory here.
MAX_PDF_BYTES = 25 * 1024 * 1024

# Minimum total non-whitespace characters for a PDF to count as text-based.
MIN_EXTRACTABLE_CHARS = 100

# Page cap: a 25 MiB PDF can declare tens of thousands of near-empty
# pages; beyond this it is not a study source. Mirrors the Go worker's
# MaxExtractedPages.
MAX_PDF_PAGES = 5_000


def extract_pdf_pages(data: bytes) -> list[dict[str, object]]:
    """Return ``[{"page": n, "text": ...}]`` for a PDF's bytes.

    Raises ApiError(invalid_pdf) for unparseable/encrypted input and
    ApiError(scanned_pdf_unsupported) when extractable text is near zero.
    """
    if not data:
        raise ApiError(422, "invalid_pdf", "empty file")
    try:
        document = pymupdf.open(stream=data, filetype="pdf")
    except Exception as exc:
        raise ApiError(422, "invalid_pdf", "could not parse file as a PDF") from exc
    with document:
        if document.needs_pass:
            raise ApiError(422, "invalid_pdf", "password-protected PDFs are not supported")
        if not document.is_pdf:
            raise ApiError(422, "invalid_pdf", "file is not a PDF")
        if document.page_count > MAX_PDF_PAGES:
            raise ApiError(413, "too_large", "PDF has too many pages")
        pages: list[dict[str, object]] = []
        non_whitespace_chars = 0
        total_chars = 0
        for index, page in enumerate(document):
            text = page.get_text()
            total_chars += len(text)
            if total_chars > MAX_EXTRACTED_TEXT_CHARS:
                # Abort during extraction instead of accumulating an
                # unbounded text payload; non-retryable too_large.
                raise ApiError(
                    413, "too_large", "PDF text exceeds the extraction limit"
                )
            pages.append({"page": index + 1, "text": text})
            non_whitespace_chars += sum(1 for char in text if not char.isspace())
    if non_whitespace_chars < MIN_EXTRACTABLE_CHARS:
        raise ApiError(
            422,
            "scanned_pdf_unsupported",
            "PDF has almost no extractable text (scanned PDFs are not supported; OCR is post-MVP)",
        )
    return pages


def _extract_main_text(html_text: str) -> tuple[str | None, str | None]:
    """Run trafilatura and best-effort title extraction (sync, CPU-bound)."""
    text = trafilatura.extract(html_text, include_comments=False)
    title: str | None = None
    try:
        metadata = trafilatura.extract_metadata(html_text)
        raw_title = getattr(metadata, "title", None) if metadata is not None else None
        if raw_title and raw_title.strip():
            title = raw_title.strip()
    except Exception:  # noqa: BLE001  # title is best-effort only
        title = None
    return (text.strip() if text and text.strip() else None), title


async def extract_url_text(
    raw_url: str, *, transport: httpx.AsyncBaseTransport | None = None
) -> dict[str, Any]:
    """Fetch a URL under SSRF rules and extract its main article text."""
    fetched = await fetch_public_bytes(raw_url, transport=transport)
    encoding = fetched.encoding or "utf-8"
    try:
        html_text = fetched.body.decode(encoding, errors="replace")
    except (LookupError, UnicodeDecodeError):
        html_text = fetched.body.decode("utf-8", errors="replace")
    text, title = await asyncio.to_thread(_extract_main_text, html_text)
    if text is None:
        raise ApiError(
            422,
            "empty_extraction",
            "no main article text could be extracted from the URL",
        )
    if len(text) > MAX_EXTRACTED_TEXT_CHARS:
        raise ApiError(413, "too_large", "URL text exceeds the extraction limit")
    return {"url": fetched.final_url, "title": title, "text": text}
