# SPDX-License-Identifier: AGPL-3.0-only
"""Shared test fixtures.

Tests must never hit the real network or download the embedding model:
the secret and preload-off env vars are set here (before app modules are
imported by test modules), and embedding tests inject a fake model.
"""

import os

os.environ.setdefault("PAGR_SIDECAR_SECRET", "test-secret")
os.environ.setdefault("PAGR_SIDECAR_EMBED_PRELOAD", "0")

from collections.abc import Iterator

import pytest
from fastapi.testclient import TestClient

import app.main as main_module
from app.embed import EmbeddingService

SECRET = "test-secret"
AUTH_HEADERS = {"X-Pagr-Sidecar-Secret": SECRET}
FAKE_MODEL_ID = "fake-test-embedding-model"


class FakeEmbedModel:
    """Deterministic stand-in for a fastembed model: 384-dim vectors."""

    def embed(self, texts: list[str]):
        for text in texts:
            base = (len(text) % 97) / 97.0
            yield [base] * 384


@pytest.fixture()
def client() -> Iterator[TestClient]:
    with TestClient(main_module.app) as test_client:
        yield test_client


@pytest.fixture()
def fake_embedder() -> Iterator[EmbeddingService]:
    service = EmbeddingService(
        model_id=FAKE_MODEL_ID,
        loader=lambda _model_id, _cache_dir: FakeEmbedModel(),
    )
    main_module.app.state.embedder = service
    try:
        yield service
    finally:
        # Force a fresh real service (not_started) for the next test.
        main_module.app.state.embedder = None
