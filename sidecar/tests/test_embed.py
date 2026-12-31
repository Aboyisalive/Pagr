# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /embed and the secret-auth dependency.

The real model is never downloaded here: a fake loader is injected. The
single real-model test is marked slow and skips unless PAGR_TEST_REAL_EMBED=1
is set explicitly (it downloads ~0.22 GB on first run).
"""

import os

import pytest
from fastapi.testclient import TestClient

from app.config import EMBED_DIM, MAX_EMBED_TEXTS
from app.embed import EmbeddingService
from app.errors import ApiError
from tests.conftest import AUTH_HEADERS, FAKE_MODEL_ID


def test_embed_requires_secret(client: TestClient, fake_embedder) -> None:
    response = client.post("/embed", json={"texts": ["hello"]})
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"

    response = client.post(
        "/embed",
        json={"texts": ["hello"]},
        headers={"X-Pagr-Sidecar-Secret": "wrong-secret"},
    )
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"


def test_embed_secret_not_configured(client: TestClient, fake_embedder, monkeypatch) -> None:
    monkeypatch.setenv("PAGR_SIDECAR_SECRET", "")
    response = client.post("/embed", json={"texts": ["hello"]}, headers=AUTH_HEADERS)
    assert response.status_code == 503
    assert response.json()["error"] == "sidecar_secret_not_configured"


def test_embed_with_fake_model(client: TestClient, fake_embedder) -> None:
    response = client.post(
        "/embed", json={"texts": ["hello world", "bonjour le monde"]}, headers=AUTH_HEADERS
    )
    assert response.status_code == 200
    body = response.json()
    assert body["embedding_model"] == FAKE_MODEL_ID
    assert body["dim"] == EMBED_DIM
    assert body["count"] == 2
    assert len(body["vectors"]) == 2
    assert all(len(vector) == EMBED_DIM for vector in body["vectors"])
    assert all(isinstance(x, float) for vector in body["vectors"] for x in vector)


def test_embed_batch_cap(client: TestClient, fake_embedder) -> None:
    response = client.post(
        "/embed",
        json={"texts": ["x"] * (MAX_EMBED_TEXTS + 1)},
        headers=AUTH_HEADERS,
    )
    assert response.status_code == 422
    assert response.json()["error"] == "batch_too_large"


def test_embed_empty_inputs(client: TestClient, fake_embedder) -> None:
    response = client.post("/embed", json={"texts": []}, headers=AUTH_HEADERS)
    assert response.status_code == 422
    assert response.json()["error"] == "empty_batch"

    response = client.post("/embed", json={"texts": ["hello", "  "]}, headers=AUTH_HEADERS)
    assert response.status_code == 422
    assert response.json()["error"] == "empty_text"


def test_healthz_reflects_loaded_fake_model(client: TestClient, fake_embedder) -> None:
    client.post("/embed", json={"texts": ["hi"]}, headers=AUTH_HEADERS)
    body = client.get("/healthz").json()
    assert body["embedding_model"] == FAKE_MODEL_ID
    assert body["embedding_state"] == "ready"
    assert body["embedding_ready"] is True


def test_model_load_failure_is_reported_and_retried() -> None:
    attempts = {"count": 0}

    def flaky_loader(_model_id, _cache_dir):
        attempts["count"] += 1
        if attempts["count"] == 1:
            raise RuntimeError("network unavailable (fake)")
        from tests.conftest import FakeEmbedModel

        return FakeEmbedModel()

    service = EmbeddingService(model_id="flaky", loader=flaky_loader)
    assert service.status()["embedding_state"] == "not_started"

    with pytest.raises(ApiError) as excinfo:
        service.embed_sync(["hello"])
    assert excinfo.value.code == "model_not_ready"
    assert service.status()["embedding_state"] == "failed"
    assert service.status()["embedding_ready"] is False

    vectors = service.embed_sync(["hello"])
    assert len(vectors[0]) == EMBED_DIM
    assert service.status()["embedding_state"] == "ready"
    assert attempts["count"] == 2


@pytest.mark.slow
@pytest.mark.skipif(
    os.environ.get("PAGR_TEST_REAL_EMBED") != "1",
    reason="real-model test downloads ~0.22 GB; set PAGR_TEST_REAL_EMBED=1 to run",
)
def test_embed_real_model() -> None:
    service = EmbeddingService()
    vectors = service.embed_sync(["hello world", "bonjour le monde"])
    assert service.model_id == "sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2"
    assert len(vectors) == 2
    assert all(len(vector) == EMBED_DIM for vector in vectors)


def test_embed_calls_are_serialised_on_the_shared_session() -> None:
    """Concurrent embed_sync calls must never run inference in parallel."""
    import threading
    import time

    state = {"active": 0, "max_active": 0}
    guard = threading.Lock()

    class SlowModel:
        def embed(self, texts):
            with guard:
                state["active"] += 1
                state["max_active"] = max(state["max_active"], state["active"])
            try:
                time.sleep(0.05)
                for _ in texts:
                    yield [0.1] * EMBED_DIM
            finally:
                with guard:
                    state["active"] -= 1

    service = EmbeddingService(model_id="serial", loader=lambda _m, _c: SlowModel())
    threads = [
        threading.Thread(target=service.embed_sync, args=(["hello"],))
        for _ in range(4)
    ]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join()
    assert state["max_active"] == 1
