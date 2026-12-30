<!-- SPDX-License-Identifier: AGPL-3.0-only -->

<p align="center">
  <img src="assets/logo-crimson.png" alt="PaGR" width="360" />
</p>

# Pagr

**Your source, cited.**

Pagr is an open-source, bring-your-own-AI (BYOAI) study and research
notebook — a NotebookLM-style replacement you can self-host. You add sources
(documents, URLs, pasted text, YouTube transcripts), Pagr extracts and indexes
them, retrieves the relevant passages, and answers questions with streaming,
cited responses anchored to the exact source text.

Two ways to run the AI, and Pagr never pays for model usage either way:

- **On-device** — a small model runs in your browser (WebLLM on WebGPU
  where available; Firefox and other browsers without WebGPU get a
  slower processor fallback, SmolLM2 360M, about a 388 MB one-time
  download). No AI account needed, no cost, simpler answers.
- **Bring your own AI** — sign in with ChatGPT or OpenRouter, paste a Meta
  API key, or point Pagr at your own key / local endpoint (e.g. Ollama).
  Provider credentials are encrypted at rest (AES-256-GCM) and never
  returned to clients.

> **Status: Phases 0–9 merged to `main`; Phase 10 (generation,
> outputs, languages) on `feat/phase-10`.** Notes, highlights,
> source-file download, and queued server-side output generation
> are real backend endpoints (no localStorage mocks), the guest
> entry is removed, and production deployment (Compose + Caddy
> HTTPS, backup/restore) is in `deploy/` and `docs/DEPLOY.md`. Phase 12
> hardening is on `feat/phase-12` (see the Phase 12 status note in
> `docs/MVP_BUILD_PLAN.md`). See
> [Honest gaps](#honest-gaps) for what is not yet verified or wired, and
> `docs/MVP_BUILD_PLAN.md` / `docs/SPEC.md` / `docs/FRONTEND_PLAN.md` for
> the plans.

## Features

- **Notebooks** — create, rename, delete; All / My / Shared / Collections /
  Downloaded views, search, sort, grid/list. (Collections and Downloaded
  are honest empty states until their backends land — see gaps.)
- **Sources** — add documents — PDF, Word (.docx/.docm/.dotx/.dotm/.doc/.dot/.rtf), LibreOffice/OpenDocument (.odt/.ott/.fodt and legacy writer formats), Markdown, plain text, HTML/MHTML, EPUB and XPS — (drag-and-drop, multi-file with per-file status),
  website/YouTube links, or pasted text. Extraction and embeddings run in
  the Python sidecar; ingestion status is tracked per source. No summary is
  generated on add — each source has an on-demand **Generate summary**.
- **Cited chat** — hybrid retrieval (pgvector + full-text, RRF) over
  sub-chunk embeddings with large parent chunks kept for context; answers
  stream over SSE with citation chips that open the source viewer at the
  exact passage. Sources come first and are cross-checked against web
  search (`[Wn]` web citations that link out, conflicts flagged
  explicitly, sources stay primary); if the sources don't cover a
  question, Pagr answers from the web instead of flat-refusing, clearly
  labelled from-the-web. Only the question text is sent to the search
  provider; `PAGR_WEB_CROSS_REFERENCE=false` turns this off for
  sources-only chat.
- **Source viewer + highlights** — PDF.js viewer; select text to
  Highlight, Ask, or Save to note. Highlights anchor by
  quote/prefix/suffix/page with whitespace/hyphen/Unicode-normalized
  matching, and survive reload.
- **Notes** — TipTap editor (headings, lists, quote, code, links;
  keyboard shortcuts) with 1s autosave, a Saved indicator, and an
  offline draft that survives reload and retries on reconnect.
  Save-from-chat keeps the answer's formatting and adds source/web
  citations as footnote links. Notes work with zero sources, and
  search covers title + text.
- **Studio outputs** — generate summaries, study guides, FAQs, and
  briefings as background jobs (queued/running/ready/failed with
  retry) from selected sources, in 11 languages (English, French,
  Spanish, Portuguese, German, Arabic, Hindi, Chinese, Yoruba,
  Igbo, Hausa) with an optional focus; the notebook sets a default
  language and chat can override per question. Versions coexist,
  citations are clickable, outputs copy as Markdown or save to
  notes.
- **Adaptive study** (planned, prominent in the spec) — right-time revision
  scheduling plus content adaptation (difficulty, depth, next steps) tuned
  to weak topics and study patterns, in plain language.
- **Camera + voice capture** (planned, important — build step F10) —
  photograph handwritten/textbook/board pages or dictate/leave a voice
  note to start a note or add a source; OCR/transcript editable before
  saving, original photo/audio kept, citable as a source, offline-first
  queueing, no AI connection needed to capture. The home-screen camera/mic
  buttons are labelled "Soon" until F10.
- **Installable PWA** — mobile-first (360px), dark by default with a light
  theme, bottom tab bar on mobile, three-pane workspace on desktop. The
  service worker precaches the app shell only and never caches API
  responses holding user data.
- **Landing page** — the design language for the whole site: near-black,
  crimson accent, italic-serif highlight words, mono labels, glass
  surfaces, and a particle-tunnel background (landing and auth visual
  only — app pages stay calm and functional).

## Stack

| Layer | Tech |
|---|---|
| Backend | Go (`net/http` + chi, pgx, sqlc, goose), one binary: `serve` / `worker` / `migrate`; River job queue |
| Database | Postgres 16 + pgvector + full-text search |
| Sidecar | Python 3.12, FastAPI — extraction (PyMuPDF, trafilatura, yt-dlp) and local embeddings (fastembed, 384-dim multilingual MiniLM) |
| Frontend | Vite, React, TypeScript (strict), React Router, TanStack Query, Zustand, Tailwind CSS, shadcn/ui-style components, PDF.js, TipTap, react-i18next, `@mlc-ai/web-llm` in a Web Worker, `vite-plugin-pwa` |
| API contract | OpenAPI 3.1 (`api/openapi.yaml`), oapi-codegen (Go) + openapi-typescript/openapi-fetch (TS); mutations send `X-Pagr-CSRF` |
| Storage | Local disk behind a `BlobStore` interface (S3-compatible later) |
| Deploy | Dev: Docker Compose. Prod: `deploy/docker-compose.prod.yml` — Caddy (HTTPS, static web, `/api` proxy), api, worker, sidecar, Postgres; see `docs/DEPLOY.md` |

Brand tokens live in one place in the web app: background `#1A0508`,
crimson `#C8102E`, off-white `#EDEAE6`, accent `#D9D5D2` (dark app surfaces
sit on near-black `#09090b`). No green anywhere. Logo assets (crimson,
icon, mono black/white, PWA icons, favicon) are in `assets/`.

## Quickstart (Docker)

Prerequisites: Docker with the Compose v2 plugin (or Podman with a
Compose-compatible frontend), and `make` for the convenience targets.

```sh
cp .env.example .env   # optional: defaults work without it for local dev
make up                # docker compose up --build
make migrate           # apply goose + River migrations (first run)
# web app:  http://localhost:5173
# API:      http://localhost:8080/healthz
# sidecar:  http://localhost:8000/healthz
make down
```

Services in `docker-compose.yml`: `postgres` (Postgres 16 + pgvector),
`api` (`pagr serve`), `worker` (`pagr worker`, River ingestion jobs),
`sidecar` (extraction/embeddings), and `web` (Vite). Named volumes hold
Postgres data (`postgres-data`) and uploaded blobs (`blob-data`).

First run: open the web app, sign up, create a notebook, then either pick
the on-device model or connect your own AI (OpenRouter key, ChatGPT /
OpenRouter sign-in, Meta key, or Advanced personal key / local endpoint)
before chatting — without a connection the composer stays disabled with a
"Connect a model" prompt.

## Local development (without Docker)

Toolchains: Go 1.26 (see `backend/go.mod`), Python 3.12 for the sidecar,
Node 22 for the web app. You also need a reachable Postgres 16+ with
pgvector.

```sh
# database (example: throwaway podman Postgres)
podman run -d --name pagr-db \
  -e POSTGRES_PASSWORD=pagr -e POSTGRES_DB=pagr \
  -p 127.0.0.1:5432:5432 docker.io/pgvector/pgvector:pg16

# backend: migrate, then serve (+ worker in a second terminal)
cd backend
export PAGR_DATABASE_URL='postgres://postgres:pagr@127.0.0.1:5432/pagr?sslmode=disable'
go run ./cmd/pagr migrate
go run ./cmd/pagr serve     # API on :8080
go run ./cmd/pagr worker    # ingestion jobs

# sidecar (see sidecar/README.md for endpoints and env vars)
cd sidecar && python3 -m venv .venv && . .venv/bin/activate
pip install -e '.[dev]'
PAGR_SIDECAR_SECRET=dev-secret uvicorn app.main:app --port 8000

# web (proxies /api to the backend)
cd web && npm ci && npm run dev   # http://localhost:5173
```

`pagr serve` does not run migrations: `/healthz` always answers
`{"status":"ok"}`, and `/readyz` returns 200 only when the database
answers and any configured sidecar/blob store probes pass (unconfigured
sidecar/blob report `not_configured` without failing readiness — see
`docs/DEPLOY.md`); until then it returns 503 with per-dependency
`checks` (so: migrate first, then serve). Migrations live in
`backend/internal/migrations` (0001–0012) plus River's own.

### Tests

```sh
make test              # backend go test ./..., sidecar pytest, web vitest
make lint              # golangci-lint, ruff, eslint + typecheck
make test-integration  # Postgres+pgvector integration tests
```

`make test-integration` uses testcontainers by default (CI runs it in a
dedicated job). Without a Docker-reachable runtime, pass an explicit DSN
instead — the database name must contain `test`, as the test resets schema
`public`:

```sh
podman run -d --name pagr-pg-test \
  -e POSTGRES_USER=pagr -e POSTGRES_PASSWORD=pagr -e POSTGRES_DB=pagr_test \
  -p 55432:5432 pgvector/pgvector:pg16
PAGR_TEST_DATABASE_URL='postgres://pagr:pagr@127.0.0.1:55432/pagr_test?sslmode=disable' \
  make test-integration
```

Generated code is committed and CI drift-checks it: after changing
`api/openapi.yaml` or the sqlc queries, run `make gen sqlc` and commit the
output.

## Repository layout

```
api/        OpenAPI 3.1 contract (api/openapi.yaml)
assets/     Logo, icon, PWA icons, favicon
backend/    Go API server and workers (cmd/pagr: serve | worker | migrate)
sidecar/    Python extraction/embeddings sidecar (FastAPI)
web/        React + TypeScript frontend (Vite PWA)
docs/       SPEC.md, MVP_BUILD_PLAN.md, FRONTEND_PLAN.md, AI_INTEGRATION_PLAN.md
```

## Configuration

Copy `.env.example` to `.env` and fill in secrets locally — `.env` is
gitignored and must never be committed. All variables are listed in
`docs/MVP_BUILD_PLAN.md` section 11. In `PAGR_ENV=prod`,
`PAGR_DATABASE_URL`, `PAGR_MASTER_KEY`, and `PAGR_SIDECAR_SECRET` are
required; config fails fast on invalid values and never logs secrets.
Generate secrets with `openssl rand -base64 32` (`PAGR_MASTER_KEY`) and
`openssl rand -hex 32` (`PAGR_SIDECAR_SECRET`).

## Honest gaps

Built and tested is not the same as proven end-to-end. Current known gaps:

- **Generation not live-tested with a real provider key** — the
  Phase 10 job pipeline, prompts, schema validation, and languages
  are verified with a mock provider (4 kinds x 2 languages) and a
  fake-key live job that failed honestly; a real key producing a
  ready output in each language is still owed.
- **Streaming chat not live-tested with a real provider key** — unit and
  component tested, persisted cited rendering verified live; a real
  OpenRouter/ChatGPT/Meta round-trip is still owed. The OpenRouter
  connection test hits the public `/models` endpoint, so it passes with a
  fake key; it should test an authenticated endpoint.
- **Unverified on real hardware/accounts:** on-device model
  download/generation on a phone, ChatGPT/OpenRouter OAuth round-trip,
  Meta key flow, local endpoint against a real Ollama, installed-PWA
  behaviour on a physical phone. Retrieval relevance threshold
  (`PAGR_RETRIEVAL_MIN_SCORE`) still needs tuning against real embeddings.
- **Collections, Downloaded, camera, and mic** are labelled "Soon" /
  empty states — camera + voice capture is planned as F10 (see Features);
  Downloaded waits on public notebooks, which don't exist yet.
- **Web cross-reference search is best-effort** — the default provider
  is DuckDuckGo's no-key HTML endpoint, so markup changes or anti-bot
  responses can make the web check unavailable (answers then degrade
  honestly: sources-only, or general/unverified). Only the question
  text is sent to DuckDuckGo. The on-device model path does not
  web-check yet. Save-to-note (Phase 8) carries source and web citations as footnote links.
- Full `docker compose up` has not been verified on every dev machine
  (some run podman without a compose provider and smoke-test services
  individually). The production Caddy image builds and its config
  validates, but a public-domain deploy with real ACME issuance still
  needs the operator's domain.

## Roadmap

Phases 0–9 are merged; Phase 10 (generation, outputs, languages) is
on `feat/phase-10`. Next: Phase 11 (launch choice + AI connection
UI), real-provider and on-device verification, alpha/beta launch,
and `v0.1.0` — then post-MVP, starting with camera + voice capture. The full phased plan is in `docs/MVP_BUILD_PLAN.md`;
frontend build steps F1–F10 are in `docs/FRONTEND_PLAN.md`.

## Licence

AGPL-3.0-only. See `LICENSE`. Every source file carries an
`SPDX-License-Identifier: AGPL-3.0-only` header where the file format allows
comments; `scripts/check-spdx.sh` enforces this in CI.

## Contributing

See `CONTRIBUTING.md`. In short: work on a feature branch, use Conventional
Commits, run the tests, and note that a CLA is required before outside
pull requests can be merged.
