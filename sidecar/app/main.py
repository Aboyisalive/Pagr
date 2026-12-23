# SPDX-License-Identifier: AGPL-3.0-only
"""Pagr extraction sidecar.

Phase 0 skeleton: only GET /healthz exists. Extraction (/extract/*) and
embedding (/embed) endpoints land in Phase 4 (see docs/MVP_BUILD_PLAN.md).
"""

from fastapi import FastAPI

app = FastAPI(title="Pagr sidecar", version="0.1.0")


@app.get("/healthz")
def healthz() -> dict[str, str]:
    """Liveness probe."""
    return {"status": "ok"}
