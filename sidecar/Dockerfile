# SPDX-License-Identifier: AGPL-3.0-only
FROM python:3.12-slim

ENV PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    FASTEMBED_CACHE_PATH=/cache/fastembed \
    PAGR_SIDECAR_EMBED_CACHE_DIR=/cache/fastembed

WORKDIR /app
COPY pyproject.toml ./
COPY app ./app
RUN pip install --no-cache-dir . \
    && useradd --create-home appuser \
    && mkdir -p /cache/fastembed \
    && chown -R appuser:appuser /cache

USER appuser
EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
