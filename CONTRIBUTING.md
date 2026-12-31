# Contributing to Pagr

Thanks for your interest in Pagr. This document describes how to propose
changes. The product direction lives in `docs/SPEC.md` and the phased
execution plan is `docs/MVP_BUILD_PLAN.md`; please align proposals with them
and avoid building anything listed as out of scope there.

## Contributor Licence Agreement (required)

Pagr is licensed under AGPL-3.0-only and the maintainer intends to retain
sole copyright (see `docs/SPEC.md`, "Licensing and ownership").

**A signed Contributor Licence Agreement (CLA) is required before any
outside pull request is merged.** Honest status: the CLA signing
mechanism is not configured yet (tracked in
`docs/LAUNCH_CHECKLIST.md` and `docs/LEGAL_REVIEW.md`), so today
there is nowhere to sign. That should not stop you opening a pull
request — open it, note that your CLA is not on file, and the
maintainer will either point you at the signing step once it exists
or tell you plainly that the merge waits on it. By submitting a
contribution you agree it is licensed under AGPL-3.0-only, subject to the
CLA terms once they are published.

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
tests you ran, and any assumptions you made (the PR template prompts for
all of this). A maintainer reviews and merges after the CLA check above
passes. Maintainer and agent work on the maintainer's own branches follows
the same review discipline but may merge without a PR; the branch-never-main
rule above is for outside contributions.

## Community and security

Participation is covered by `CODE_OF_CONDUCT.md`. Security
vulnerabilities must not be opened as public issues — follow
`SECURITY.md` for private reporting. Provider verification status
(what has actually been tested with real keys, and what has not) is
tracked in `docs/VERIFICATION.md`; please do not claim a provider
works end-to-end unless that file says so.
