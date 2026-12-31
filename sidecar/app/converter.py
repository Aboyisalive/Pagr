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

from fastapi import FastAPI, Header, HTTPException
from pydantic import BaseModel

from app.document import _extract_with_libreoffice
from app.errors import ApiError

app = FastAPI(title="pagr-converter")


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
    try:
        data = base64.b64decode(request.content_b64, validate=True)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail="invalid content") from exc
    try:
        text = _extract_with_libreoffice(data, request.filename.rsplit(".",1)[-1].lower())
    except ApiError as exc:
        raise HTTPException(status_code=exc.status_code, detail=exc.code) from exc
    return {"text": text}
