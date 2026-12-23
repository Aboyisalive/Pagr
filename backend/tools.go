//go:build tools

// SPDX-License-Identifier: AGPL-3.0-only

// Tools pins dependencies that Phase 1+ code will use (database driver,
// migrations, job queue, integration-test containers) so `go mod tidy`
// retains them before the importing code lands. sqlc and oapi-codegen are
// pinned separately via `tool` directives in go.mod. Remove this file once
// its imports are used by real code.
package tools

import (
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/pressly/goose/v3"
	_ "github.com/riverqueue/river"
	_ "github.com/testcontainers/testcontainers-go"
)
