# SPDX-License-Identifier: AGPL-3.0-only
"""Environment configuration for the sidecar.

Values are read from ``os.environ`` on each call (not frozen at import) so
tests can monkeypatch the environment. The Go backend is the only intended
caller; the sidecar binds an internal network only.
"""

import os
import re

SECRET_HEADER = "X-Pagr-Sidecar-Secret"
SECRET_ENV = "PAGR_SIDECAR_SECRET"

# Chosen embedding model: fastembed-supported, 384-dimensional, multilingual
# (~50 languages), symmetric (no query/passage prefixes needed, unlike E5
# models), ~0.22 GB on disk, Apache-2.0. Recorded verbatim in every /embed
# response and in /healthz so the embedding_model columns in Postgres always
# name the exact model that produced a vector.
DEFAULT_EMBED_MODEL = "sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2"
EMBED_DIM = 384

# /embed batch limits. The Go ingestion worker embeds in batches and loops;
# these caps keep a single request bounded in CPU/memory.
MAX_EMBED_TEXTS = 64
MAX_EMBED_TEXT_CHARS = 100_000

# Extracted-text cap shared by every extraction path (PDF, document,
# URL, YouTube). Mirrors MaxExtractedRunes in the Go ingestion worker,
# which re-checks it as a backstop. Exceeding it is a non-retryable
# too_large: the same source exceeds it on every attempt, and at the
# cap embedding alone is ~13k child chunks through the serialised
# ONNX session.
MAX_EXTRACTED_TEXT_CHARS = 5_000_000


def sidecar_secret() -> str:
    """The shared secret from the environment (empty when unset)."""
    return os.environ.get(SECRET_ENV, "")


def embed_model_id() -> str:
    """Configured embedding model id, falling back to the default."""
    return os.environ.get("PAGR_SIDECAR_EMBED_MODEL", "").strip() or DEFAULT_EMBED_MODEL


def embed_cache_dir() -> str | None:
    """Persistent fastembed cache dir, if configured."""
    return (
        os.environ.get("PAGR_SIDECAR_EMBED_CACHE_DIR", "").strip()
        or os.environ.get("FASTEMBED_CACHE_PATH", "").strip()
        or None
    )


def ocr_enabled() -> bool:
    """Whether Phase 1A OCR is enabled (``PAGR_FEATURE_OCR_ENABLED``).

    Defaults to off everywhere, including production compose: scanned
    PDFs keep the visible rejection until real-photo validation says
    otherwise (see docs/OCR.md).
    """
    value = os.environ.get("PAGR_FEATURE_OCR_ENABLED", "").strip().lower()
    return value in ("1", "true", "yes", "on")


def ocr_lang() -> str:
    """Configured tesseract language(s), falling back to ``eng``.

    The value is passed to the tesseract argv, so it is validated
    against the language-code charset (letters, ``_``, ``+``, ``-`` for
    combined languages such as ``eng+fra``) and anything else falls
    back to ``eng`` rather than reaching the subprocess.
    """
    value = os.environ.get("PAGR_OCR_LANG", "").strip()
    if value and re.fullmatch(r"[A-Za-z_+\-]+", value):
        return value
    return "eng"


def preload_enabled() -> bool:
    """Whether to start loading the embedding model at app startup.

    Defaults to on (the model downloads/loads in the background while
    /healthz already answers). Tests set PAGR_SIDECAR_EMBED_PRELOAD=0.
    """
    value = os.environ.get("PAGR_SIDECAR_EMBED_PRELOAD", "1").strip().lower()
    return value not in ("0", "false", "no", "off")
