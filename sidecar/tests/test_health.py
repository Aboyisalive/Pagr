# SPDX-License-Identifier: AGPL-3.0-only

from fastapi.testclient import TestClient

from app.config import DEFAULT_EMBED_MODEL


def test_healthz(client: TestClient) -> None:
    response = client.get("/healthz")

    assert response.status_code == 200
    body = response.json()
    assert body["status"] == "ok"
    assert body["embedding_model"] == DEFAULT_EMBED_MODEL
    # Preload is disabled in tests, so the real model has not been touched:
    # readiness must be reported honestly, not optimistically.
    assert body["embedding_ready"] is False
    assert body["embedding_state"] == "not_started"


def test_healthz_needs_no_secret(client: TestClient) -> None:
    assert client.get("/healthz").status_code == 200
