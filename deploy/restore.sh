#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Restore a backup made by deploy/backup.sh. DESTRUCTIVE: replaces
# the database contents and blob files.
# Usage: PAGR_RESTORE_CONFIRM=yes deploy/restore.sh <backup-dir>
set -euo pipefail
cd "$(dirname "$0")/.."
if [ "${PAGR_RESTORE_CONFIRM:-}" != "yes" ]; then
  echo "refusing: set PAGR_RESTORE_CONFIRM=yes to overwrite current data" >&2
  exit 1
fi
DIR=${1:?usage: restore.sh <backup-dir>}
test -f "$DIR/postgres.dump" && test -f "$DIR/blobs.tar"
if [ -f "$DIR/SHA256SUMS" ]; then
  (cd "$DIR" && sha256sum -c SHA256SUMS)
fi
COMPOSE=${COMPOSE:-"docker compose"}
ENV_FILE=${ENV_FILE:-deploy/.env.prod}
dc() {
  # shellcheck disable=SC2086
  $COMPOSE -f deploy/docker-compose.prod.yml --env-file "$ENV_FILE" "$@"
}
dc stop api worker caddy
dc exec -T postgres sh -c \
  'pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" --clean --if-exists --no-owner' \
  < "$DIR/postgres.dump"
# Blobs: extract into the volume through a one-off api container
# (api is stopped, so use run --no-deps with the same volume).
dc run --rm --no-deps -T --entrypoint sh api \
  -c 'rm -rf /data/blobs && mkdir -p /data && tar -xf - -C /data' \
  < "$DIR/blobs.tar"
dc up -d
echo "restore complete; check https://\$PAGR_DOMAIN/readyz"
