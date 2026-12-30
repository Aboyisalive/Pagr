# SPDX-License-Identifier: AGPL-3.0-only
# Pagr developer targets. Host targets (sqlc, test, lint, fmt) assume the
# Go, Python, and Node toolchains are installed locally; `up`/`down`/
# `migrate` go through Docker Compose.

.DEFAULT_GOAL := help

.PHONY: help up down migrate sqlc gen test test-integration lint fmt audit

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-10s %s\n", $$1, $$2}'

up: ## Start the full stack (postgres, api, worker, sidecar, web)
	docker compose up --build

down: ## Stop the stack
	docker compose down

migrate: ## Run database migrations via the api image (goose + River)
	docker compose run --rm api migrate

sqlc: ## Regenerate sqlc code (Phase 1 queries/schema)
	cd backend && go tool sqlc generate

gen: ## Regenerate API code from api/openapi.yaml (Go server + TS types)
	mkdir -p web/src/lib/api
	cd backend && go tool oapi-codegen -package httpapi -generate chi-server,types -o internal/httpapi/api.gen.go ../api/openapi.yaml
	cd web && npx openapi-typescript ../api/openapi.yaml -o src/lib/api/schema.d.ts

test-integration: ## Run the Postgres+pgvector integration test (testcontainers, or PAGR_TEST_DATABASE_URL)
	cd backend && go test ./internal/db/ ./internal/httpapi/ ./internal/retrieval/ -run 'TestIntegration' -count=1 -v -timeout 10m

test: ## Run backend, sidecar, and web tests
	cd backend && go test ./...
	cd sidecar && python3 -m pytest
	cd web && npm test

lint: ## Lint backend (golangci-lint), sidecar (ruff), web (eslint + types)
	cd backend && golangci-lint run
	cd sidecar && (test -x .venv/bin/ruff && .venv/bin/ruff check app tests || ruff check app tests)
	cd web && npm run lint && npm run typecheck

# pip-audit exception: CVE-2026-137940 in pillow 13.0.0, transitive via
# fastembed; no fixed release as of 2026-12-30 (13.0.0 is latest). Remove
# the ignore as soon as a fixed pillow ships. Do not ignore anything else.
audit: ## Run dependency vulnerability scanners (govulncheck, pip-audit, npm audit)
	cd backend && go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
	cd sidecar && python3 -m pip_audit --ignore-vuln CVE-2026-137940
	cd web && npm audit --audit-level=high

fmt: ## Format backend (gofmt), sidecar (ruff format), web (prettier)
	cd backend && gofmt -w cmd internal
	cd sidecar && (test -x .venv/bin/ruff && .venv/bin/ruff format app tests || ruff format app tests)
	cd web && npm run format
