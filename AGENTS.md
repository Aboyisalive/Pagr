# AGENTS.md — Pagr

## Project summary

Pagr is an open-source, BYOAI AI study/research notebook (a NotebookLM replacement).
Users upload sources, Pagr extracts and indexes them, retrieves relevant passages,
and answers questions with streaming, cited responses anchored to the source text.

Licence: AGPL-3.0-only.

## Stack

- **Backend:** Go (`net/http` + `chi`, `pgx`, `sqlc`, `goose`)
- **Database:** Postgres + `pgvector`
- **Extraction sidecar:** Python
- **Frontend:** React + TypeScript (Vite, TanStack Query, Zustand, Tailwind, shadcn/ui)

## Repo layout

- `/backend` — Go API server and background workers
- `/web` — React/TypeScript frontend
- `/sidecar` — Python extraction sidecar
- `/api` — OpenAPI specification and related API definitions

## Milestone order

1. Repo, licence, Docker, OpenAPI, schema, auth
2. Ingest + embed + retrieve
3. Cited streaming chat
4. UI
5. Highlighting / select-and-ask / save-to-note
6. BYOAI keys
7. Generation / multi-language

## Rules

- Work on feature branches only; never commit directly to `main`.
- Keep changes small and scoped to the task at hand.
- Run the relevant tests before committing.
- Never commit secrets. `.env` files and local data volumes are gitignored.
- Provider API keys are encrypted at rest and are never returned to clients.
- Citations must anchor to exact passages, storing page/offset metadata per chunk.
