# SPDX-License-Identifier: AGPL-3.0-only
"""Legacy-document converter service.

Runs separately from the sidecar because bubblewrap needs unprivileged
user namespaces, which Docker's default seccomp profile blocks. Only
this service gets seccomp=unconfined; it holds no data beyond the
shared secret and converts one document per request inside the
bubblewrap sandbox (see document._extract_with_libreoffice).
"""

import base64
import hmac
import os
import threading

from fastapi import FastAPI, Header, HTTPException
from pydantic import BaseModel

from app.document import (
    CONVERTER_QUEUE_TIMEOUT_SECONDS,
    MAX_DOCUMENT_BYTES,
    _extract_with_libreoffice,
)
from app.errors import ApiError

app = FastAPI(title="pagr-converter")

# One LibreOffice conversion at a time in this service too (the
# sidecar's local-path semaphore does not apply here, and FastAPI runs
# sync endpoints on a threadpool, so without this concurrent requests
# spawned concurrent soffice processes on a 2-vCPU box). The queue wait
# is bounded so the sidecar client timeout still nests outside it.
_CONVERTER_SEMAPHORE = threading.BoundedSemaphore(1)
# Base64 expands 3 bytes to 4 chars; reject oversize payloads before
# decoding them into memory.
_MAX_CONTENT_B64_CHARS = 4 * ((MAX_DOCUMENT_BYTES + 2) // 3)


class ConvertRequest(BaseModel):
    filename: str
    content_b64: str


@app.get("/healthz")
def healthz() -> dict[str, str]:
    return {"status": "ok"}


@app.post("/convert")
def convert(
    request: ConvertRequest,
    x_pagr_sidecar_secret: str = Header(default=""),
) -> dict[str, str]:
    secret = os.environ.get("PAGR_SIDECAR_SECRET", "")
    if not secret or not hmac.compare_digest(x_pagr_sidecar_secret, secret):
        raise HTTPException(status_code=401, detail="unauthorized")
    if len(request.content_b64) > _MAX_CONTENT_B64_CHARS:
        raise HTTPException(status_code=413, detail="too_large")
    try:
        data = base64.b64decode(request.content_b64, validate=True)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail="invalid content") from exc
    if len(data) > MAX_DOCUMENT_BYTES:
        raise HTTPException(status_code=413, detail="too_large")
    if not _CONVERTER_SEMAPHORE.acquire(timeout=CONVERTER_QUEUE_TIMEOUT_SECONDS):
        raise HTTPException(status_code=503, detail="converter_unavailable")
    try:
        text = _extract_with_libreoffice(data, request.filename.rsplit(".",1)[-1].lower())
    except ApiError as exc:
        raise HTTPException(status_code=exc.status_code, detail=exc.code) from exc
    finally:
        _CONVERTER_SEMAPHORE.release()
    return {"text": text}
