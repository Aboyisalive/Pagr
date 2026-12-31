# Pagr sidecar

Internal Python/FastAPI service for source extraction and embeddings
(Phase 4A). The Go backend is its only intended caller: bind it to an
internal network only, never expose it directly to users.

Endpoints:

| Endpoint | Auth | Input | Output |
|---|---|---|---|
| `GET /healthz` | none | — | `{"status": "ok", "embedding_model": ..., "embedding_state": ..., "embedding_ready": bool}` |
| `POST /extract/pdf` | secret | multipart file `file` (≤ 25 MiB) | `{"pages": [{"page": 1, "text": ...}], "page_count": N}` |
| `POST /extract/document` | secret | multipart file `file` (≤ 25 MiB) | `{"pages": [{"page": 1, "text": ...}], "page_count": 1}` |
| `POST /extract/url` | secret | `{"url": "https://..."}` | `{"url": final_url, "title": str\|null, "text": main_article_text}` |
| `POST /extract/youtube` | secret | `{"url": "...", "lang": "es"?}` | `{"video_id", "title", "url", "language", "caption_type": "manual"\|"automatic", "segments": [{"start", "end", "text"}], "full_text"}` |
| `POST /embed` | secret | `{"texts": ["...", ...]}` (1–64 texts) | `{"embedding_model": ..., "dim": 384, "count": N, "vectors": [[...], ...]}` |
| `POST /ocr` | secret | multipart file `file` (scanned PDF or image, ≤ 25 MiB, ≤ 100 pages) | `{"engine": "tesseract", "language": "eng", "pages": [{"page": 1, "text": ..., "confidence": 0–100\|null, "words": [{"text", "confidence", "bbox": [x, y, w, h]}]}], "page_count": N, "mean_confidence": ...}` |

## Errors

All errors are JSON `{"error": "<code>", "detail": "<message>"}` with a
stable machine-readable `code` the Go ingestion worker can branch on:

| Code | HTTP | Meaning |
|---|---|---|
| `unauthorized` | 401 | missing/wrong sidecar secret |
| `sidecar_secret_not_configured` | 503 | `PAGR_SIDECAR_SECRET` unset on the sidecar (fails closed) |
| `invalid_pdf` | 422 | unparseable or password-protected PDF |
| `invalid_document` | 422 | unparseable or password-protected document |
| `unsupported_document` | 422 | document extension/format not supported |
| `scanned_pdf_unsupported` | 422 | PDF has almost no extractable text (< 100 non-whitespace chars total); the Go worker reroutes it to `/ocr` when `PAGR_FEATURE_OCR_ENABLED` is on, else the source fails visibly |
| `feature_disabled` | 503 | `/ocr` called while `PAGR_FEATURE_OCR_ENABLED` is off |
| `invalid_image` | 422 | `/ocr` input is neither a parseable PDF nor a parseable image |
| `ocr_no_text` | 422 | OCR read almost no text (< 10 non-whitespace chars); blank/illegible scan |
| `ocr_unavailable` / `ocr_busy` / `ocr_timeout` | 503 / 503 / 504 | tesseract missing/failed, another OCR job running, per-page or total OCR budget exceeded (all retryable) |
| `too_large` | 413 | upload, extracted text, or fetched URL body over its cap |
| `converter_unavailable` | 503 | LibreOffice/bubblewrap missing for a legacy document |
| `invalid_url` | 422 | non-http(s) scheme, credentials in URL, missing host, bad port |
| `ssrf_blocked` | 403 | URL host resolves to a non-public IP (see below) |
| `dns_failed` | 502 | URL host could not be resolved |
| `fetch_failed` | 502 | upstream fetch failed / non-200 status |
| `fetch_timeout` | 504 | total 15s fetch budget exceeded |
| `too_many_redirects` | 502 | more than 3 redirects |
| `empty_extraction` | 422 | no readable text found in the source |
| `invalid_youtube_url` | 422 | not a youtube.com/youtu.be URL |
| `no_captions` | 422 | video has no caption tracks |
| `youtube_fetch_failed` | 502 | yt-dlp could not fetch the video |
| `batch_too_large` / `empty_batch` / `empty_text` / `text_too_long` | 422 | invalid `/embed` batch (max 64 texts, max 100k chars each) |
| `model_not_ready` | 503 | embedding model failed to load; next request retries |
| `embedding_failed` / `model_dim_mismatch` | 502 / 500 | embedding produced no/wrong-dimension vectors |

Schema-validation errors from bad JSON bodies use FastAPI's default 422
shape; application errors above always use the `{error, detail}` shape.

## Authentication

Every endpoint except `/healthz` requires the `X-Pagr-Sidecar-Secret`
header to equal `PAGR_SIDECAR_SECRET` (compared in constant time). If the
secret is unset on the sidecar, protected endpoints return 503 rather
than running open. `/healthz` stays unauthenticated for liveness probes.

## Embedding model

Exact model id recorded in every `/embed` response (and `/healthz`):

```
sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2
```

Why this one: it is in fastembed's supported-model list, produces
384-dimensional vectors (matching the `vector(384)` columns), covers
~50 languages, needs no query/passage prefixes (unlike E5-style models,
which are not in fastembed's list and would not fit this symmetric
`/embed` API), is ~0.22 GB on disk, and is Apache-2.0. Known limitation:
upstream it truncates inputs at 128 tokens, so ingestion chunk sizes
(Phase 4B) trade off against that; changing the model later means
re-embedding every chunk and updating the stored `embedding_model`.

The model loads once per process: in the background at startup
(`PAGR_SIDECAR_EMBED_PRELOAD=1`, the default) or lazily on the first
`/embed` call. `/healthz` reports the true state —
`embedding_state`: `not_started | loading | ready | failed` — and
`embedding_ready`; it answers HTTP 200 while the process is alive even
while the model is still downloading. A failed load is retried on the
next `/embed` request. The first load downloads ~0.22 GB into the
cache dir (`PAGR_SIDECAR_EMBED_CACHE_DIR` or `FASTEMBED_CACHE_PATH`;
the Compose service mounts the `sidecar-cache` volume at
`/cache/fastembed`).

## Document extraction

`POST /extract/document` accepts Word (`.docx/.docm/.dotx/.dotm/.doc/.dot/.docb/.rtf`),
LibreOffice/OpenDocument (`.odt/.ott/.fodt/.sxw/.stw/.uot` and legacy
writer formats such as `.wps/.wpd/.pages`), Markdown, plain text,
HTML/MHTML, XML, EPUB and XPS. Modern container/text formats are parsed
with the Python standard library only — macros, embedded objects,
external XML entities and linked resources are never executed or
fetched, and archive/XML/text expansion is capped (zip-bomb and XXE
defences). Legacy binary formats are converted by headless LibreOffice
Writer inside a bubblewrap sandbox: no network, cleared environment
(no sidecar secret), read-only runtime, private temp directory,
very-high macro security, CPU/file-size limits and a 90s timeout. The
sidecar image therefore installs `libreoffice-writer-nogui`,
`bubblewrap` and Liberation fonts.

## URL fetching (SSRF)

`POST /extract/url` (and caption downloads) fetch with a 15s total
timeout and a 10 MB body cap, following at most 3 redirects. Every hop,
including after redirects, is re-validated: http(s) only, no URL
credentials, and the hostname is DNS-resolved first with **every**
resulting address required to be a global/public IP — loopback,
private, link-local (including 169.254.169.254), CGNAT, multicast,
reserved and unspecified ranges are rejected, including IPv4-mapped /
6to4 / Teredo IPv6 forms. The connection is then pinned to a validated
IP (original hostname preserved via the `Host` header and TLS SNI) so
the answer cannot change between validation and connect. Main-text
extraction is trafilatura.

## YouTube

Captions are fetched with yt-dlp (`download=False` metadata, then the
caption track itself). Preference order: caller's `lang` if given, then
manual captions (English, then any language), then automatic captions
(same order). VTT/SRT/JSON3 tracks are parsed into
`{start, end, text}` segments (seconds), with consecutively duplicated
rolling cues collapsed. No tracks → `no_captions`.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `PAGR_SIDECAR_SECRET` | *(unset → protected endpoints 503)* | shared secret, must match the Go backend's |
| `PAGR_SIDECAR_EMBED_MODEL` | `sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2` | override embedding model id |
| `PAGR_SIDECAR_EMBED_PRELOAD` | `1` | `0` disables startup preload (tests, light dev) |
| `PAGR_SIDECAR_EMBED_CACHE_DIR` | `FASTEMBED_CACHE_PATH` or fastembed default | persistent model cache |
| `PAGR_FEATURE_OCR_ENABLED` | `false` | enables `POST /ocr` (Phase 1A; must match the Go worker's flag, see `docs/OCR.md`) |
| `PAGR_OCR_LANG` | `eng` | tesseract language(s), e.g. `eng+fra` (image ships `eng` data) |

## Running locally

Requires Python 3.12 (see `.python-version`).

```sh
cd sidecar
python3 -m venv .venv && . .venv/bin/activate
pip install -e '.[dev]'

PAGR_SIDECAR_SECRET=dev-secret \
  uvicorn app.main:app --host 127.0.0.1 --port 8000

# in another terminal:
curl http://127.0.0.1:8000/healthz
curl -X POST http://127.0.0.1:8000/embed \
  -H 'Content-Type: application/json' \
  -H 'X-Pagr-Sidecar-Secret: dev-secret' \
  -d '{"texts": ["hello world"]}'
```

The first `/embed` (or startup preload) downloads the embedding model
(~0.22 GB); watch `embedding_state` in `/healthz` until it is `ready`.

Or with Docker Compose from the repo root (`make up`): the `sidecar`
service listens on port 8000 with the model cache on the
`sidecar-cache` volume. Set `PAGR_SIDECAR_SECRET` in `.env` (same value
the API/worker use) — with the default empty value the protected
endpoints intentionally refuse requests.

## Tests

```sh
pip install -e '.[dev]'
pytest
```

Tests never touch the real network or download the model: DNS and HTTP
are faked (fake resolver + `httpx.MockTransport`), yt-dlp is replaced
with canned metadata, and embeddings use a deterministic fake model.
The one real-model test is marked `slow` and skips with a reason unless
you opt in (it downloads ~0.22 GB):

```sh
PAGR_TEST_REAL_EMBED=1 pytest -m slow
```
