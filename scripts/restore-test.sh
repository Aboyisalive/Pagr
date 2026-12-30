#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Exercise the backup/restore path end to end on throwaway databases:
# seed a marker row, pg_dump the source, restore into a second
# database, and verify the marker and the vector extension survive.
# This proves deploy/backup.sh's dump format restores; it does not
# touch blob files or any real data.
#
# Usage (pick one):
#   scripts/restore-test.sh
#     Throwaway container mode. Starts a pgvector Postgres container
#     (podman preferred, docker if podman is absent), runs entirely
#     via `exec` inside it, and removes the container afterwards.
#     No host Postgres client tools are needed in this mode.
#   PAGR_TEST_DATABASE_URL=postgres://... scripts/restore-test.sh
#     Uses an existing throwaway server; psql, pg_dump and pg_restore
#     must be on PATH on the host.
#
# Safety: refuses to run unless the source database name contains
# "test", "restore" or "tmp" (case-insensitive) and matches
# [A-Za-z0-9_]+. The restore target is a second throwaway database
# on the same server, dropped again on exit (pass or fail).
#
# Overrides: PAGR_CONTAINER_RUNTIME=podman|docker,
# PAGR_RESTORE_TEST_IMAGE (default docker.io/pgvector/pgvector:pg16).
set -euo pipefail

IMAGE=${PAGR_RESTORE_TEST_IMAGE:-docker.io/pgvector/pgvector:pg16}
MARKER_TABLE=pagr_restore_test_marker
TOKEN="restore-test-$(date -u +%Y%m%dT%H%M%SZ)-$$-$RANDOM"
CTR_PW="restore-test-password"
TMPD=$(mktemp -d)
DUMP="$TMPD/postgres.dump"

SRC_URL=${PAGR_TEST_DATABASE_URL:-}
TARGET_URL=""
SRC_DB=""
TARGET_DB=""
CTR=""
RT=""
CREATED_MARKER=0

die() {
  echo "restore-test: $*" >&2
  exit 1
}

assert_test_name() {
  case "$1" in
    *[!A-Za-z0-9_]*|"")
      die "refusing: database name '$1' is not a plain [A-Za-z0-9_] name" ;;
  esac
  case "$(printf %s "$1" | tr '[:upper:]' '[:lower:]')" in
    *test*|*restore*|*tmp*) ;;
    *) die "refusing: database name '$1' does not contain test, restore or tmp" ;;
  esac
}

cleanup() {
  # Best-effort only; never mask the real result.
  if [ -n "$CTR" ]; then
    "$RT" rm -f "$CTR" >/dev/null 2>&1 || true
  elif [ -n "$TARGET_DB" ] && [ -n "$SRC_URL" ]; then
    psql "$SRC_URL" -v ON_ERROR_STOP=1 -q \
      -c "DROP DATABASE IF EXISTS \"$TARGET_DB\"" >/dev/null 2>&1 || true
    if [ -n "$SRC_DB" ]; then
      if [ "$CREATED_MARKER" = "1" ]; then
        psql "$SRC_URL" -v ON_ERROR_STOP=1 -q \
          -c "DROP TABLE IF EXISTS $MARKER_TABLE" >/dev/null 2>&1 || true
      else
        psql "$SRC_URL" -v ON_ERROR_STOP=1 -q \
          -c "DELETE FROM $MARKER_TABLE WHERE id = 1" >/dev/null 2>&1 || true
      fi
    fi
  fi
  rm -rf "$TMPD" || true
}
trap cleanup EXIT

# Run one SQL statement (-At output) against a database: by name in
# container mode, by URL (source or target) in URL mode.
psql_db() {
  local db=$1 sql=$2 url
  if [ -n "$CTR" ]; then
    "$RT" exec -i -e PGPASSWORD="$CTR_PW" "$CTR" \
      psql -U postgres -d "$db" -v ON_ERROR_STOP=1 -At -c "$sql"
  else
    url=$SRC_URL
    if [ "$db" = "$TARGET_DB" ]; then
      url=$TARGET_URL
    fi
    psql "$url" -v ON_ERROR_STOP=1 -At -c "$sql"
  fi
}

dump_db() {
  if [ -n "$CTR" ]; then
    "$RT" exec -e PGPASSWORD="$CTR_PW" "$CTR" \
      pg_dump -U postgres -d "$SRC_DB" -Fc > "$DUMP"
  else
    pg_dump "$SRC_URL" -Fc > "$DUMP"
  fi
}

restore_db() {
  if [ -n "$CTR" ]; then
    "$RT" exec -i -e PGPASSWORD="$CTR_PW" "$CTR" \
      pg_restore -U postgres -d "$TARGET_DB" --clean --if-exists --no-owner \
      < "$DUMP"
  else
    pg_restore --clean --if-exists --no-owner -d "$TARGET_URL" "$DUMP"
  fi
}

# --- Mode selection ---------------------------------------------------
if [ -n "$SRC_URL" ]; then
  for tool in psql pg_dump pg_restore; do
    command -v "$tool" >/dev/null 2>&1 ||
      die "$tool not on PATH (URL mode needs host Postgres client tools, or unset PAGR_TEST_DATABASE_URL for container mode)"
  done
  SRC_DB=$(psql "$SRC_URL" -Atc 'select current_database()')
  assert_test_name "$SRC_DB"
  TARGET_DB=$(printf %s "${SRC_DB}_restore_test" | cut -c1-63)
  assert_test_name "$TARGET_DB"
  TARGET_URL=$(printf %s "$SRC_URL" |
    sed -E 's#(^|/)[^/?]+(\?|$)#\1'"$TARGET_DB"'\2#')
  [ "$TARGET_URL" != "$SRC_URL" ] ||
    die "could not derive target URL from PAGR_TEST_DATABASE_URL"
else
  RT=${PAGR_CONTAINER_RUNTIME:-}
  if [ -z "$RT" ]; then
    if command -v podman >/dev/null 2>&1; then
      RT=podman
    elif command -v docker >/dev/null 2>&1; then
      RT=docker
    else
      die "no container runtime found; install podman (preferred) or docker, or set PAGR_TEST_DATABASE_URL"
    fi
  fi
  SRC_DB=pagr_restore_test_src
  TARGET_DB=pagr_restore_test_dst
  assert_test_name "$SRC_DB"
  assert_test_name "$TARGET_DB"
  CTR="pagr-restore-test-$$"
fi

# --- Prepare source and target ---------------------------------------
if [ -n "$CTR" ]; then
  "$RT" rm -f "$CTR" >/dev/null 2>&1 || true
  "$RT" run -d --name "$CTR" \
    -e POSTGRES_PASSWORD="$CTR_PW" \
    -e POSTGRES_DB="$SRC_DB" \
    "$IMAGE" >/dev/null
  ready=0
  for _ in $(seq 1 60); do
    if "$RT" exec "$CTR" pg_isready -U postgres -q >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 1
  done
  [ "$ready" = "1" ] || die "Postgres in container $CTR did not become ready"
  echo "restore-test: container $CTR up (source db $SRC_DB)"
else
  echo "restore-test: source db $SRC_DB (target db $TARGET_DB)"
fi

psql_db "$SRC_DB" "DROP DATABASE IF EXISTS \"$TARGET_DB\"" >/dev/null
psql_db "$SRC_DB" "CREATE DATABASE \"$TARGET_DB\"" >/dev/null
if [ -z "$CTR" ]; then
  got=$(psql_db "$TARGET_DB" 'select current_database()')
  [ "$got" = "$TARGET_DB" ] ||
    die "target URL resolves to '$got', expected '$TARGET_DB'; refusing to continue"
fi

# --- Seed the marker ---------------------------------------------------
if [ "$(psql_db "$SRC_DB" \
  "select to_regclass('public.$MARKER_TABLE') is not null")" != "t" ]; then
  CREATED_MARKER=1
fi
psql_db "$SRC_DB" "CREATE EXTENSION IF NOT EXISTS vector" >/dev/null
psql_db "$SRC_DB" \
  "CREATE TABLE IF NOT EXISTS $MARKER_TABLE (id integer PRIMARY KEY, marker text NOT NULL)" >/dev/null
psql_db "$SRC_DB" "DELETE FROM $MARKER_TABLE WHERE id = 1" >/dev/null
psql_db "$SRC_DB" \
  "INSERT INTO $MARKER_TABLE (id, marker) VALUES (1, '$TOKEN')" >/dev/null
echo "restore-test: seeded marker $TOKEN in $SRC_DB"

# --- Dump and restore --------------------------------------------------
dump_db
[ -s "$DUMP" ] || die "pg_dump produced an empty file"
restore_db
echo "restore-test: restored dump into $TARGET_DB"

# --- Verify --------------------------------------------------------------
got=$(psql_db "$TARGET_DB" "select marker from $MARKER_TABLE where id = 1")
[ "$got" = "$TOKEN" ] ||
  die "marker mismatch after restore: got '$got', expected '$TOKEN'"
echo "restore-test: marker row survived restore"

ext=$(psql_db "$TARGET_DB" \
  "select count(*) from pg_extension where extname = 'vector'")
[ "$ext" = "1" ] ||
  die "vector extension missing after restore (count=$ext)"
echo "restore-test: vector extension survived restore"

echo "restore-test: PASS (dump/restore round-trip verified on throwaway databases)"
