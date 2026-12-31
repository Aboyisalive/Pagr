# SPDX-License-Identifier: AGPL-3.0-only
"""Pagr extraction/embedding sidecar (Phase 4A).

Internal-only FastAPI service called by the Go backend (Phase 4B ingestion).
Endpoints:

- ``GET  /healthz``       liveness + embedding-model readiness (no auth)
- ``POST /extract/pdf``   PDF upload -> per-page text (secret auth)
- ``POST /extract/document`` office/text upload -> text (secret auth)
- ``POST /extract/url``   URL -> main article text (secret auth, SSRF-guarded)
- ``POST /extract/youtube`` YouTube URL -> timestamped caption segments
- ``POST /ocr``           scanned PDF/image upload -> OCR pages (secret auth, flag-gated)
- ``POST /embed``         texts -> 384-dim vectors (secret auth)

All non-health endpoints require the ``X-Pagr-Sidecar-Secret`` header to
match ``PAGR_SIDECAR_SECRET`` (constant-time compare). Errors are JSON
``{"error": "<code>", "detail": "..."}`` — see app/errors.py.
"""

import asyncio
import hmac
import logging
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager
from typing import Annotated, Any

from fastapi import Depends, FastAPI, File, Request, UploadFile
from fastapi.responses import JSONResponse
from pydantic import BaseModel

from app import document as document_module
from app import extract as extract_module
from app import ocr as ocr_module
from app import youtube as youtube_module
from app.config import (
    EMBED_DIM,
    MAX_EMBED_TEXT_CHARS,
    MAX_EMBED_TEXTS,
    SECRET_HEADER,
    embed_model_id,
    ocr_enabled,
    preload_enabled,
    sidecar_secret,
)
from app.embed import EmbeddingService
from app.errors import ApiError

logger = logging.getLogger(__name__)


def get_embedder(request: Request) -> EmbeddingService:
    """Return the process-wide embedder, creating it on first use.

    Creating the service does not load the model; loading is triggered by
    the startup preload or lazily by /embed. Tests may inject a service
    with a fake loader via ``app.state.embedder``.
    """
    embedder = getattr(request.app.state, "embedder", None)
    if embedder is None:
        embedder = EmbeddingService(model_id=embed_model_id())
        request.app.state.embedder = embedder
    return embedder


def require_secret(request: Request) -> None:
    """Shared-secret auth for every non-health endpoint.

    Fails closed: when PAGR_SIDECAR_SECRET is unset the endpoint is
    unavailable (503) rather than open.
    """
    expected = sidecar_secret()
    if not expected:
        raise ApiError(
            503,
            "sidecar_secret_not_configured",
            "PAGR_SIDECAR_SECRET is not configured on the sidecar",
        )
    provided = request.headers.get(SECRET_HEADER, "")
    if not hmac.compare_digest(provided, expected):
        raise ApiError(401, "unauthorized", "missing or invalid sidecar secret")


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    embedder = get_embedder_from_app(app)
    preload_task: asyncio.Task[None] | None = None
    if preload_enabled():
        preload_task = asyncio.create_task(embedder.preload())
        app.state.embedder_preload_task = preload_task
    yield
    if preload_task is not None and not preload_task.done():
        preload_task.cancel()


def get_embedder_from_app(app: FastAPI) -> EmbeddingService:
    embedder = getattr(app.state, "embedder", None)
    if embedder is None:
        embedder = EmbeddingService(model_id=embed_model_id())
        app.state.embedder = embedder
    return embedder


app = FastAPI(title="Pagr sidecar", version="0.1.0", lifespan=lifespan)
# Set by tests to an httpx transport for URL/caption fetching (no real
# network in tests); None in production means real connections.
app.state.http_transport = None
app.state.embedder = None


@app.exception_handler(ApiError)
async def api_error_handler(_request: Request, exc: ApiError) -> JSONResponse:
    return JSONResponse(
        status_code=exc.status_code,
        content={"error": exc.code, "detail": exc.detail},
    )


@app.get("/healthz")
def healthz(request: Request) -> dict[str, Any]:
    """Liveness probe plus honest embedding-model readiness.

    Always HTTP 200 while the process is up; readiness is reported via
    ``embedding_state``/``embedding_ready`` (not_started | loading | ready |
    failed) so callers never mistake a still-downloading model for a ready
    one.
    """
    return {"status": "ok", **get_embedder(request).status()}


class EmbedRequest(BaseModel):
    texts: list[str]


@app.post("/embed", dependencies=[Depends(require_secret)])
async def embed(request: Request, body: EmbedRequest) -> dict[str, Any]:
    texts = body.texts
    if len(texts) == 0:
        raise ApiError(422, "empty_batch", "texts must contain at least one item")
    if len(texts) > MAX_EMBED_TEXTS:
        raise ApiError(
            422,
            "batch_too_large",
            f"texts exceeds the maximum batch size of {MAX_EMBED_TEXTS}",
        )
    for text in texts:
        if not text.strip():
            raise ApiError(422, "empty_text", "texts must not contain empty items")
        if len(text) > MAX_EMBED_TEXT_CHARS:
            raise ApiError(
                422,
                "text_too_long",
                f"each text must be at most {MAX_EMBED_TEXT_CHARS} characters",
            )
    embedder = get_embedder(request)
    vectors = await embedder.embed(texts)
    return {
        "embedding_model": embedder.model_id,
        "dim": EMBED_DIM,
        "count": len(vectors),
        "vectors": vectors,
    }


async def _read_upload(file: UploadFile, max_bytes: int, label: str) -> bytes:
    chunks: list[bytes] = []
    total = 0
    while True:
        chunk = await file.read(1024 * 1024)
        if not chunk:
            break
        total += len(chunk)
        if total > max_bytes:
            raise ApiError(413, "too_large", f"{label} exceeds the maximum size of {max_bytes} bytes")
        chunks.append(chunk)
    return b"".join(chunks)


@app.post("/ocr", dependencies=[Depends(require_secret)])
async def ocr(file: Annotated[UploadFile, File()]) -> dict[str, Any]:
    """OCR a scanned PDF or page image (Phase 1A, flag-gated)."""
    if not ocr_enabled():
        raise ApiError(503, "feature_disabled", "OCR is not enabled")
    data = await _read_upload(file, ocr_module.MAX_OCR_BYTES, "OCR file")
    return await asyncio.to_thread(ocr_module.ocr_file, data)


@app.post("/extract/pdf", dependencies=[Depends(require_secret)])
async def extract_pdf(file: Annotated[UploadFile, File()]) -> dict[str, Any]:
    """Extract per-page text from an uploaded PDF."""
    data = await _read_upload(file, extract_module.MAX_PDF_BYTES, "PDF")
    pages = await asyncio.to_thread(extract_module.extract_pdf_pages, data)
    return {"pages": pages, "page_count": len(pages)}


@app.post("/extract/document", dependencies=[Depends(require_secret)])
async def extract_document(file: Annotated[UploadFile, File()]) -> dict[str, Any]:
    """Extract text from a Word/LibreOffice/Markdown/text document."""
    data = await _read_upload(file, document_module.MAX_DOCUMENT_BYTES, "Document")
    return await asyncio.to_thread(
        document_module.extract_document_text, file.filename or "document", data
    )


class UrlRequest(BaseModel):
    url: str


@app.post("/extract/url", dependencies=[Depends(require_secret)])
async def extract_url(request: Request, body: UrlRequest) -> dict[str, Any]:
    """Fetch a URL (SSRF-guarded) and extract its main article text."""
    transport = getattr(request.app.state, "http_transport", None)
    return await extract_module.extract_url_text(body.url, transport=transport)


class YoutubeRequest(BaseModel):
    url: str
    lang: str | None = None


@app.post("/extract/youtube", dependencies=[Depends(require_secret)])
async def extract_youtube(request: Request, body: YoutubeRequest) -> dict[str, Any]:
    """Fetch timestamped YouTube captions (manual preferred, auto fallback)."""
    transport = getattr(request.app.state, "http_transport", None)
    return await youtube_module.fetch_youtube_transcript(
        body.url, preferred_lang=body.lang, transport=transport
    )
