# Pagr

Pagr is an open-source, bring-your-own-AI (BYOAI) study and research notebook —
a NotebookLM-style replacement. You upload sources (PDFs, URLs, pasted text,
YouTube transcripts), Pagr extracts and indexes them, retrieves the relevant
passages, and answers questions with streaming, cited responses anchored to
the exact source text. Your own model provider credentials are used for every
AI call: Pagr never pays for model usage, and provider keys are encrypted at
rest and never returned to clients.

> **Status: Phase 0 scaffold.** The repository layout, tooling, Docker/CI
> wiring, and `/healthz` endpoints exist; application features (auth,
> notebooks, ingestion, chat, UI) arrive in later phases. See
> `docs/MVP_BUILD_PLAN.md` for the phased plan and `docs/SPEC.md` for the
> product specification.

## Quickstart (Docker)

Prerequisites: Docker with the Compose v2 plugin (or Podman with a
Compose-compatible frontend), and `make` for the convenience targets.

```sh
cp .env.example .env   # optional: defaults work without it for local dev
make up                # docker compose up --build
curl http://localhost:8080/healthz   # {"status":"ok"}
curl http://localhost:8000/healthz   # sidecar: {"status":"ok"}
# web dev server: http://localhost:5173
make down
```

Services in `docker-compose.yml`: `postgres` (Postgres 16 image with
`pgvector`), `api` (`pagr serve`), `worker` (`pagr worker`, stubbed in
Phase 0), `sidecar` (Python/FastAPI extraction service), and `web` (Vite dev
server). Named volumes hold Postgres data (`postgres-data`) and uploaded
blobs (`blob-data`, mounted at `/data/blobs`).

## Local development (without Docker)

Toolchains: Go 1.26 (see `backend/go.mod`), Python 3.12 for the sidecar
(`sidecar/Dockerfile` and CI pin 3.12), Node 22 for the web app.

```sh
# backend
cd backend && go mod tidy && go test ./... && go run ./cmd/pagr serve

# sidecar
cd sidecar && python3 -m venv .venv && . .venv/bin/activate
pip install -e '.[dev]' && pytest

# web
cd web && npm install && npm run dev
```

### Phase 0 notes for contributors

- **No `backend/go.sum` or `web/package-lock.json` is committed yet.** This
  machine had no Go/Node toolchain when the scaffold was written, so
  `go mod tidy` and `npm install` must run once on a machine that has them
  (CI runs `go mod tidy` / `npm install` in the runner). Commit the resulting
  `go.sum` / `package-lock.json` with the first Phase 1 change; until then
  do not enable a `git diff --exit-code` drift check on tidied files.
- `backend/tools.go` (build tag `tools`) pins the Phase 1+ Go dependencies
  and code generators (`sqlc`, `oapi-codegen` via `tool` directives in
  `go.mod`) so `go mod tidy` retains them before the code that uses them
  lands.
- The backend `Dockerfile` runs `go mod tidy` inside the build for the same
  reason. Once `go.sum` is committed, switch it to `go mod download` with a
  cache mount.
- `pagr worker` and `pagr migrate` are stubs that log a TODO and exit;
  real River workers and goose migrations land in Phase 1.

## Repository layout

```
api/        OpenAPI 3.1 contract (api/openapi.yaml)
backend/    Go API server and workers (cmd/pagr: serve | worker | migrate)
sidecar/    Python extraction/embeddings sidecar (FastAPI)
web/        React + TypeScript frontend (Vite)
docs/       Product spec and MVP build plan
```

## Configuration

Copy `.env.example` to `.env` and fill in secrets locally — `.env` is
gitignored and must never be committed. The variables are listed in
`docs/MVP_BUILD_PLAN.md` section 11.

## Licence

AGPL-3.0-only. See `LICENSE`. Every source file carries an
`SPDX-License-Identifier: AGPL-3.0-only` header where the file format allows
comments; `scripts/check-spdx.sh` enforces this in CI.

## Contributing

See `CONTRIBUTING.md`. In short: work on a feature branch, use Conventional
Commits, run the tests, and note that a CLA is required before outside
pull requests can be merged.
