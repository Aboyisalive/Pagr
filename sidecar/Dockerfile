# SPDX-License-Identifier: AGPL-3.0-only
FROM python:3.15-slim

ENV PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    FASTEMBED_CACHE_PATH=/cache/fastembed \
    PAGR_SIDECAR_EMBED_CACHE_DIR=/cache/fastembed

WORKDIR /app
# LibreOffice Writer (headless) converts legacy binary writer formats
# (.doc/.wpd/.pages/...) inside a bubblewrap sandbox; see app/document.py.
# Tesseract OCRs scanned PDFs/page images in-process (Phase 1A, eng
# language data by default; see app/ocr.py and docs/OCR.md).
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bubblewrap fonts-liberation libreoffice-writer-nogui tesseract-ocr \
    && rm -rf /var/lib/apt/lists/*
COPY pyproject.toml ./
# Dependencies first (stub package) so app-only changes do not
# reinstall every wheel on each deploy.
RUN mkdir app && touch app/__init__.py \
    && PIP_DEFAULT_TIMEOUT=120 pip install --no-cache-dir . \
    && rm -rf app
COPY app ./app
RUN pip install --no-cache-dir --no-deps . \
    && useradd --create-home appuser \
    && mkdir -p /cache/fastembed \
    && chown -R appuser:appuser /cache

USER appuser
EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
