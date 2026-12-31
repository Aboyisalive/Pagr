# Deploying Pagr (production)

## Current production (alpha)

Live at https://pagr.boxd.sh since 2026-12-30 on one boxd machine
(2 vCPU / 8 GiB, auto-suspend/hibernate off), everything including
the frontend on that host. `main` auto-deploys once CI is green for
that exact commit (timer on the VM polls every 2 minutes:
`deploy/auto-deploy.sh` verifies the GitHub check runs, then
fast-forwards, rebuilds the prod Compose stack with
`deploy/docker-compose.boxd.yml`, and health-checks). A commit with
failing or unfinished CI does not deploy.
Production secrets exist only in `~/Pagr/deploy/.env.prod` on that
VM (chmod 600, never printed); a secure off-VM backup of the master
key is still outstanding — losing it makes stored provider keys
undecryptable. boxd terminates HTTPS for the alpha hostname and its
bot-protection is off so the public app/API/PWA work normally.
OpenRouter sign-in is verified in production; ChatGPT sign-in stays
Coming soon pending OpenAI approval.

## Self-hosting (alternative)

Single-host Docker Compose + Caddy (automatic HTTPS). Only Caddy
publishes ports (80/443); Postgres, the Go API/worker, and the
Python sidecar and the isolated legacy-document converter stay on the internal network. The web SPA is built
into the Caddy image and served same-origin, with `/api` proxied to
the API (SSE chat streaming passes through unbuffered).

## Prerequisites

- A Linux host with Docker + Compose v2 (or Podman with
  `COMPOSE="podman compose"` for the backup scripts).
- A domain whose DNS A/AAAA records point at the host, ports 80 and
  443 reachable (Caddy needs them for ACME certificates).
- Enough disk for Postgres, uploaded source files (blobs), and the
  sidecar embedding-model cache.

## First deploy

```sh
git clone https://github.com/Aboyisalive/Pagr.git
cd Pagr
cp deploy/.env.prod.example deploy/.env.prod
# Fill in deploy/.env.prod:
#   PAGR_DOMAIN        your hostname
#   POSTGRES_PASSWORD  openssl rand -hex 24
#   PAGR_MASTER_KEY    openssl rand -base64 32
#   PAGR_SIDECAR_SECRET openssl rand -hex 32
docker compose -f deploy/docker-compose.prod.yml \
  --env-file deploy/.env.prod up -d --build
```

The `migrate` service runs goose + River migrations before the API
and worker start. Check:

```sh
curl https://$PAGR_DOMAIN/healthz   # {"status":"ok"}
curl https://$PAGR_DOMAIN/readyz    # {"status":"ok","checks":{"database":"ok","sidecar":"ok","blobs":"ok"}}
```

Then open `https://$PAGR_DOMAIN`, sign up, and connect a model
(BYOAI: OpenRouter / Meta / your own API key, or on-device).
Provider keys are encrypted at rest with `PAGR_MASTER_KEY` and are
never returned to the browser.

**Keep `PAGR_MASTER_KEY` backed up separately.** Losing it means
stored provider keys cannot be decrypted (users reconnect); it is
deliberately not part of the data backup.

## Local smoke test (no domain)

Set `PAGR_DOMAIN=localhost` in `deploy/.env.prod` and bring the
stack up the same way. Caddy serves HTTPS with its internal CA, so
browsers warn about the certificate; everything else (cookies,
CSRF origin checks, SSE) behaves as in production.

## Upgrades

Hosted alpha: merging to `main` deploys automatically once CI
passes for the merge commit (the VM polls every 2 minutes and waits
for the `All CI checks` aggregate check; see `deploy/auto-deploy.sh`).
The manual path below is for self-hosting, recovery, or pinned
deploys — back up first.

```sh
git pull
docker compose -f deploy/docker-compose.prod.yml \
  --env-file deploy/.env.prod up -d --build
```

Migrations run automatically via the `migrate` service. Take a
backup first (below).

## CI-gated deploy and rollback (hosted alpha)

`deploy/auto-deploy.sh` is the deploy gate, because the VM polls
`main` rather than GitHub pushing to it:

- The target commit must have a completed, successful
  `All CI checks` check run (the aggregate job in
  `.github/workflows/ci.yml`, which needs every other CI job) and no
  failed or cancelled check runs, verified against the GitHub API.
  Pending CI waits for the next 2-minute poll; failed CI never
  deploys; an unreachable API fails closed (nothing deploys).
- Every healthy deploy records `<sha> <date>` in
  `deploy/.deployed-commit` on the VM. A deploy that never becomes
  healthy is not retried in a loop.
- One-command rollback, on the VM:

  ```sh
  deploy/rollback.sh --status          # HEAD, pin, last healthy commit
  deploy/rollback.sh <known-good-sha>  # pin production to that commit
  deploy/rollback.sh --unpin           # resume tracking main (CI-gated)
  ```

  The pin (`deploy/.deploy-pin`) stops the timer redeploying `main`
  over the rollback. Rollback moves code only; migrations are
  forward-only and must stay backward compatible with the previous
  release.
- Emergency override, only if GitHub's API is down and the commit is
  known-good: `PAGR_DEPLOY_SKIP_CI_CHECK=1 deploy/auto-deploy.sh`.

Branch protection on `main` (a GitHub setting, not in this repo):
require a pull request and require the `All CI checks` status check
before merging. With `gh` authenticated as a repo admin:

```sh
gh api -X PUT repos/Aboyisalive/Pagr/branches/main/protection \
  -H 'Accept: application/vnd.github+json' \
  -f 'required_status_checks[strict]=true' \
  -f 'required_status_checks[contexts][]=All CI checks' \
  -F 'enforce_admins=false' \
  -F 'required_pull_request_reviews[required_approving_review_count]=0' \
  -F 'restrictions=null'
```

(One required check, the aggregate, so renaming a CI job cannot
silently un-gate `main`. `enforce_admins=false` keeps an emergency
admin merge possible; the deploy gate still applies either way.)

## Backup and restore

```sh
deploy/backup.sh                 # -> backups/<timestamp>/
PAGR_RESTORE_CONFIRM=yes deploy/restore.sh backups/<timestamp>
```

A backup is a Postgres custom-format dump plus a tar of the blob
volume (uploaded files + extracted text), with SHA-256 sums.
Restore stops the app services, replaces database and blobs, and
starts everything again. Copy backups off the host; schedule
`deploy/backup.sh` from cron/systemd-timer if you want regular
backups. Test a restore on a scratch host before you need it.

### Restore test (throwaway databases only)

`scripts/restore-test.sh` exercises the same dump format on
throwaway databases: it seeds a marker row, `pg_dump`s the source,
restores into a second database, and verifies the marker row and
the `vector` extension survive. It cleans up after itself (target
database, marker, container/dump file) on both pass and fail, and
**refuses to run against any database whose name does not contain
`test`, `restore` or `tmp`** — never point it at a dev or prod
database (`pagr`, `pagr_prod`, `postgres`, ... are all refused).

Throwaway container (podman preferred, docker fallback; no host
Postgres client tools needed — commands run inside the container):

```sh
scripts/restore-test.sh
# overrides if needed:
PAGR_CONTAINER_RUNTIME=podman \
PAGR_RESTORE_TEST_IMAGE=docker.io/pgvector/pgvector:pg16 \
scripts/restore-test.sh
```

Existing throwaway server (needs `psql`, `pg_dump`, `pg_restore`
on PATH):

```sh
podman run -d --name pagr-restore-pg \
  -e POSTGRES_USER=pagr -e POSTGRES_PASSWORD=pagr_test_pw \
  -e POSTGRES_DB=pagr_test \
  -p 127.0.0.1:55432:5432 docker.io/pgvector/pgvector:pg16
PAGR_TEST_DATABASE_URL='postgres://pagr:pagr_test_pw@127.0.0.1:55432/pagr_test?sslmode=disable' \
  scripts/restore-test.sh
podman rm -f pagr-restore-pg
```

Note the source database in the URL example is `pagr_test` (name
contains `test`), and the script creates the restore target as a
second database on the same server, then drops it. The script
does not test blob-file restore — that path is the tar in
`deploy/restore.sh`, exercised only by a real restore.

## External managed Postgres (Supabase)

Optional: set `PAGR_DATABASE_URL` in `deploy/.env.prod` (commented
example in `deploy/.env.prod.example`) and migrate/api/worker use
that database instead of the bundled local Postgres. Unset or empty
reverts to the local `postgres` service built from
`POSTGRES_USER`/`POSTGRES_PASSWORD`/`POSTGRES_DB`.

- **Session pooler, not transaction/direct.** Use the Supabase
  *session* pooler with `sslmode=require`: Pagr's pgx pools use
  prepared statements and migrations expect session affinity, which
  the transaction pooler does not guarantee. Keep `pool_max_conns`
  small (start at 5 per process — api, worker and migrate each open
  their own pool).
- **Extensions.** Migration 0001 runs
  `CREATE EXTENSION IF NOT EXISTS` for `vector`, `citext` and
  `pgcrypto`; make sure your Supabase project/role allows enabling
  them (enable them in the dashboard/SQL editor first if your
  project requires that), or `migrate` fails before the app starts.
- **Local Postgres stays as rollback.** The local `postgres` service
  keeps running either way (so `POSTGRES_PASSWORD` is still
  required), but the two databases do not sync: switching back is a
  dump/restore exercise, not an instant revert to current data.
- **Master key stays off the database.** `PAGR_MASTER_KEY` is never
  stored in Postgres; keep its backup in Bitwarden (off-host), not
  only in `deploy/.env.prod`. Losing it makes stored provider keys
  undecryptable (see First deploy).
- **Backups are still your job.** Supabase Free has no automatic
  backups. Note `deploy/backup.sh` dumps the *local* postgres
  container plus the blob volume — with an external database it does
  **not** dump Supabase data, so schedule your own manual `pg_dump`
  of the Supabase URL (custom format, copied off-host) and test a
  restore of it. The blob-tar half still applies unchanged.
- **Blobs can move to Supabase Storage (optional).** Moving the
  database does not move uploaded files. By default blobs stay on
  the local `blob-data` volume (`PAGR_BLOB_DRIVER=local`); set
  `PAGR_BLOB_DRIVER=supabase` with `PAGR_SUPABASE_URL`
  (`https://<ref>.supabase.co`), `PAGR_SUPABASE_SERVICE_KEY`, and
  `PAGR_SUPABASE_BUCKET` (default `pagr-blobs`, private) to store
  them in Supabase Storage behind the same `BlobStore` interface
  and the same server-generated keys. The service key is a
  server-only secret: keep it only in `deploy/.env.prod` and in
  Bitwarden (off-host), never in the client, the database, or
  Supabase itself. The bucket must stay private — `migrate-blobs`
  refuses a public bucket. Downloads stay API-proxied (auth plus
  attachment/nosniff headers); there are no signed URLs, so the
  bucket is never exposed to browsers. Cutover, keeping
  `PAGR_BLOB_DRIVER=local` until the copy is verified:

  ```sh
  # 1. Set PAGR_SUPABASE_URL + PAGR_SUPABASE_SERVICE_KEY (+bucket) in
  #    deploy/.env.prod, keep PAGR_BLOB_DRIVER=local, restart:
  docker compose -f deploy/docker-compose.prod.yml \
    --env-file deploy/.env.prod up -d
  # 2. Copy (idempotent, sha256-verified; the first real run creates
  #    the private bucket):
  docker compose -f deploy/docker-compose.prod.yml \
    --env-file deploy/.env.prod exec api pagr migrate-blobs --dry-run
  docker compose -f deploy/docker-compose.prod.yml \
    --env-file deploy/.env.prod exec api pagr migrate-blobs
  # 3. Flip PAGR_BLOB_DRIVER=supabase in deploy/.env.prod, restart
  #    api/worker, then smoke-test upload/download/delete:
  docker compose -f deploy/docker-compose.prod.yml \
    --env-file deploy/.env.prod up -d api worker
  ```

  (On boxd add `-f deploy/docker-compose.boxd.yml` to each command.)
  Keep the local volume untouched as rollback for one release:
  flipping `PAGR_BLOB_DRIVER` back to `local` restores it (blobs
  written while on Supabase would not be on the local volume, so
  roll back promptly). When the driver is `supabase`, the `/readyz`
  blobs check pings the bucket.
- **Back up a Supabase bucket yourself.** `deploy/backup.sh`'s blob
  tar only covers the local volume. With the Supabase driver, copy
  bucket objects off-Supabase periodically (Free plan: 1 GB
  storage, no automatic backups) and test restoring them. Keep
  `PAGR_MASTER_KEY` and the service key in Bitwarden, never in
  Supabase.

## Operations notes

- Logs: `docker compose -f deploy/docker-compose.prod.yml logs -f api worker caddy`
  (structured JSON; secrets are scrubbed by the API logger).
  Container logs rotate (`json-file`, 10 MiB × 3 files per service
  in both compose files), and the prod stack caps each service's
  memory/CPU (`mem_limit`/`cpus` sized for a 2 vCPU / 8 GiB host;
  see the comment in `deploy/docker-compose.prod.yml`).
- Readiness (`/readyz`): 200 only when every configured dependency
  answers, each within 2s — Postgres (required; unconfigured means
  not-ready), the sidecar, and the blob store. Unconfigured
  sidecar/blob store report `not_configured` and do not fail
  readiness. The JSON body is `{"status":..., "checks":{...}}`
  with per-dependency `ok`/`failed`/`not_configured`; underlying
  errors are logged, never returned. `/healthz` is liveness only
  and always answers `{"status":"ok"}`.
- Rate limits (per client, in-process, fixed 1-minute window):
  auth per IP/email (own limiter), chat 30/min, generation
  10/min, retrieval 60/min, source ingestion 20/min. Exceeding a
  limit returns 429 problem details with `Retry-After`. Running
  multiple API replicas would need a shared limiter — not supported
  yet; run one API + one worker. Expect the limiter to be the
  first ceiling you hit in any load test (see
  `docs/PERFORMANCE.md`). The client IP these limits key on is the
  peer IP unless that peer is a trusted proxy
  (`PAGR_TRUSTED_PROXIES`: comma-separated CIDRs/bare IPs, empty =
  trust nobody): a trusted peer's `X-Forwarded-For` is walked
  right-to-left past trusted hops to the first untrusted entry.
  The prod compose default trusts the private ranges because the
  API is reachable only via Caddy on the internal network;
  override it in `deploy/.env.prod` if your proxy chain differs.
- Timeouts: requests default to 30s; the chat streaming route and
  output-generation enqueue get 10 minutes (a long model answer is
  not killed at the default deadline, and a client disconnect
  still cancels immediately). River job attempts are bounded too:
  ingestion 15 min (extract 210s / embed 180s nested budgets,
  25 MB per file, 5M extracted-char cap), source summarise 3 min,
  output generation 5 min, 3 attempts with backoff. The sidecar web-search check in
  chat times out after 8s and degrades instead of hanging.
- Web cross-reference (`PAGR_WEB_CROSS_REFERENCE`, default on):
  grounded chat answers are cross-checked against DuckDuckGo web
  search and questions the sources don't cover are answered from the
  web, clearly labelled with `[Wn]` citations. Only the question
  text leaves the server for search — never source content, notebook
  instructions, or chat history. It needs outbound HTTPS to
  `html.duckduckgo.com`; if search is unreachable or returns
  nothing, answers degrade honestly (sources-only, or
  general/unverified) instead of failing. Set
  `PAGR_WEB_CROSS_REFERENCE=false` in `deploy/.env.prod` for
  sources-only chat (below-threshold questions then get the
  deterministic "sources don't cover this" refusal). The no-key
  DuckDuckGo HTML endpoint is best-effort: markup changes or
  anti-bot responses can make the web check unavailable until the
  parser is updated.
- Sign in with ChatGPT (`PAGR_CHATGPT_SIWC_ENABLED`) stays off
  until OpenAI approves the hosted deployment. OpenRouter sign-in
  works with the callback URL derived from `PAGR_DOMAIN`.
- Terms/Privacy pages ship at `/terms` and `/privacy`; review the
  copy for your jurisdiction before public launch.
- Blob storage is the local `blob-data` volume by default
  (`PAGR_BLOB_DRIVER=local`), or Supabase Storage with
  `PAGR_BLOB_DRIVER=supabase` (private `pagr-blobs` bucket; see
  External managed Postgres above). S3 config keys exist but the
  S3 driver is config-only and not implemented. Downloads are
  always proxied through the authenticated API — no signed URLs.

## What is not verified here

The hosted alpha deploy and OpenRouter OAuth end-to-end are verified
in production. Still outstanding: hosted ChatGPT sign-in (pending
OpenAI approval), a scratch-host restore from a real backup, a
secure off-VM master-key backup, scheduled backups on the alpha VM,
a custom domain with real ACME issuance, and Terms/Privacy operator
review before public launch.
