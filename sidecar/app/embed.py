# SPDX-License-Identifier: AGPL-3.0-only
"""Embedding service: loads the fastembed model once, embeds in batches.

The model is loaded at most once per process. Loading happens in a worker
thread (the first load downloads ~0.22 GB), either as a background preload
at startup or lazily on the first /embed call. State is always observable
via :meth:`EmbeddingService.status` so /healthz can report readiness
honestly instead of claiming the model is ready before it is.
"""

import asyncio
import logging
import threading
from collections.abc import Callable, Iterable
from typing import Any

from app.config import EMBED_DIM, embed_cache_dir, embed_model_id
from app.errors import ApiError

logger = logging.getLogger(__name__)

# Loader signature: (model_id, cache_dir) -> object with .embed(texts).
ModelLoader = Callable[[str, str | None], Any]

NOT_STARTED = "not_started"
LOADING = "loading"
READY = "ready"
FAILED = "failed"


def _default_loader(model_id: str, cache_dir: str | None) -> Any:
    """Load the real fastembed model (downloads on first use)."""
    from fastembed import TextEmbedding

    kwargs: dict[str, Any] = {}
    if cache_dir:
        kwargs["cache_dir"] = cache_dir
    return TextEmbedding(model_name=model_id, **kwargs)


class EmbeddingService:
    """Owns the embedding model and its load state."""

    def __init__(
        self,
        model_id: str | None = None,
        cache_dir: str | None = None,
        *,
        loader: ModelLoader | None = None,
    ) -> None:
        self.model_id = model_id or embed_model_id()
        self.cache_dir = cache_dir if cache_dir is not None else embed_cache_dir()
        self._loader = loader or _default_loader
        self._model: Any = None
        self._state = NOT_STARTED
        self._lock = threading.Lock()
        # Serialises inference on the shared ONNX session. fastembed /
        # onnxruntime session use from multiple threads is not a
        # documented-safe pattern, and on the 2-vCPU production box
        # parallel batches only contend anyway: one batch at a time,
        # using both cores inside the session, is faster and safe.
        # Separate from _lock so status/preload never block behind a
        # long batch. Trade-off: a retrieval query embed queues behind
        # an in-flight ingest batch (bounded, 64 texts).
        self._embed_lock = threading.Lock()

    # -- state ---------------------------------------------------------

    @property
    def state(self) -> str:
        with self._lock:
            return self._state

    def status(self) -> dict[str, Any]:
        state = self.state
        return {
            "embedding_model": self.model_id,
            "embedding_state": state,
            "embedding_ready": state == READY,
        }

    # -- loading -------------------------------------------------------

    def _ensure_loaded(self) -> Any:
        """Return the loaded model, loading it (once) if needed.

        A failed load leaves the service in the FAILED state but the next
        call retries, so a transient download error does not wedge the
        process until restart.
        """
        # Hold the lock across the load: releasing it first let a
        # preload racing the first embed start parallel loads of a
        # ~650 MiB model.
        with self._lock:
            if self._state == READY and self._model is not None:
                return self._model
            self._state = LOADING
            try:
                model = self._loader(self.model_id, self.cache_dir)
            except Exception as exc:  # download/network/model errors: retryable later
                self._state = FAILED
                logger.warning(
                    "embedding model load failed (%s: %s); will retry on next request",
                    type(exc).__name__,
                    exc,
                )
                raise ApiError(
                    503,
                    "model_not_ready",
                    "embedding model is not available; try again later",
                ) from exc
            self._model = model
            self._state = READY
        logger.info("embedding model loaded: %s", self.model_id)
        return model

    async def preload(self) -> None:
        """Start loading in the background; failures are recorded, not raised."""
        try:
            await asyncio.to_thread(self._ensure_loaded)
        except Exception:  # ApiError already recorded the FAILED state
            logger.debug("embedding preload finished in failed state", exc_info=True)

    # -- embedding -----------------------------------------------------

    def embed_sync(self, texts: list[str]) -> list[list[float]]:
        model = self._ensure_loaded()
        try:
            # Hold the lock while consuming the generator: inference
            # happens lazily during iteration, not at the embed() call.
            with self._embed_lock:
                raw: Iterable[Any] = model.embed(texts)
                vectors = [[float(value) for value in vector] for vector in raw]
        except ApiError:
            raise
        except Exception as exc:
            logger.warning("embedding failed (%s: %s)", type(exc).__name__, exc)
            raise ApiError(
                502,
                "embedding_failed",
                "embedding model failed to embed the input",
            ) from exc
        if len(vectors) != len(texts) or any(len(v) != EMBED_DIM for v in vectors):
            raise ApiError(
                500,
                "model_dim_mismatch",
                f"embedding model {self.model_id} did not return {EMBED_DIM}-dim vectors",
            )
        return vectors

    async def embed(self, texts: list[str]) -> list[list[float]]:
        """Embed texts without blocking the event loop."""
        return await asyncio.to_thread(self.embed_sync, texts)
