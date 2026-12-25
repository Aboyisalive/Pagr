# SPDX-License-Identifier: AGPL-3.0-only
"""Source text extraction: PDF (here) and URL (below in this module).

PDF extraction uses PyMuPDF and preserves the exact per-page text so the Go
ingestion worker can chunk with page/offset metadata that anchors back to
the source. A PDF whose total non-whitespace text is near zero is almost
certainly scanned images; OCR is post-MVP, so it is rejected with
``scanned_pdf_unsupported`` instead of silently producing no chunks.
"""

import pymupdf

from app.errors import ApiError

# Mirrors the Go-side default upload cap (PAGR_MAX_PDF_MB=25). The sidecar
# enforces it again so a direct caller cannot exhaust memory here.
MAX_PDF_BYTES = 25 * 1024 * 1024

# Minimum total non-whitespace characters for a PDF to count as text-based.
MIN_EXTRACTABLE_CHARS = 100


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
        pages: list[dict[str, object]] = []
        non_whitespace_chars = 0
        for index, page in enumerate(document):
            text = page.get_text()
            pages.append({"page": index + 1, "text": text})
            non_whitespace_chars += sum(1 for char in text if not char.isspace())
    if non_whitespace_chars < MIN_EXTRACTABLE_CHARS:
        raise ApiError(
            422,
            "scanned_pdf_unsupported",
            "PDF has almost no extractable text (scanned PDFs are not supported; OCR is post-MVP)",
        )
    return pages
