#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Auto-deploy: poll origin/main; when it moves, fast-forward and
# rebuild the prod stack. Run by pagr-auto-deploy.timer (systemd
# user units in deploy/systemd/). Commits to main deploy straight
# to the boxd VM — no manual step. Untracked deploy/.env.prod
# (secrets) is never touched.
set -euo pipefail

cd "$(dirname "$0")/.."

exec 9>/tmp/pagr-auto-deploy.lock
flock -n 9 || { echo "auto-deploy already running"; exit 0; }

git fetch --quiet origin main
local_head=$(git rev-parse HEAD)
remote_head=$(git rev-parse origin/main)
if [ "$local_head" = "$remote_head" ]; then
  exit 0
fi

echo "$(date -Is) deploying $local_head -> $remote_head"
git merge --ff-only origin/main

compose=(docker compose -f deploy/docker-compose.prod.yml)
if [ -f deploy/docker-compose.boxd.yml ]; then
  compose+=(-f deploy/docker-compose.boxd.yml)
fi
"${compose[@]}" --env-file deploy/.env.prod up -d --build

health_url="${PAGR_HEALTH_URL:-http://127.0.0.1:8000/healthz}"
for _ in $(seq 1 30); do
  if curl -fsS "$health_url" >/dev/null; then
    echo "$(date -Is) deployed $remote_head, health ok"
    exit 0
  fi
  sleep 5
done
echo "$(date -Is) deployed $remote_head but health check failed: $health_url" >&2
exit 1
