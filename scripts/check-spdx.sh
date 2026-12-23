#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Fail if any source/config file is missing the header
#   SPDX-License-Identifier: AGPL-3.0-only
# within its first five lines.
#
# Scope: file types whose formats allow comments and that we author by
# hand. Excluded, deliberately:
#   - JSON files (package.json, tsconfig.json, ...): JSON has no comments.
#   - Lockfiles and generated output (*.gen.go, schema.d.ts, and the sqlc
#     output in backend/internal/db: *.sql.go, models.go, db.go — sqlc does
#     not emit headers and regeneration must stay byte-identical for the CI
#     drift check; the hand-written pool.go in that directory is checked).
#   - Markdown docs, LICENSE, and .gitkeep placeholders (not source code;
#     existing docs predate this check and are not churned by it).
#   - Vendored / installed trees (.git, node_modules, dist, .venv,
#     __pycache__).
set -euo pipefail

cd "$(dirname "$0")/.."

failures=0
checked=0

while IFS= read -r -d '' file; do
  checked=$((checked + 1))
  if ! head -n 5 "$file" | grep -q "SPDX-License-Identifier: AGPL-3.0-only"; then
    echo "missing SPDX header: $file" >&2
    failures=$((failures + 1))
  fi
done < <(find . \
  -path ./.git -prune -o \
  -path ./node_modules -prune -o \
  -path ./web/node_modules -prune -o \
  -path ./web/dist -prune -o \
  -path ./sidecar/.venv -prune -o \
  -path "*/__pycache__" -prune -o \
  -type f \( \
    -name "*.go" -o -name "*.py" -o -name "*.sh" -o \
    -name "*.ts" -o -name "*.tsx" -o -name "*.js" -o -name "*.jsx" -o \
    -name "*.css" -o -name "*.html" -o -name "*.svg" -o \
    -name "*.sql" -o -name "*.yaml" -o -name "*.yml" -o -name "*.toml" -o \
    -name "Dockerfile" -o -name "Dockerfile.*" -o \
    -name "Makefile" -o -name ".editorconfig" -o -name ".env.example" \
  \) \
  -not -name "*.gen.go" \
  -not -name "*.sql.go" \
  -not -path "./backend/internal/db/models.go" \
  -not -path "./backend/internal/db/db.go" \
  -not -name "schema.d.ts" \
  -print0)

if [ "$failures" -ne 0 ]; then
  echo "check-spdx: $failures file(s) missing the SPDX header" >&2
  exit 1
fi

echo "check-spdx: OK ($checked files checked)"
