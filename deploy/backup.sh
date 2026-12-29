#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Back up Pagr production data: Postgres dump + blob files.
# Usage: deploy/backup.sh [output-dir]   (default ./backups/<timestamp>)
# Requires the prod stack running (see docs/DEPLOY.md). The master
# key is NOT in the backup: store PAGR_MASTER_KEY separately, or
# restored provider keys will not decrypt.
set -euo pipefail
cd "$(dirname "$0")/.."
COMPOSE=${COMPOSE:-"docker compose"}
ENV_FILE=${ENV_FILE:-deploy/.env.prod}
OUT=${1:-"backups/$(date -u +%Y%m%dT%H%M%SZ)"}
mkdir -p "$OUT"
# shellcheck disable=SC2086
$COMPOSE -f deploy/docker-compose.prod.yml --env-file "$ENV_FILE" \
  exec -T postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' \
  > "$OUT/postgres.dump"
# shellcheck disable=SC2086
$COMPOSE -f deploy/docker-compose.prod.yml --env-file "$ENV_FILE" \
  exec -T api tar -cf - -C /data blobs > "$OUT/blobs.tar"
(cd "$OUT" && sha256sum postgres.dump blobs.tar > SHA256SUMS)
echo "backup written to $OUT"
