module github.com/Aboyisalive/Pagr/backend

go 1.26

tool (
	github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen
	github.com/sqlc-dev/sqlc/cmd/sqlc
)

require (
	github.com/go-chi/chi/v5 v5.5.0
	github.com/jackc/pgx/v5 v5.13.0
	github.com/pressly/goose/v3 v3.30.2
	github.com/riverqueue/river v0.51.3
	github.com/stretchr/testify v1.12.1
	github.com/testcontainers/testcontainers-go v0.45.0
)

require (
	github.com/oapi-codegen/oapi-codegen/v2 v2.9.0 // indirect
	github.com/sqlc-dev/sqlc v1.31.1 // indirect
)
