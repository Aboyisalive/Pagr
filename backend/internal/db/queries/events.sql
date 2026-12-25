-- SPDX-License-Identifier: AGPL-3.0-only

-- name: CreateEvent :one
INSERT INTO events (user_id, notebook_id, type, payload)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetEvent :one
SELECT * FROM events WHERE id = $1;

-- name: ListEventsByUser :many
SELECT * FROM events WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2;

-- name: ListEventsByNotebook :many
SELECT * FROM events WHERE notebook_id = $1 ORDER BY created_at DESC LIMIT $2;

-- name: CountProviderCallsToday :one
-- Today's (UTC) provider_call events for one user: call counts split by
-- payload status plus token totals (missing token fields count as zero).
SELECT
    count(*)::bigint AS calls,
    count(*) FILTER (WHERE payload ->> 'status' = 'ok')::bigint AS ok_calls,
    count(*) FILTER (WHERE payload ->> 'status' = 'error')::bigint AS error_calls,
    coalesce(sum(coalesce(nullif(payload ->> 'tokens_in', '')::bigint, 0)), 0)::bigint AS tokens_in,
    coalesce(sum(coalesce(nullif(payload ->> 'tokens_out', '')::bigint, 0)), 0)::bigint AS tokens_out
FROM events
WHERE user_id = $1
  AND type = 'provider_call'
  AND created_at >= date_trunc('day', now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC';
