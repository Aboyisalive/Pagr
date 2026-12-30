# Pagr performance notes

Operator-facing notes for the Phase 12 performance pass: what the
retrieval queries look like, which indexes they should use, how
list pagination behaves, how static assets are cached, and how to
run a small load test. This document describes recipes and
expected shapes — it claims no benchmark results beyond the dated
synthetic/dev measurements at the end. Run the queries below on
your own data before tuning anything.

## Hybrid retrieval

Every chat turn (and `POST /notebooks/{id}/retrieve`) runs two
legs over the notebook's enabled sources, then fuses them with
Reciprocal Rank Fusion (RRF, `score = sum(1 / (60 + rank))`,
top 30 candidates per leg, fused result default 8, max 20):

1. **Vector leg** — child sub-chunk embeddings (`chunk_embeddings`,
   384-dim). Parents are not embedded (migration 0010); the best
   child per parent wins via `DISTINCT ON`, and the parent chunk
   is the citation unit.
2. **Full-text leg** — parent chunks ranked by `ts_rank_cd` over a
   generated `tsvector`, matched with `websearch_to_tsquery`.

The SQL below is adapted verbatim from
`backend/internal/db/queries/chunk_embeddings.sql`
(`SearchParentChunksByVector`) and
`backend/internal/db/queries/chunks.sql`
(`SearchChunksByFullText`), with the sqlc arguments replaced by
literals. Get a real query vector from the sidecar so distances
are meaningful:

```sh
curl -s -X POST http://sidecar:8000/embed \
  -H 'X-Pagr-Sidecar-Secret: ...' -H 'Content-Type: application/json' \
  -d '{"texts":["what does the paper say about mitosis"]}'
# paste vectors[0] in as '[0.1,0.2,...]' below
```

### Vector leg

```sql
EXPLAIN (ANALYZE, BUFFERS)
WITH best_child AS (
    SELECT DISTINCT ON (ce.chunk_id)
        ce.chunk_id,
        ce.id AS child_id,
        ce.child_index,
        ce.char_start AS child_char_start,
        ce.char_end AS child_char_end,
        (ce.embedding <=> '[<384 floats>]'::vector(384))::float8 AS distance,
        ce.embedding_model
    FROM chunk_embeddings ce
    JOIN sources s ON s.id = ce.source_id
    WHERE ce.notebook_id = '11111111-1111-1111-1111-111111111111'
      AND ce.embedding IS NOT NULL
      AND s.enabled
      -- an empty 'source_ids' list means all enabled sources;
      -- with a selection, add: AND ce.source_id = ANY(ARRAY[...]::uuid[])
    ORDER BY ce.chunk_id, ce.embedding <=> '[<384 floats>]'::vector(384)
)
SELECT c.id AS chunk_id, c.source_id, s.title AS source_title,
       c.position, c.text, c.page,
       c.char_start, c.char_end,
       b.child_id, b.child_index, b.child_char_start, b.child_char_end,
       b.distance, b.embedding_model
FROM best_child b
JOIN chunks c ON c.id = b.chunk_id
JOIN sources s ON s.id = c.source_id
ORDER BY b.distance ASC, c.source_id, c.position
LIMIT 30;
```

### Full-text leg

```sql
EXPLAIN (ANALYZE, BUFFERS)
SELECT c.id, c.source_id, s.title AS source_title, c.position, c.text,
       c.page, c.char_start, c.char_end,
       ts_rank_cd(c.tsv, websearch_to_tsquery('english', 'what does the paper say about mitosis'))::float8 AS search_rank
FROM chunks c
JOIN sources s ON s.id = c.source_id
WHERE s.notebook_id = '11111111-1111-1111-1111-111111111111'
  AND s.enabled
  AND c.tsv @@ websearch_to_tsquery('english', 'what does the paper say about mitosis')
ORDER BY search_rank DESC, c.source_id, c.position
LIMIT 30;
```

### Indexes these should use

From migrations 0003/0006/0010:

| Index | Definition | Leg |
|---|---|---|
| `chunk_embeddings_embedding_hnsw_idx` | HNSW `embedding vector_cosine_ops` on `chunk_embeddings` | vector |
| `chunk_embeddings_notebook_id_idx`, `chunk_embeddings_source_id_idx`, `chunk_embeddings_chunk_id_idx` | btree | vector filters / per-parent dedupe |
| `chunks_tsv_gin_idx` | GIN `tsv` on `chunks` | full-text |
| `chunks_source_id_idx` | btree on `chunks(source_id)` | joins |
| `sources_notebook_idx` | btree on `sources(notebook_id)` | both legs |

Notes for reading the plans:

- Expect `Index Scan using chunk_embeddings_embedding_hnsw_idx`
  (with the notebook/enabled/source filters as Index Cond or
  Filter) and a `Bitmap Index Scan on chunks_tsv_gin_idx` for the
  FTS leg. `Buffers: shared hit/read` tells you whether the
  working set is cached.
- The vector leg filters by notebook and enabled sources *and*
  takes the best child per parent (`DISTINCT ON` + sort). On a
  small table, or with a very selective filter, Postgres may
  legitimately choose a sequential scan + sort over HNSW — that
  is not automatically a bug. If filtered HNSW ever under-recalls
  (relevant chunks missing from results at large scale), the
  levers are pgvector's iterative index scans
  (`hnsw.iterative_scan`, `hnsw.max_scan_tuples` per session) —
  investigate with these EXPLAINs first, don't set them blindly.
- Migration 0003 also created `chunks_embedding_hnsw_idx` on the
  parent `chunks.embedding` column; migration 0010 dropped that
  column and its index (parents are no longer embedded). If you
  see both names in an old dump, 0010 is the current state.
- `ANALYZE` after bulk ingestion keeps these plans honest;
  autovacuum normally handles it, but a large import followed by
  immediate queries may plan against stale stats.

## List pagination

List endpoints accept `limit`/`offset` (OpenAPI default 200).
Handlers clamp: non-positive or omitted `limit` → 200, above 500
→ 500, negative `offset` → 0 (`backend/internal/httpapi/pagination.go`).

Honest limitation: most sqlc list queries have no SQL `LIMIT`, so
handlers fetch the full deterministically-ordered set and slice
the requested window in memory (notebooks are role-filtered
before paging for the same reason). Retrieval legs and generation
context are the exceptions — they push `LIMIT` into SQL. At MVP
scale this is fine; if a single notebook/user accumulates very
large lists, this in-memory paging is the first thing to move
into SQL.

## Static assets and API caching

Verified live against `deploy/Caddyfile` (caddy:2-alpine):

- `GET /assets/*` (hashed Vite output) →
  `Cache-Control: public, max-age=31536000, immutable`.
- Everything else in the SPA handle — `/`, `/index.html`, SPA
  fallback routes (`try_files` serving `index.html` for
  extensionless paths), and `/sw.js` →
  `Cache-Control: no-cache` (revalidate every load; the service
  worker precaches the app shell itself).
- `/api/v1/*` responses carry `Cache-Control: no-store` from the
  Go API (authenticated data must not sit in shared caches); SSE
  chat sets `no-cache`.

## Load testing (small scale)

Recipes only — no results are claimed here. Always run against a
staging instance with throwaway accounts, never production with
real provider keys (cost and quota), and expect the in-process
rate limits to be the first ceiling: chat 30/min, generation
10/min, retrieval 60/min, ingestion 20/min per client (see
`docs/DEPLOY.md`). A single test client will mostly measure the
limiter returning 429; spread load across several accounts/IPs
for meaningful numbers, or accept 429s as the finding.

Setup: create a test user, notebook and a ready source through the
UI or API, then capture the session cookie and send the CSRF
header the API requires on mutations:

```sh
BASE=https://staging.example.com
curl -s -c cookies.txt -X POST $BASE/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"loadtest@example.com","password":"not-a-real-password-test-fixture"}'
COOKIE=$(grep -o 'pagr_session.*' cookies.txt | awk '{print $7}')
```

Trivial liveness (no auth; measures Caddy + Go overhead only):

```sh
hey -n 500 -c 20 $BASE/healthz
```

Retrieval only (no provider call; includes sidecar embedding +
both SQL legs + RRF):

```sh
hey -n 100 -c 5 -m POST \
  -H "Cookie: pagr_session=$COOKIE" \
  -H 'X-Pagr-CSRF: 1' -H 'Content-Type: application/json' \
  -d '{"query":"what does the paper say about mitosis"}' \
  $BASE/api/v1/notebooks/$NB/retrieve
```

Chat streaming: `hey` waits for the full body, so it measures
whole-answer time including provider latency, not time-to-first-
token. For TTFB, time the first token with curl:

```sh
curl -sN -o /dev/null -w 'ttfb=%{time_starttransfer}s total=%{time_total}s\n' \
  -X POST $BASE/api/v1/chats/$CHAT/messages \
  -H "Cookie: pagr_session=$COOKIE" -H 'X-Pagr-CSRF: 1' \
  -H 'Content-Type: application/json' \
  -d '{"content":"Summarize the mitosis section"}'
```

Ingestion is asynchronous (202 + River job), so measure enqueue
latency with the load tool and completion time by polling the
source status. With k6, a multipart text-source enqueue looks
like:

```js
import http from 'k6/http';
export const options = { vus: 2, iterations: 20 };
export default function () {
  const res = http.post(`${__ENV.BASE}/api/v1/notebooks/${__ENV.NB}/sources`, {
    type: 'text',
    text: 'Load test body text ...',
  }, {
    headers: {
      Cookie: `pagr_session=${__ENV.COOKIE}`,
      'X-Pagr-CSRF': '1',
    },
  });
  // 202 = queued; anything else (incl. 429) is the signal to read.
}
```

Caveats: retrieval latency includes a sidecar embedding call
(CPU-bound); ingestion throughput is bounded by the single
worker's 5-minute job timeout and sidecar extraction; chat
latency is dominated by the user's own provider, which Pagr
does not control. A k6 `http.post` against the SSE chat endpoint
reads the stream to completion — use it for whole-answer time
only, and the curl TTFB loop above for first-token feel.

## Measured results (2026-12-30, synthetic/dev only)

Reviewer measurements, 2026-12-30. These are synthetic/dev-stack
sanity checks, not production benchmarks: the EXPLAIN run used a
throwaway database with 5000 synthetic chunks/embeddings, and the
load sanity ran against the dev stack. Chat/ingestion load with a
real provider was NOT run.

### EXPLAIN (throwaway DB, 5000 synthetic chunks/embeddings)

- Vector search uses `chunk_embeddings_embedding_hnsw_idx` Index
  Scan, 0.49ms execution.
- The FTS query matching all rows seq-scans (30ms; planner-correct
  at that scale).
- `chunks_tsv_gin_idx` verified usable with `enable_seqscan=off`
  (Bitmap Index Scan).

### Small load sanity (dev stack, 200 requests, concurrency 20)

- `healthz` p95 28.6ms, all 200s.
- `readyz` p95 102ms, all 200s.
- web p95 61.7ms, all 200s.
