#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# One-command rollback for the auto-deployed production host.
#
#   deploy/rollback.sh <commit>   Pin production to <commit> and deploy
#                                 it now (CI gate skipped: the operator
#                                 chose a previously-green commit). The
#                                 pin stays until --unpin, so the 2-minute
#                                 timer does not redeploy main over it.
#   deploy/rollback.sh --unpin    Remove the pin and deploy origin/main
#                                 (through the normal CI gate).
#   deploy/rollback.sh --status   Show HEAD, pin and last healthy deploy.
#
# The last known-healthy commit is recorded in deploy/.deployed-commit
# by deploy/auto-deploy.sh after every successful health check.
# Rollback moves code only; database migrations are forward-only, so a
# rollback across a migration relies on migrations staying backward
# compatible with the previous release.
set -euo pipefail

cd "$(dirname "$0")/.."

pin_file=deploy/.deploy-pin
deployed_file=deploy/.deployed-commit
attempted_file=deploy/.deploy-attempted

case "${1:-}" in
  --status)
    echo "HEAD:            $(git rev-parse HEAD)"
    echo "origin/main:     $(git rev-parse origin/main 2>/dev/null || echo unknown)"
    if [ -s "$pin_file" ]; then
      echo "rollback pin:    $(cat "$pin_file")"
    else
      echo "rollback pin:    (none, tracking origin/main)"
    fi
    if [ -f "$deployed_file" ]; then
      echo "last healthy:    $(cat "$deployed_file")"
    else
      echo "last healthy:    (not recorded yet)"
    fi
    ;;
  --unpin)
    rm -f "$pin_file" "$attempted_file"
    echo "pin removed; deploying origin/main through the CI gate"
    exec deploy/auto-deploy.sh
    ;;
  ""|--help|-h)
    echo "usage: deploy/rollback.sh <commit> | --unpin | --status" >&2
    exit 2
    ;;
  *)
    git fetch --quiet origin main
    if ! sha=$(git rev-parse --verify --quiet "${1}^{commit}"); then
      echo "unknown commit: $1 (fetch it first, or use a full SHA from deploy/.deployed-commit)" >&2
      exit 1
    fi
    printf '%s\n' "$sha" >"$pin_file"
    rm -f "$attempted_file"
    echo "pinned production to $sha; deploying now"
    exec deploy/auto-deploy.sh
    ;;
esac
