# Contributing to Pagr

Thanks for your interest in Pagr. This document describes how to propose
changes. The product direction lives in `docs/SPEC.md` and the phased
execution plan is `docs/MVP_BUILD_PLAN.md`; please align proposals with them
and avoid building anything listed as out of scope there.

## Contributor Licence Agreement (required)

Pagr is licensed under AGPL-3.0-only and the maintainer intends to retain
sole copyright (see `docs/SPEC.md`, "Licensing and ownership").

**A signed Contributor Licence Agreement (CLA) is required before any
outside pull request is merged.** The CLA signing mechanism will be linked
from this section by the maintainer; until your CLA is on file, a maintainer
cannot merge your contribution even if the code is approved. By submitting a
contribution you agree it is licensed under AGPL-3.0-only, subject to the
CLA terms.

## Development workflow

- Work on a feature branch (never commit directly to `main`), e.g.
  `feat/phase-1-schema`, `fix/healthz-content-type`.
- Keep changes small and scoped to one task; every commit should be coherent
  and pass the relevant tests.
- Use Conventional Commits: `feat:`, `fix:`, `chore:`, `test:`, `docs:`
  (optionally with a scope, e.g. `feat(sidecar): ...`).
- Run the tests before committing: `make test`, `make lint`, `make fmt`
  (see the Makefile). CI runs the same checks.
- Add the header `SPDX-License-Identifier: AGPL-3.0-only` to every source
  file you create or substantially rewrite, where the file format allows
  comments (JSON files cannot carry comments and are exempt;
  `scripts/check-spdx.sh` lists the checked types).
- Never commit secrets or `.env` files. Provider API keys must remain
  encrypted at rest and must never be returned to clients or written to logs.
- Citations must anchor to exact passages: store page/offset metadata per
  chunk when working on ingestion/retrieval.

## Setting up

See the "Quickstart" and "Local development" sections of `README.md`.
`make up` starts the full stack with Docker; `cp .env.example .env` gives
you local configuration defaults.

## Pull requests

Open PRs against `main` from your feature branch, describe the change, the
tests you ran, and any assumptions you made. A maintainer reviews and merges
after the CLA check above passes. There is no CLA bot configured yet — if
you are unsure whether yours is on file, ask in the PR.
