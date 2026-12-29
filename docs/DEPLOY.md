# Deploying Pagr (production)

Single-host Docker Compose + Caddy (automatic HTTPS). Only Caddy
publishes ports (80/443); Postgres, the Go API/worker, and the
Python sidecar stay on the internal network. The web SPA is built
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
curl https://$PAGR_DOMAIN/readyz    # database reachable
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

```sh
git pull
docker compose -f deploy/docker-compose.prod.yml \
  --env-file deploy/.env.prod up -d --build
```

Migrations run automatically via the `migrate` service. Take a
backup first (below).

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

## Operations notes

- Logs: `docker compose -f deploy/docker-compose.prod.yml logs -f api worker caddy`
  (structured JSON; secrets are scrubbed by the API logger).
- Rate limits: auth, chat (30/min), generation (10/min), and
  retrieval (60/min) are limited per client in-process. Running
  multiple API replicas would need a shared limiter — not supported
  yet; run one API + one worker.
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
- Blob storage is the local `blob-data` volume. S3 config keys
  exist in `.env.example` but the S3 driver is not implemented yet.

## What is not verified here

The compose file and Caddyfile are validated locally (config
render + container build where the toolchain allows); a real
public-domain deploy with ACME issuance, real provider keys, and
OAuth end-to-end still needs the operator's domain and accounts.
