# Pagr

Pagr is an open-source, bring-your-own-AI (BYOAI) study and research notebook —
a NotebookLM-style replacement. You upload sources (PDFs, URLs, pasted text,
YouTube transcripts), Pagr extracts and indexes them, retrieves the relevant
passages, and answers questions with streaming, cited responses anchored to
the exact source text. Your own model provider credentials are used for every
AI call: Pagr never pays for model usage, and provider keys are encrypted at
rest and never returned to clients.

> **Status: Phase 1 foundation.** The database schema (goose migrations +
> sqlc), env config, `httpapi` skeleton (middleware, RFC 7807 errors,
> `/healthz` + DB-backed `/readyz`), a draft OpenAPI contract for auth and
> notebooks with generated 501 stub handlers, a local-disk `BlobStore`, and
> the `events.Log` helper exist. Application features (auth, notebooks,
> ingestion, chat, UI) arrive in later phases. See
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
`pgvector`), `api` (`pagr serve`), `worker` (`pagr worker`, stubbed until
Phase 4), `sidecar` (Python/FastAPI extraction service), and `web` (Vite dev
server). Named volumes hold Postgres data (`postgres-data`) and uploaded
blobs (`blob-data`, mounted at `/data/blobs`).

## Local development (without Docker)

Toolchains: Go 1.26 (see `backend/go.mod`), Python 3.12 for the sidecar
(`sidecar/Dockerfile` and CI pin 3.12), Node 22 for the web app.

```sh
# backend
cd backend && go mod tidy && go test ./... && go run ./cmd/pagr serve

# sidecar (see sidecar/README.md for endpoints, env vars, and test notes)
cd sidecar && python3 -m venv .venv && . .venv/bin/activate
pip install -e '.[dev]' && pytest
PAGR_SIDECAR_SECRET=dev-secret uvicorn app.main:app --host 127.0.0.1 --port 8000

# web
cd web && npm install && npm run dev
```

`backend/go.sum` and `web/package-lock.json` are committed: run
`go mod download` / `npm ci` for a reproducible install. CI drift-checks
generated code (`make gen sqlc` followed by `git diff --exit-code`).

### Database migrations

`pagr migrate` applies the goose migrations in
`backend/internal/migrations` (0001–0006, every table in build plan
section 4) and then River's own migrations via River's migrator:

```sh
# against a compose Postgres:
make migrate   # docker compose run --rm api migrate

# or directly, with any reachable Postgres+pgvector:
cd backend && PAGR_DATABASE_URL=postgres://pagr:pagr@localhost:5432/pagr?sslmode=disable \
  go run ./cmd/pagr migrate
```

IDs use `gen_random_uuid()` (pgcrypto). The Postgres 16 pgvector image has
no native `uuidv7()` (that arrived in Postgres 18), so this is the fallback
build plan section 4 prescribes.

`pagr serve` does not run migrations: it serves `/healthz` regardless and
`/readyz` returns 503 problem details until the database answers a ping
(so: migrate first, then serve).

### Integration tests

`make test-integration` runs the Postgres+pgvector integration test
(migrations up/down from scratch, insert+read for every table, vector and
full-text chunk search). It uses testcontainers by default (CI runs it in a
dedicated job). Without a Docker-reachable runtime it skips with
instructions; for a podman-run Postgres pass an explicit DSN instead
(the database name must contain `test` — the test resets schema `public`):

```sh
podman run -d --name pagr-pg-test \
  -e POSTGRES_USER=pagr -e POSTGRES_PASSWORD=pagr -e POSTGRES_DB=pagr_test \
  -p 55432:5432 pgvector/pgvector:pg16
PAGR_TEST_DATABASE_URL=postgres://pagr:pagr@localhost:55432/pagr_test?sslmode=disable \
  make test-integration
```

### Phase 1 notes for contributors

- **Config fails fast.** `internal/config` parses every
  `docs/MVP_BUILD_PLAN.md` section 11 variable, validates URLs, enums,
  numeric ranges, and the base64 32-byte `PAGR_MASTER_KEY`. In
  `PAGR_ENV=prod`, `PAGR_DATABASE_URL`, `PAGR_MASTER_KEY`, and
  `PAGR_SIDECAR_SECRET` are required. `Config.String()` is safe to log:
  secrets and the database password are redacted.
- **API stubs return 501.** `api/openapi.yaml` drafts auth + notebooks
  (plus `/healthz`/`/readyz`); `internal/httpapi/api.gen.go` is generated
  with oapi-codegen's chi server (`make gen`) and
  `internal/httpapi/stubs.go` implements the interface with 501 problem
  details until Phase 2. Regenerate with `make gen sqlc` and commit the
  output — CI fails on drift.
- **`pagr worker` is still a stub** (River workers land in Phase 4), but
  it now validates config and exits cleanly.
- Blob storage sits behind `internal/blobstore.BlobStore` (local-disk
  implementation with path-traversal-safe keys); an S3-compatible
  implementation comes later.
- `events.Log(ctx, querier, userID, notebookID, type, payload)` appends to
  the append-only `events` table; pass an invalid `pgtype.UUID` for
  notebook-less events and `nil` payload for `{}`.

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
`docs/MVP_BUILD_PLAN.md` section 11. Generate secrets with
`openssl rand -base64 32` (`PAGR_MASTER_KEY`) and `openssl rand -hex 32`
(`PAGR_SIDECAR_SECRET`).

## Licence

AGPL-3.0-only. See `LICENSE`. Every source file carries an
`SPDX-License-Identifier: AGPL-3.0-only` header where the file format allows
comments; `scripts/check-spdx.sh` enforces this in CI.

## Contributing

See `CONTRIBUTING.md`. In short: work on a feature branch, use Conventional
Commits, run the tests, and note that a CLA is required before outside
pull requests can be merged.
