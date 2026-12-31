# Pagr performance notes

Operator-facing notes for the Phase 12 performance pass plus the 2026-12-31 audit optimisations (shipped live; no production benchmarks claimed for the boxd alpha): what the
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
   384-dim). Parents are not embedded (migration 0010). The ANN scan
   overfetches children first (`ORDER BY distance LIMIT 300` for the
   usual 30 parents — 10x, since a parent has at most ~9 children),
   then `DISTINCT ON` keeps the best child per parent, then the
   parent limit applies; the parent chunk is the citation unit.
   Deduping *before* the limit (the old shape) made the HNSW index
   unusable: it can only serve `ORDER BY embedding <=> query
   LIMIT n`, not `ORDER BY chunk_id, distance` over the whole
   notebook.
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
WITH cfg AS MATERIALIZED (
    SELECT set_config('hnsw.ef_search', '300', true) AS ef_search,
           set_config('hnsw.iterative_scan', 'relaxed_order', true) AS iterative_scan,
           set_config('hnsw.max_scan_tuples', '100000', true) AS max_scan_tuples
),
candidates AS MATERIALIZED (
    SELECT cand.chunk_id, cand.child_id, cand.child_index,
           cand.child_char_start, cand.child_char_end,
           cand.distance, cand.embedding_model
    FROM cfg CROSS JOIN LATERAL (
        SELECT ce.chunk_id, ce.id AS child_id, ce.child_index,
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
        ORDER BY ce.embedding <=> '[<384 floats>]'::vector(384)
        LIMIT 300  -- candidate_limit: 10x the 30-parent limit
    ) cand
),
best_child AS (
    SELECT DISTINCT ON (chunk_id)
        chunk_id, child_id, child_index,
        child_char_start, child_char_end, distance, embedding_model
    FROM candidates
    ORDER BY chunk_id, distance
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
- The vector leg filters by notebook and enabled sources, so which
  plan wins depends on selectivity. For a notebook that is a small
  slice of the table, an exact bitmap scan on
  `chunk_embeddings_notebook_id_idx` + top-N sort of that notebook's
  children is legitimately cheaper than a filtered HNSW scan, and
  Postgres will pick it — that is not a bug, and it has exact
  recall. HNSW serves the leg when the notebook is a large share of
  the table. Either way the dedupe happens after the candidate
  LIMIT, so neither plan sorts more than the overfetch plus the
  notebook slice.
- The query sets three pgvector knobs transaction-locally via a
  `cfg` CTE (`set_config(..., true)`; the statement is its own
  transaction, so nothing leaks onto pooled connections):
  `hnsw.ef_search` sized to the candidate overfetch (300 at the
  usual limit — the default 40 would cap recall below the 300 rows
  asked for), `hnsw.iterative_scan = relaxed_order` (pgvector
  >= 0.8; keeps scanning past filter-rejected rows instead of
  returning a short candidate list — relaxed order is safe because
  distances are exact and the outer query re-sorts), and
  `hnsw.max_scan_tuples = 100000` (up from 20000, so a small
  notebook in a large table does not stop the iterative scan
  early). On pgvector < 0.8 the unknown `hnsw.*` settings are
  accepted as placeholders and ignored, degrading to
  pre-iterative behaviour instead of erroring. Sizing lives in
  `backend/internal/ingest/retrieval.go`
  (`vectorCandidateLimit` / `vectorEfSearch`).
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

As built (2026-12-31 audit): list queries push `LIMIT`/`OFFSET`
into SQL (sqlc `*Page` queries with stable id tiebreakers; notebook
role filtering happens in SQL too), so handlers no longer fetch-all
then slice. Connections decrypt only the returned page. The outputs
payload is still returned whole per poll (Studio polls it; a summary
endpoint is the future fix).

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
  Scan, 0.49ms execution. *(Superseded — see the 2026-12-31 recheck
  below; this did not hold for the production query shape as then
  written.)*
- The FTS query matching all rows seq-scans (30ms; planner-correct
  at that scale).
- `chunks_tsv_gin_idx` verified usable with `enable_seqscan=off`
  (Bitmap Index Scan).

### Small load sanity (dev stack, 200 requests, concurrency 20)

- `healthz` p95 28.6ms, all 200s.
- `readyz` p95 102ms, all 200s.
- web p95 61.7ms, all 200s.

### HNSW query shape recheck (2026-12-31, synthetic/dev only)

Throwaway database, 36,000 synthetic children (4,000 parents x 9)
across 20 notebooks, pgvector 1.0.0 on Postgres 16, query vector
taken from a stored row, limit 30 parents:

- Old shape (`DISTINCT ON` dedupe before any LIMIT): bitmap scan
  of the notebook's 1,800 children + sort, **no HNSW**, 21.7ms.
  The 2026-12-30 note above reporting an HNSW index scan at 0.49ms
  does not hold for the production query shape as then written;
  it presumably measured a simplified inner query.
- New shape (ANN overfetch 300, then dedupe, then limit), same
  selective notebook (5% of the table): still bitmap + exact sort
  by planner choice, 11.5ms — exact recall, and cheaper than a
  filtered HNSW scan at this selectivity.
- New shape with the notebook filter effectively unselective
  (one huge notebook): `Index Scan using
  chunk_embeddings_embedding_hnsw_idx`, 8.9ms, returning the
  300-candidate overfetch (318 rows scanned under relaxed-order
  iterative scan).

Behavioural cover: `TestIntegrationVectorSearchDedupeStarvationAndRecall`
(`backend/internal/retrieval/integration_test.go`) seeds 5 crowder
parents owning the 45 closest children plus exact matches in a
disabled source and another notebook, and asserts the top 30
parents return complete and in exact ground-truth order
(recall@30 = 1 by construction), including with sequential/bitmap
scans disabled.

## Audit optimisations shipped 2026-12-31

- Route code-splitting: landing bundle 1,094KB → 470KB raw
  (gzip 336KB → 149KB); workspace/connect/notebooks load on
  navigation. Vendor chunks (react/router/query/i18n) for cache
  stability under the immutable-assets rule above.
- Notes/Tiptap lazy-loads only with the Notes tab (workspace chunk
  542kB → 110kB raw), preloaded on intent.
- Ingest caps: 25 MB per file, 5M extracted chars / 5,000 pages,
  15 min ingest budget with nested extract (210s) / embed (180s)
  timeouts, dedicated ingest queue capped at 2 workers, legacy
  formats converted in an isolated converter service.
- PWA self-update check hourly and on tab focus; `/sw.js` no-cache
  is what makes that effective. On-device workers/models and ONNX
  WASM stay out of precache.
- Production shape: single API + worker on the 2 vCPU / 8 GiB boxd
  alpha host — dev numbers above do not transfer, and the in-process
  rate limiter remains the first ceiling. Do not load-test production
  casually.
