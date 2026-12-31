#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# Auto-deploy: poll origin/main; when it moves AND CI is green for that
# exact commit, fast-forward and rebuild the prod stack. Run by
# pagr-auto-deploy.timer (systemd user units in deploy/systemd/).
# Untracked deploy/.env.prod (secrets) is never touched.
#
# CI gate: the target commit must have a completed, successful
# "All CI checks" check run (the aggregate job in .github/workflows/ci.yml)
# and no failed/cancelled check runs, verified via the GitHub API.
# While CI is pending, or if it failed, this script logs and exits 0;
# the timer retries in 2 minutes. A deliberately failing test therefore
# cannot reach production. The gate fails closed: if the API cannot be
# reached or parsed, nothing deploys.
#
# Rollback pin: if deploy/.deploy-pin contains a commit SHA (written by
# deploy/rollback.sh), that commit is the target instead of origin/main
# and the CI gate is skipped (it was green when first deployed; the
# operator chose it explicitly). Remove the pin to resume tracking main.
#
# Emergency override: PAGR_DEPLOY_SKIP_CI_CHECK=1 skips the gate for one
# run. Use only when GitHub's API is down and the commit is known-good.
#
# State files (gitignored, in deploy/):
#   .deploy-pin        rollback pin (see above)
#   .deployed-commit   "<sha> <ISO date>" of the last healthy deploy
#   .deploy-attempted  sha of the last deploy attempt; a target that was
#                      attempted but never became healthy is not retried
#                      in a loop — fix forward or roll back.
set -euo pipefail

# Everything runs inside main() so bash has parsed the whole file before
# executing: a deploy may fast-forward this script itself mid-run.
main() {

cd "$(dirname "$0")/.."

exec 9>/tmp/pagr-auto-deploy.lock
flock -n 9 || { echo "auto-deploy already running"; exit 0; }

pin_file=deploy/.deploy-pin
deployed_file=deploy/.deployed-commit
attempted_file=deploy/.deploy-attempted

git fetch --quiet origin main
local_head=$(git rev-parse HEAD)

pinned=0
if [ -s "$pin_file" ]; then
  target=$(tr -d '[:space:]' <"$pin_file")
  pinned=1
  # Make sure the pinned commit is present locally (it normally is).
  git cat-file -e "${target}^{commit}" 2>/dev/null ||
    git fetch --quiet origin "$target" || true
else
  target=$(git rev-parse origin/main)
fi

if [ "$local_head" = "$target" ]; then
  if [ -f "$attempted_file" ] && [ "$(cat "$attempted_file")" = "$target" ] &&
    { [ ! -f "$deployed_file" ] || [ "$(cut -d' ' -f1 "$deployed_file")" != "$target" ]; }; then
    echo "$(date -Is) $target was deployed but never became healthy; not retrying. Fix forward or run deploy/rollback.sh <known-good-sha>." >&2
  fi
  exit 0
fi

# --- CI gate -------------------------------------------------------------
ci_green() {
  local sha=$1 slug remote_url response
  remote_url=$(git remote get-url origin)
  slug=${PAGR_DEPLOY_REPO_SLUG:-$(printf '%s' "$remote_url" |
    sed -nE 's#.*github\.com[:/]([^/]+/[^/]+)/?$#\1#p')}
  # Strip a trailing .git (POSIX ERE has no lazy quantifiers, so the old
  # ([^/]+?)(\.git)?$ form kept it: the API slug became owner/repo.git
  # and check-runs 404'd, failing the gate closed).
  slug=${slug%.git}
  if [ -z "$slug" ]; then
    echo "cannot parse GitHub repo from origin URL: $remote_url" >&2
    return 2
  fi
  local auth=()
  if [ -n "${GITHUB_TOKEN:-}" ]; then
    auth=(-H "Authorization: Bearer $GITHUB_TOKEN")
  fi
  if ! response=$(curl -fsS --max-time 30 \
    -H 'Accept: application/vnd.github+json' "${auth[@]}" \
    "https://api.github.com/repos/$slug/commits/$sha/check-runs?per_page=100"); then
    echo "GitHub check-runs API unreachable for $sha" >&2
    return 2
  fi
  # Prints one of: green | pending | failed | missing, plus detail lines.
  printf '%s' "$response" | python3 -c '
import json, sys
try:
    data = json.load(sys.stdin)
except Exception as exc:
    print(f"unparseable check-runs response: {exc}", file=sys.stderr)
    sys.exit(2)
runs = data.get("check_runs", [])
if not runs:
    print("missing")
    sys.exit(0)
bad = [r["name"] for r in runs
       if r.get("status") == "completed"
       and r.get("conclusion") not in ("success", "neutral", "skipped")]
pending = [r["name"] for r in runs if r.get("status") != "completed"]
aggregate = [r for r in runs if r.get("name") == "All CI checks"]
for name in bad:
    print(f"failed check: {name}", file=sys.stderr)
for name in pending:
    print(f"pending check: {name}", file=sys.stderr)
if bad:
    print("failed")
elif pending or not aggregate:
    if not aggregate:
        print("no \"All CI checks\" run yet", file=sys.stderr)
    print("pending")
elif aggregate[0].get("conclusion") != "success":
    print("failed")
else:
    print("green")
'
}

if [ "$pinned" -eq 0 ] && [ "${PAGR_DEPLOY_SKIP_CI_CHECK:-}" != "1" ]; then
  if ! command -v python3 >/dev/null; then
    echo "$(date -Is) python3 not found; cannot verify CI for $target, not deploying (fail closed)" >&2
    exit 0
  fi
  set +e
  gate=$(ci_green "$target")
  gate_rc=$?
  set -e
  case "$gate" in
    green)
      echo "$(date -Is) CI green for $target"
      ;;
    pending|missing)
      echo "$(date -Is) CI not finished for $target ($gate); waiting for next poll"
      exit 0
      ;;
    failed)
      echo "$(date -Is) CI FAILED for $target; not deploying. Fix forward on main." >&2
      exit 0
      ;;
    *)
      echo "$(date -Is) CI gate could not verify $target (rc=$gate_rc); not deploying (fail closed)" >&2
      exit 0
      ;;
  esac
elif [ "$pinned" -eq 1 ]; then
  echo "$(date -Is) rollback pin active: target $target (CI gate skipped)"
else
  echo "$(date -Is) WARNING: PAGR_DEPLOY_SKIP_CI_CHECK=1, deploying $target without CI verification" >&2
fi

# --- Deploy --------------------------------------------------------------
echo "$(date -Is) deploying $local_head -> $target"
printf '%s\n' "$target" >"$attempted_file"
# Preserve the deploy tooling itself across the checkout change: rolling
# back to a commit from before the CI gate would otherwise restore the
# old ungated auto-deploy.sh, and the next timer poll would redeploy
# main straight over the rollback pin.
tools_dir=deploy/.deploy-tools
mkdir -p "$tools_dir"
cp deploy/auto-deploy.sh deploy/rollback.sh "$tools_dir/"
if git merge-base --is-ancestor "$local_head" "$target"; then
  # Discard preserved-tool modifications so the fast-forward cannot be
  # blocked by them; the target (newer main) carries its own tooling.
  git checkout -- deploy/auto-deploy.sh 2>/dev/null || true
  if git ls-files --error-unmatch deploy/rollback.sh >/dev/null 2>&1; then
    git checkout -- deploy/rollback.sh
  else
    rm -f deploy/rollback.sh
  fi
  git merge --ff-only "$target"
  # Belt and braces: keep the tooling executable even if a commit ever
  # lands it without the exec bit.
  chmod +x deploy/auto-deploy.sh deploy/rollback.sh
else
  # Rollback (or diverged VM checkout): move the tracked tree to the
  # target. Untracked files (.env.prod, state files, blobs) are untouched,
  # then restore the current deploy tooling over the rolled-back tree.
  echo "$(date -Is) $target is not a fast-forward from $local_head; resetting tracked tree"
  git reset --hard "$target"
  cp "$tools_dir/auto-deploy.sh" "$tools_dir/rollback.sh" deploy/
  chmod +x deploy/auto-deploy.sh deploy/rollback.sh
fi

compose=(docker compose -f deploy/docker-compose.prod.yml)
if [ -f deploy/docker-compose.boxd.yml ]; then
  compose+=(-f deploy/docker-compose.boxd.yml)
fi
"${compose[@]}" --env-file deploy/.env.prod up -d --build

health_url="${PAGR_HEALTH_URL:-http://127.0.0.1:8000/healthz}"
for _ in $(seq 1 30); do
  if curl -fsS "$health_url" >/dev/null; then
    printf '%s %s\n' "$target" "$(date -Is)" >"$deployed_file"
    echo "$(date -Is) deployed $target, health ok"
    exit 0
  fi
  sleep 5
done
echo "$(date -Is) deployed $target but health check failed: $health_url" >&2
echo "Rollback: deploy/rollback.sh <known-good-sha> (see deploy/.deployed-commit for the last healthy one)" >&2
exit 1
}

main "$@"
