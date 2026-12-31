# PAGR: MVP Build Plan

Audience: the coding agent building PAGR.

> **Status (2026-12-31): DONE and deployed — this is now a record, not
> a to-do plan.** Phases 0–13 are merged to `main` and live in alpha at
> https://pagr.boxd.sh since 2026-12-30 (hosted on one boxd machine,
> 2 vCPU / 8 GiB, frontend included; `main` auto-deploys within about
> 2 minutes). Alpha testing is under way; public launch is later.
> Historical per-phase status notes below keep their original
> "not merged / not verified" wording where written — this banner and
> the Phase 12/13 addenda supersede them. Open items are only the
> verification/release leftovers named in section 9 and the backlog
> in section 10 (post-MVP/mobile: ready, not started).
Companion documents: `docs/SPEC.md` (product spec) and `docs/AI_INTEGRATION_PLAN.md` (everything about AI connections: on-device model, ChatGPT, OpenRouter, Meta). If documents disagree, ask the owner.

---

## 0. How to use this document

1. Work **phase by phase, in order**. Do not start a phase until the previous phase's acceptance criteria pass.
2. At the start of each phase: summarize your plan in 5 to 10 lines and wait for approval. Then implement.
3. Commit in small steps. Each commit builds and passes tests. Use Conventional Commits (`feat:`, `fix:`, `chore:`, `test:`, `docs:`).
4. Every phase ends with: tests green, docs updated, a short PR description listing assumptions made.
5. When something is ambiguous, pick the simplest option, write the assumption in the PR description, and continue. Do not stall.
6. Never build anything listed in **Out of scope** (section 1.2).
7. Every source file gets the header `SPDX-License-Identifier: AGPL-3.0-only`.
8. Before Phases 3, 5, 11 and 11A, read `docs/AI_INTEGRATION_PLAN.md` in full. Items there marked VERIFY must be checked against the provider's current documentation before you implement them.

Effort labels: S (under half a day), M (about a day), L (2 to 3 days).

---

## 1. MVP definition

**Goal:** a fully functional website (installable PWA, mobile-first) where a signed-in user can create notebooks, add sources, take notes, highlight, chat with their sources using citations, and generate study material, all running on an AI model of their own choosing.

### 1.1 In scope (MVP)

| Area | Feature |
|---|---|
| Accounts | Sign up, sign in, sessions. Per-notebook roles in the schema from day one |
| Notebooks | Create, rename, delete, list. Per-notebook chat instructions. Notebook output language |
| Sources | Documents (PDF, Word, LibreOffice/OpenDocument, Markdown, text, HTML/MHTML, EPUB, XPS; 25 MB/file), URL, pasted text, YouTube transcript. Status tracking. Per-source summary and key topics. Per-source on/off toggle for chat |
| Chat | Source-grounded, streaming, with clickable citations, cross-checked against web search (`[Wn]` web citations, conflicts flagged, sources primary); questions the sources don't cover are answered from the web, labelled. Chat history per notebook. Save a chat response as a note |
| Notes | Manual notes with no source required (rich text editor). Autosave |
| Highlighting | Colored highlights anchored to text ranges in sources. Personal to the user. Optional note on a highlight |
| Specific replying | Select text, ask about it in chat (selection becomes priority context and citation target) |
| AI connection | Two-path chooser at first launch and at sign-in: the on-device model (default, no account, no cost) or bring your own AI (then sign-in for ChatGPT/OpenRouter, or an API-key provider dropdown: NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom endpoint -> paste key -> model dropdown). Endpoint on your own machine under Advanced. Model picker. Usage meter |
| Generation | Summary, study guide, FAQ, briefing doc. Multiple saved outputs per notebook. Multi-language outputs |
| Platform | Responsive web app, installable PWA, works at 360px width |
| Groundwork | `events` table logging; `notebook_access` roles; `groups` tables created but unused in UI |

### 1.2 Out of scope (do NOT build now)

Flashcards and quizzes, dictation, voice quizzes, Deep Research and source discovery, mind maps, data tables, slide decks, reports, infographics, enhanced diagrams, adaptive study, real-time group sync (Yjs), group UI, sharing UI and link access, premium features, MCP server, chat-export import, OCR for scanned PDFs, native Android, desktop app, public notebooks, audio and video overviews, subscription logins (Claude, Gemini).

Web cross-reference (Phase 5) is not Deep Research or source discovery: it is a single web search per chat turn used to verify a source-grounded answer or to answer, labelled, when the sources don't cover the question. No crawling, no multi-step research, no reports, and web results never become sources automatically.

The schema may include tables for some of these (marked below) so migrations stay simple later, but no endpoints or UI.

---

## 2. Locked decisions

### 2.1 Stack

| Layer | Choice |
|---|---|
| Backend | Go. `net/http` with `chi`, `pgx`, `sqlc`, `goose`. One binary, two modes: `pagr serve` and `pagr worker` |
| API contract | OpenAPI 3.1 in `/api/openapi.yaml`. `oapi-codegen` (Go server), `openapi-typescript` + `openapi-fetch` (frontend) |
| Database | Postgres 16+ with `pgvector` and full-text search |
| Jobs | River (`riverqueue/river`, pgx driver) |
| Sidecar | Python 3.12 FastAPI service for extraction and embeddings (PyMuPDF/`pymupdf4llm`, `fastembed`, `yt-dlp`). Python is only for separate services needing deep logic or ML. Core API stays in Go |
| Frontend | Vite, React, TypeScript, TanStack Query, Zustand, Tailwind, shadcn/ui, `vite-plugin-pwa`, PDF.js, TipTap, `react-i18next`, `@mlc-ai/web-llm` (on-device model via WebGPU, in a Web Worker; preferred) + `@huggingface/transformers` (WASM/CPU fallback in its own worker for browsers without WebGPU, e.g. Firefox on Linux) |
| Mobile | Installable PWA now; native Android in Kotlin after launch; desktop later |
| Realtime | SSE for chat streaming (WebSockets and Yjs come later) |
| Storage | Local disk behind a `BlobStore` interface; S3-compatible implementation (Garage or MinIO) |
| Packaging | Docker, docker-compose, Caddy for HTTPS in production |
| Observability | `slog` (JSON), request IDs, `/healthz`, `/readyz` |
| Testing | `testing` + `testify`, `testcontainers-go`, `pytest` for sidecar, Vitest, Playwright |
| License | AGPL-3.0-only |

### 2.2 Product rules (design for these now)

- **Roles are per notebook, not per account.** `notebook_access(notebook_id, user_id, role)` with roles `owner | member | recipient` is the single source of truth. One function `Can(user, notebook, action)` guards every endpoint. MVP only creates `owner` rows, but all code paths go through `Can`.
- A notebook can exist with **zero sources** (manual notes are first-class).
- **Outputs belong to the notebook** (`notebook_id`, `created_by`). Several of the same kind can coexist.
- **Study and behavior data is per user**, even on shared notebooks. Log everything meaningful to `events` from day one.
- **Highlights are personal** by default (`user_id` on each row, a `shared` flag reserved for later).
- **Two-path launch choice:** on first launch and at sign-in the user picks (1) the model on this device, or (2) bring your own AI. The interface never says "local model". Use "Use the model on this device".
- **BYOAI:** chat and generation always run on the connection of the user who triggered them. PAGR never pays for model usage, and the aim is that users spend nothing either. Credentials are encrypted at rest and never returned to the client. A hosted default model is deferred until premium revenue can pay for it.
- **CLI-based provider login (T3 Code style) is desktop only.** Not part of this MVP.
- **Free-tier frugality:** providers' free tiers allow few requests per day. Batch generation into one request, cache outputs, make summaries lazy by default, local embeddings (zero API cost). Keep prompts short and context small on the on-device path.
- **Grounding (amended, web cross-reference):** sources come first — answers come from the selected sources and cite them with `[n]`, and (unless `PAGR_WEB_CROSS_REFERENCE=false`) are cross-checked against web search with distinct `[Wn]` citations. The sources remain primary for what the user's material says: if the web conflicts with them, flag the conflict explicitly and cite both, never silently override. If the sources do not contain the answer (below the relevance threshold, or zero selected sources), do not flat-refuse: answer from web search, clearly labelled not-from-sources/from-web. If web search fails or returns nothing, degrade honestly — grounded answers stay sources-only, no-source answers are labelled general/unverified, and web citations are never fabricated. Only the question text is sent to the search provider, never source content. With web cross-reference disabled, the original rule applies: if sources do not contain the answer, say so.
- Claude and Gemini consumer-subscription logins are **not** supported.

---

## 3. Repository layout

```
pagr/
  api/openapi.yaml
  backend/
    cmd/pagr/main.go            # serve | worker | migrate
    internal/
      config/                   # env parsing
      db/                       # sqlc generated + queries/*.sql
      migrations/               # goose SQL
      httpapi/                  # handlers (generated server interface impls)
      auth/                     # sessions, argon2id, middleware
      access/                   # Can(user, notebook, action)
      notebooks/ sources/ chat/ notes/ highlights/ outputs/
      ingest/                   # River workers, chunking, sidecar client
      retrieval/                # hybrid search, RRF
      providers/                # interface + adapters + crypto
      blobstore/                # local + s3
      events/
      jobs/                     # River setup
    go.mod
  sidecar/
    app/main.py extract.py embed.py youtube.py
    tests/ pyproject.toml Dockerfile
  web/
    src/ (app, routes, components, features/, lib/api, i18n, store)
    public/ (icons, manifest)
    vite.config.ts
  docs/ SPEC.md MVP_BUILD_PLAN.md
  docker-compose.yml  docker-compose.prod.yml  Caddyfile
  .env.example  Makefile  LICENSE  README.md  CONTRIBUTING.md
  .github/workflows/ci.yml
```

---

## 4. Data model

All ids are UUIDv7 (or `uuid` with `gen_random_uuid()` if v7 unavailable). All tables have `created_at timestamptz default now()`. Soft deletes only where noted.

| Table | Key columns | Notes |
|---|---|---|
| `users` | id, email (unique, citext), password_hash, display_name, ui_language | |
| `sessions` | id, user_id, token_hash, expires_at, user_agent | cookie holds random token, DB stores hash |
| `groups` | id, owner_id, name | unused in UI |
| `group_members` | group_id, user_id, role | unused in UI |
| `notebooks` | id, owner_id, title, instructions (text, max 2000), output_language, access_mode (`invite_only`\|`link`), archived_at | |
| `notebook_access` | notebook_id, user_id, role (`owner`\|`member`\|`recipient`), added_by | PK (notebook_id, user_id) |
| `sources` | id, notebook_id, type (`pdf`\|`url`\|`text`\|`youtube`), title, original_ref, blob_key, status (`queued`\|`processing`\|`ready`\|`failed`), error, summary, key_topics (jsonb), page_count, char_count, embedding_model | |
| `chunks` | id, source_id, position, text, page (nullable), char_start, char_end, embedding `vector(384)`, embedding_model, tsv (generated tsvector) | HNSW index + GIN index |
| `notes` | id, notebook_id, author_id, title, content (jsonb, ProseMirror), plain_text, from_message_id (nullable) | |
| `highlights` | id, source_id, user_id, color, anchor (jsonb), note, shared (bool default false) | anchor: quote, prefix, suffix, start, end, page |
| `chats` | id, notebook_id, user_id, title | |
| `messages` | id, chat_id, role (`user`\|`assistant`), content, citations (jsonb), selection (jsonb), model, connection_id, tokens_in, tokens_out | |
| `outputs` | id, notebook_id, created_by, kind (`summary`\|`study_guide`\|`faq`\|`briefing`), title, language, payload (jsonb: markdown + citations), source_ids (uuid[]), model, version, status | |
| `provider_connections` | id, user_id, kind (`openrouter`\|`meta`\|`chatgpt_plan`\|`api_key`\|`local_endpoint`), adapter (`openai_chat`\|`openai_responses`\|`anthropic`), base_url, default_model, credential_enc (bytea), nonce, key_id, label, meta (jsonb), status (`active`\|`needs_reconnect`\|`disabled`), last_used_at | browser-side connections store only non-secret config |
| `events` | id, user_id, notebook_id (nullable), type, payload jsonb, created_at | append-only |
| `river_*` | created by River migrations | |

Indexes: `chunks` HNSW on `embedding vector_cosine_ops`, GIN on `tsv`, btree on `source_id`. `notebook_access (user_id)`. `sources (notebook_id)`. `messages (chat_id, created_at)`.

---

## 5. API surface (v1)

Base path `/api/v1`. JSON. Errors use RFC 7807 problem details. All mutating routes require a valid session and a CSRF check.

- **Auth:** `POST /auth/signup`, `POST /auth/login`, `POST /auth/logout`, `GET /me`, `PATCH /me`
- **Notebooks:** `GET/POST /notebooks`, `GET/PATCH/DELETE /notebooks/{id}`
- **Sources:** `GET /notebooks/{id}/sources`, `POST /notebooks/{id}/sources` (multipart file, or JSON `{type, url|text}`), `GET/DELETE /sources/{id}`, `POST /sources/{id}/summarize`, `GET /sources/{id}/content` (extracted text with page map), `GET /sources/{id}/file`
- **Chat:** `GET/POST /notebooks/{id}/chats`, `GET /chats/{id}/messages`, `POST /chats/{id}/messages` (SSE response)
- **Notes:** `GET/POST /notebooks/{id}/notes`, `GET/PATCH/DELETE /notes/{id}`, `POST /messages/{id}/save-as-note`
- **Highlights:** `GET /sources/{id}/highlights`, `POST /sources/{id}/highlights`, `PATCH/DELETE /highlights/{id}`
- **Outputs:** `GET /notebooks/{id}/outputs`, `POST /notebooks/{id}/outputs` (kind, language, source_ids), `GET/DELETE /outputs/{id}`
- **Providers:** `GET/POST /connections`, `DELETE /connections/{id}`, `POST /connections/{id}/test`, `GET /connections/{id}/models`, `GET /connections/openrouter/start`, `GET /connections/openrouter/callback`, `GET /connections/chatgpt/start`, `GET /connections/chatgpt/callback` (feature flagged), `GET /usage/today`
- **On-device path support:** `POST /notebooks/{id}/retrieve` (returns the assembled prompt context and citation map for a question, used when the model runs in the browser) and `POST /chats/{id}/messages/client` (saves a user and assistant message pair produced in the browser)
- **Ops:** `GET /healthz`, `GET /readyz`

Chat SSE events: `event: token` (`{text}`), `event: citations` (`{items:[{n, chunk_id, source_id, page, quote}]}`), `event: done` (`{message_id, tokens_in, tokens_out}`), `event: error` (`{code, message}`).

---

## 6. Phases

### Phase 0: Scaffold and tooling (M)

**Goal:** an empty but fully wired repo that builds, tests, and runs locally with one command.

- [x] Create the repo layout from section 3. Add `LICENSE` (AGPL-3.0 full text), `README.md` (what it is, quickstart), `CONTRIBUTING.md` (states a CLA is required before outside PRs are merged), `.gitignore`, `.editorconfig`.
- [x] `go mod init`, add chi, pgx, sqlc, goose, River, oapi-codegen, testify, testcontainers-go.
- [x] `docker-compose.yml`: `postgres` (image with pgvector), `api`, `worker`, `sidecar`, `web` (dev). Healthchecks and a named volume for blobs.
- [x] `Makefile` targets: `up`, `down`, `migrate`, `sqlc`, `gen` (oapi-codegen + openapi-typescript), `test`, `lint`, `fmt`.
- [x] `.env.example` with every variable (section 11).
- [x] CI (`.github/workflows/ci.yml`): Go lint (`golangci-lint`) and test, sidecar `pytest`, web lint, typecheck and test, and a **drift check** (`make gen sqlc` then `git diff --exit-code`).
- [x] SPDX header lint script.
- [x] `pagr serve` prints "hello" on `/healthz`.

**Acceptance:** `make up` starts all containers; `curl /healthz` returns 200; CI is green on an empty PR.

### Phase 1: Database and backend foundation (M)

- [x] Config package: parse env, fail fast with clear errors.
- [x] goose migrations `0001` to `0006` creating every table in section 4 (enable `vector`, `citext`, `pgcrypto` extensions; River migrations run through its migrator).
- [x] sqlc config and query files for each table (CRUD plus the specific queries needed later).
- [x] `httpapi` skeleton: chi router, middleware (request ID, structured logging, panic recovery, timeouts, CORS for dev origin only), RFC 7807 error helper.
- [x] Draft `openapi.yaml` for auth and notebooks. Generate the Go server interface and wire it up.
- [x] `BlobStore` interface and local-disk implementation with tests.
- [x] `events.Log(ctx, userID, notebookID, type, payload)` helper.
- [x] Integration test harness using testcontainers (starts Postgres with pgvector, runs migrations).

**Acceptance:** migrations apply from scratch and roll back; a test inserts and reads a row for every table; OpenAPI codegen is reproducible.

### Phase 2: Auth, notebooks, and the permission core (M)

- [x] Signup and login with argon2id (memory 64 MiB, iterations 3, parallelism 2; make configurable). Email normalized to lowercase.
- [x] Sessions: random 32-byte token in an `HttpOnly; Secure; SameSite=Lax` cookie; store only the SHA-256 hash; 30-day sliding expiry; logout deletes the row.
- [x] CSRF: require a custom header (`X-Pagr-CSRF`) on all mutating requests plus `Origin` check.
- [x] Rate limiting on auth endpoints (per IP and per email).
- [x] `access.Can(ctx, userID, notebookID, action)` with actions: `view`, `use`, `edit_notes`, `add_source`, `generate`, `manage_access`. Matrix:

| Action | owner | member | recipient |
|---|---|---|---|
| view, use | yes | yes | yes |
| edit_notes, add_source, generate | yes | yes | no |
| manage_access | yes | no | no |

- [x] Notebook CRUD. Creating a notebook inserts the `owner` row in `notebook_access` in the same transaction. Listing returns only notebooks the user can `view`.
- [x] Notebook fields: `title`, `instructions` (validated length), `output_language`.
- [x] Tests: every endpoint rejects unauthenticated, non-members get 404 (not 403) on notebooks they cannot see, table-driven tests for `Can`.

**Acceptance:** two users cannot see each other's notebooks; the permission matrix is covered by tests; password hashes never appear in logs or responses.

### Phase 3: Provider layer and credentials (L)

Read `docs/AI_INTEGRATION_PLAN.md` sections 4, 5.2 to 5.5, 6 and 7 first. This phase builds the **server-side** provider layer. The browser-side on-device provider is Phase 11A.

- [x] Define in `providers/`:

```go
type Provider interface {
    Kind() ProviderKind
    Capabilities() Capabilities
    Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
    Complete(ctx context.Context, req ChatRequest) (*Completion, error) // non-streaming, for generation
    ListModels(ctx context.Context) ([]Model, error)
}
type Capabilities struct { Streaming, JSONSchema, ModelList, Free bool; MaxContext int }
type ChatRequest struct { Model string; System string; Messages []Message; MaxTokens int; Temperature *float32; JSONSchema json.RawMessage }
```

- [x] `ProviderKind` / adapters: `openai_chat`, `openai_responses`, `anthropic`, and reserved `on_device` and `local_endpoint` (browser side) and `cli_bridge` (desktop only, not implemented).
- [x] Adapter 1: **`openai_chat`** (configurable `base_url`, headers, model). Used for OpenRouter, Meta, and personal API keys. Streams via SSE. Maps errors (401, 402, 403, 429, 5xx) to typed errors (`auth_failed`, `no_credits`, `region_blocked`, `rate_limited`, `upstream_error`). Honors `Retry-After`.
- [x] Preset for **Meta Muse Spark**: base URL `https://api.meta.ai/v1`, bearer key, model id fetched from the model list (it was `muse-spark-1.1` at research time). Preview API; verify region availability and pricing before launch.
- [x] Adapter 2: **`openai_responses`** for ChatGPT plan usage (Responses API with a bearer access token, `store: false`, `stream: true`, process the stream through `response.completed`). Strip parameters and tools the preview rejects (VERIFY the "Preview limitations" page).
- [x] Adapter 3: **`anthropic`** (Messages API, streaming), for personal API keys only.
- [x] Credential crypto: AES-256-GCM, master key from `PAGR_MASTER_KEY` (32 bytes, base64), fresh random nonce per record, a key id per record for rotation. Never log or return credentials. Add a scrubbing logger and a test that greps logs for secrets.
- [x] `ConnectionService`: create (API key, Meta key), list (masked label plus last 4 characters), delete, test (`ListModels`), resolve (`user + connection id` to a ready `Provider`, checking ownership).
- [x] **OpenRouter OAuth (PKCE)** exactly as in `AI_INTEGRATION_PLAN.md` section 5.3: generate `code_verifier` and `state`, store them server-side for 10 minutes, redirect to `https://openrouter.ai/auth` with `callback_url`, `code_challenge`, `code_challenge_method=S256`, `state` and `key_label`; on callback verify `state`, `POST https://openrouter.ai/api/v1/auth/keys` with the code and verifier, encrypt and store the returned key.
- [x] **Sign in with ChatGPT** (ChatGPT plan usage) behind `PAGR_CHATGPT_SIWC_ENABLED`, following `AI_INTEGRATION_PLAN.md` section 5.2: persistent host id, `dynamic_agent_client` first registration with `agent_name_hint=PAGR`, PKCE, scopes `openid profile email offline_access resource.invoke chatgpt.tokens.use.direct`, resource `https://api.openai.com/v1`, ID token validation against OpenAI's JWKS, save the **issued** client id, encrypted token storage, refresh with a per-connection lock. Open-source and self-hosted use is allowed now; the hosted site needs OpenAI's approval, so the hosted button shows "Coming soon" until the flag is enabled.
- [x] SSRF protection for user-supplied base URLs (resolve DNS first, block private, loopback, link-local and metadata ranges, https only for remote hosts, re-check after redirects, timeouts and size caps).
- [x] Usage tracking: every provider call writes an `events` row (`provider_call`: model, tokens, status). `GET /usage/today` returns counts.
- [x] Mock provider for tests (deterministic streaming) and recorded-HTTP fixtures per adapter.

**Acceptance:** the shared provider contract suite passes for every adapter; stored credentials are unreadable in the DB and absent from logs; the OpenRouter flow works end to end with a real account in a manual test; the ChatGPT flow works end to end against a real account in a self-host test; SSRF tests pass.

### Phase 4: Sidecar and ingestion pipeline (L)

**Sidecar (Python, FastAPI):**

- [x] `POST /extract/pdf` (file) returns `{pages:[{page, text}], page_count}` using PyMuPDF. If a PDF has almost no extractable text, return error `scanned_pdf_unsupported` (OCR is post-MVP).
- [x] `POST /extract/url` (url) fetches with a 15s timeout and a 10 MB cap, extracts main article text (e.g., `trafilatura`). **SSRF protection:** resolve DNS first, reject private, loopback, link-local and metadata IP ranges, re-check after redirects, limit redirects to 3, allow only http(s).
- [x] `POST /extract/youtube` (url) fetches captions via `yt-dlp` (manual captions preferred, auto captions fallback) and returns timestamped text. Error `no_captions` when none exist.
- [x] `POST /embed` (`{texts:[...]}`) returns 384-dim vectors using a small multilingual model through `fastembed` (for example `paraphrase-multilingual-MiniLM-L12-v2`; confirm availability, and record the exact model id returned in the response). Batch size cap. Model loaded once at startup.
- [x] `GET /healthz`. Internal network only; shared-secret header between the Go app and the sidecar.
- [x] `pytest` coverage for each endpoint, including SSRF rejection cases.

**Go ingestion:**

- [x] `POST /notebooks/{id}/sources`: validate type, size (PDF max 25 MB, text max 500k chars), `Can(add_source)`. Store the file via `BlobStore`, insert `sources` row `queued`, enqueue River job `IngestSource`. Return 202 with the source.
- [x] `IngestSource` worker: set `processing`, call the sidecar to extract, **chunk**, embed in batches, insert chunks, set `ready`. On failure set `failed` with a user-readable `error`. Retries: 3 attempts with backoff; non-retryable errors (`scanned_pdf_unsupported`, `no_captions`, 4xx) fail immediately.
- [x] **Chunking:** about 800 tokens (approximate by characters, 3,200) with 15% overlap, splitting on paragraph then sentence boundaries. Store `page`, `char_start`, `char_end` relative to the source's extracted text so citations and highlights can anchor back.
- [x] Store the full extracted text (per page) as a blob so `GET /sources/{id}/content` can serve the reader view.
- [x] Source deletion removes chunks, blobs, and highlights.
- [x] Per-source summary and key topics: `POST /sources/{id}/summarize` enqueues `SummarizeSource` (one provider call returning JSON `{summary, key_topics[]}` in the notebook's output language). Setting `auto_summarize` (per user, default off) triggers it automatically after ingestion.
- [x] Event logging: `source_added`, `source_ready`, `source_failed`.

**Acceptance:** upload a sample PDF, URL, pasted text, and a captioned YouTube link; each reaches `ready` with chunks and embeddings; failure cases show clear messages; deleting a source cleans up everything.

### Phase 5: Retrieval and cited chat (L)

- [x] **Hybrid retrieval** in `retrieval/`: given `notebook_id`, selected `source_ids`, query text:
  1. Embed the query (sidecar).
  2. Vector search: top 30 by cosine distance, restricted to the selected sources.
  3. Full-text search: top 30 by `ts_rank_cd` using `websearch_to_tsquery`.
  4. Merge with **Reciprocal Rank Fusion** (`score = sum(1 / (60 + rank))`) and keep the top 8.
  5. Return chunks with source title, page, and offsets.
- [x] **Prompt assembly** (`chat/prompt.go`):
  - System: role and rules (see Appendix A), the notebook's `instructions`, output language, today's date.
  - Context: numbered blocks `[1]..[k]` containing the chunk text and its source title and page.
  - If a `selection` is attached (specific replying), include it first as "The user is asking about this passage" and give it priority.
  - History: last 10 turns (token-budgeted).
- [x] `POST /chats/{id}/messages` streams SSE: forward `token` events; parse `[n]` markers from the output; emit a `citations` event mapping `n` to chunk and source; persist the assistant message with `citations` and token counts; emit `done`.
- [x] **Web cross-reference** (`websearch/`, injectable `Searcher`; default no-key DuckDuckGo HTML, fixed host, timeout + result cap, no user-supplied URL is ever fetched): when relevant source chunks exist, answer from them with `[n]` citations AND cross-check against web results cited as `[Wn]` (title + URL), flagging conflicts explicitly with the sources primary. When no relevant source info exists (all scores below the configurable threshold, or zero enabled/ready selected sources), answer from web search instead of flat-refusing, labelled `from_web` / not-from-sources. If web search fails or returns nothing, degrade honestly: grounded answers stay sources-only (`web_unavailable`), no-source answers are general knowledge labelled unverified, and `[Wn]` markers are validated so web citations cannot be fabricated. Only the question text is sent to the search provider. `PAGR_WEB_CROSS_REFERENCE=false` disables it and restores the deterministic "sources don't cover this" refusal (below threshold, no provider call) plus general-knowledge zero-sources answers labelled "not from your sources". The answer basis (`sources` / `sources_web_checked` / `from_web` / `general` / `sources_dont_cover`) and web citations persist on the message so labelling survives reload.
- [x] **On-device path:** `POST /notebooks/{id}/retrieve` runs retrieval and returns the assembled prompt context plus the citation map (using a smaller context budget). The browser runs the on-device model, then saves the finished exchange with `POST /chats/{id}/messages/client`. The server never calls a provider for this path.
- [x] Chat titles: derive from the first user message (no extra model call).
- [x] Error handling: map provider errors to friendly SSE `error` events (no credits, rate limited, invalid key, model unavailable) with a code the UI can act on.
- [x] Tests: retrieval ranks a known passage first; RRF merging is deterministic; the prompt contains only selected sources; citations map back to real chunk ids; cancelling the HTTP request cancels the provider call.
- [x] Events: `chat_message_sent`, `chat_answered`.

**Acceptance:** with a real model, asking a question about an uploaded PDF returns a streamed answer with working `[n]` citations that resolve to the right passages; toggling a source off removes it from the context.

### Phase 6: Frontend foundation and PWA (L)

- [x] Scaffold `/web`: Vite + React + TS (strict), Tailwind, shadcn/ui, React Router, TanStack Query, Zustand, `react-i18next` (English only now, but every string goes through `t()`).
- [x] Generated API client from `openapi.yaml` (`openapi-typescript` + `openapi-fetch`); a wrapper that injects the CSRF header and handles 401 by redirecting to sign in.
- [x] Design tokens: use the PAGR palette (background `#1A0508`, crimson `#C8102E`, off-white `#EDEAE6`, accent gray-white `#D9D5D2`). Light and dark theme support; dark is the default. Keep tokens in one file so the logo and brand can change.
- [x] App shell: top bar, notebook switcher, responsive layout (sidebar becomes a drawer under 768px).
- [x] Auth screens (sign up, sign in) with validation and error states.
- [x] Notebook list screen (create, rename, delete with confirmation, empty state).
- [x] **PWA:** `vite-plugin-pwa` with manifest (name, short name, theme color, icons 192/512/maskable as placeholders), service worker precaching the app shell, runtime caching for static assets only (never cache API responses with user data), update prompt, offline fallback page.
- [x] Global error boundary and toast system. Loading skeletons.
- [ ] Vitest setup and a Playwright smoke test (sign up, create notebook).

**Acceptance:** installable on Chrome and Android; usable at 360px; Lighthouse PWA checks pass; no hard-coded strings.

### Phase 7: Sources and chat UI (L)

- [x] **Notebook workspace layout:** three regions: sources (left), chat (center), notes and outputs (right). On mobile, bottom tab bar switches between Sources, Chat, Notes, Outputs.
- [x] **Sources panel:** add source dialog (drag and drop PDF, URL field, paste text, YouTube link), list with status chips (queued, processing, ready, failed with error text and a retry or delete action), per-source checkbox toggle, "select all", per-source summary and key topics (expandable) with a "Generate summary" button. Poll or subscribe to status updates every 2s while any source is processing.
- [x] **Chat panel:** message list, composer, model badge, streaming render of tokens, **citation chips** `[n]` that open a source viewer scrolled to the cited passage with the passage visibly marked, stop-generation button, regenerate, copy, and "Save as note". Friendly inline errors with action buttons (for example "Connect a model" when no connection exists). **Answer-basis labelling:** web-checked answers, from-web answers, and general/unverified answers are labelled as such (persisted, so labels survive reload), and `[Wn]` web citation chips plus a web-sources list link out to the result URL.
- [x] **Source viewer:** a modal or side panel. PDFs render with PDF.js (text layer enabled). URL, text, and YouTube sources render as clean readable text from `/sources/{id}/content`.
- [x] First-run onboarding: empty states that guide the user (create notebook, add a source, connect a model).
- [ ] Tests: Playwright flow for add source, wait for ready, ask a question (mock provider in the test environment), click a citation.

**Acceptance:** a new user can sign up, create a notebook, add a PDF, connect a model, ask a question, and open a citation, all on a phone-size viewport.

> Status (2026-12-29, `feat/mvp-finish`): verified — backend `go test ./...` on a throwaway pgvector DB and web lint/typecheck/tests/build pass; copy + regenerate added to chat, source polling is 2s. The Playwright flow above is **not** done (no Playwright in the repo yet); the mock-provider flow is covered by backend integration tests and Vitest instead. Real-provider keys were absent, so live provider chat remains unverified; no-connection states are honest.

### Phase 8: Notes (M)

- [x] TipTap editor (headings, bold, italic, lists, links, code, quote). Content stored as ProseMirror JSON plus a `plain_text` copy.
- [x] Notes list per notebook, create from scratch with **no source required**, rename, delete, search by text.
- [x] Autosave with debounce (1s) and a clear "Saved" indicator; handle offline errors without data loss (keep local draft until saved).
- [x] **Save chat response as a note:** `POST /messages/{id}/save-as-note` creates a note containing the answer's formatted text plus its citations as footnote links; store `from_message_id`.
- [x] Keyboard shortcuts for formatting. Accessible labels.
- [x] Events: `note_created`, `note_edited` (debounced, not per keystroke).
- [x] Tests: create, edit, reload persistence, save-from-chat.

**Acceptance:** notes work in a notebook with zero sources; saved chat answers appear as notes with working citation links.

> Status (2026-12-29, `feat/phase-8-notes`, not merged): done — TipTap toolbar (headings/bold/italic/lists/quote/code/code-block/link, Mod-K), 1s autosave with Saved indicator, offline draft in localStorage restored + retried on reconnect (list shows draft), `POST /api/v1/messages/{id}/save-as-note` with formatted answer + source/web citation footnote links and `from_message_id`, `note_created`/`note_edited` events (edited per debounced autosave). Tests: Go unit + Phase 8 integration (zero-source CRUD, save-from-chat, events, 400/404 edges) and Vitest (create/edit/reload, offline draft, search, toolbar, save-as-note client). Citation footnote links open the source viewer via `?tab=sources&source=<id>`. Not yet verified with a real provider key (mock/stored-message shape only).

### Phase 9: Highlighting and specific replying (L)

- [x] **Anchor model** (stored in `highlights.anchor`): `{quote, prefix, suffix, start, end, page}` where `start` and `end` are offsets in the source's extracted text and `quote`, `prefix`, `suffix` allow re-anchoring (W3C text-quote selector style). Resolve by offsets first, fall back to quote with context.
- [x] Selection toolbar in the source viewer: **Highlight** (choose from 5 colors), **Ask** (specific replying), **Save to note**.
- [x] Rendering: overlay marks on the PDF.js text layer and on plain-text views; clicking a highlight opens a small card (change color, add note, delete). Highlights are personal: always filtered by `user_id`.
- [x] Highlights panel: list per source and per notebook, click to jump.
- [x] **Specific replying:** pressing **Ask** attaches the selection (`source_id`, `quote`, anchor) to the composer as a removable chip. The backend places it in the prompt as priority context, and the answer's citations can point at the selection.
- [x] Mobile: long-press selection works; toolbar is touch-friendly.
- [x] Tests: anchor creation and re-anchoring (unit tests with text edits), Playwright test for highlight persistence after reload, test that the selection reaches the prompt.

**Acceptance:** highlights persist across reloads and devices, stay personal, and **Ask** produces an answer about the selected passage.

> Status (2026-12-29, `feat/phase-9-highlighting`, not merged): done — offsets-first anchor resolution with quote/prefix/suffix re-anchoring, 5-color selection toolbar (crimson/amber/violet/sky/orange, no green), text + PDF.js rect rendering per color, click/keyboard highlight card (recolour, note, Ask, Save to note, delete), per-source list and per-notebook Highlights panel (GET /notebooks/{id}/highlights, personal-only, click jumps to viewer + card), Ask carries source_id + quote + anchor to composer chip and backend, selection is citation target [1] in assembled context, mobile selectionchange capture with touch toolbar. Verified: backend go test ./... on pgvector incl. Phase 9 integration (personal notebook list, anchor persisted, foreign source/invalid anchor 400), web lint/typecheck/tests/build, Playwright (cached Chromium) highlight create in amber + note + reload persistence + panel + mobile 360 selection. Not verified: real-provider Ask answer (no key; selection-to-prompt covered by unit/integration tests), PDF rect click in a real PDF (implemented, jsdom cannot render PDF.js), notes-text highlighting (not in Phase 9 plan/spec; landing copy mentions it).

### Phase 10: Generation, outputs, and languages (L)

- [x] **Generators** in `outputs/` as prompt templates plus output schema. Kinds: `summary`, `study_guide`, `faq`, `briefing`. Each takes: selected sources (default: all ready sources), language, optional focus text.
- [x] Context strategy: for small notebooks include the full text; otherwise use a map-reduce style (summarize per source, then combine) with a hard token budget. Always batch into the fewest provider calls possible.
- [x] Output format: Markdown with `[n]` citations plus a citations array (same shape as chat). Study guide sections: key concepts, glossary, review questions (open-ended), things to revisit. FAQ: 8 to 15 Q&As. Briefing: title, executive summary, key points, open questions.
- [x] River job `GenerateOutput` with statuses `queued`, `running`, `ready`, `failed`; UI shows progress and handles retries.
- [x] **Multiple saved outputs per notebook:** each generation creates a new row (never overwrites). "Regenerate" creates a new version linked by `title` and `kind`.
- [x] **Multi-language:** the notebook has a default `output_language`; every generation and chat can override. Language list: start with English, French, Spanish, Portuguese, German, Arabic, Hindi, Chinese, Yoruba, Igbo, Hausa (prompts say "Write in {language}" and keep citation markers unchanged). UI strings are already i18n-ready; add translation files for English now, others later.
- [x] Outputs panel: list, open in a reader view with citation chips, copy as Markdown, delete, "Save to notes".
- [x] Permission: `generate` only for owner and member. Generation runs on the triggering user's connection.
- [x] Events: `output_generated`.
- [x] Tests: schema validation of outputs, language injected into the prompt, multiple outputs coexist.

**Acceptance:** from a notebook with two sources, the user can generate each of the four output kinds in two different languages, and all are saved and viewable.

> Status (2026-12-29, `feat/phase-10`, not merged): done — generators in `backend/internal/outputs` (Appendix B templates, per-kind schema validation counting structure so localized headings pass, full-text single call for small notebooks and map-reduce per source over an 8000-token hard budget otherwise), River `GenerateOutput` job (queued/running/ready/failed, 3 attempts, error kept for UI retry; connection/model/ready-sources validated before enqueue so 422s persist nothing), regenerate as a new version linked by title+kind, retry endpoint for failed rows, notebook `output_language` default with per-generation and per-chat overrides across the 11 launch languages ("Write in {language}", markers unchanged; English i18n file already existed, new strings added), outputs panel with language/focus controls, polling progress, reader with citation chips, copy Markdown, delete, Save to notes, `generate` owner+member only on the triggering user's connection, `output_generated` events. Verified: backend `go test ./...` 171 pass on throwaway pgvector incl. Phase 10 acceptance (2 sources, 4 kinds x 2 languages all ready/viewable/coexisting, recipient 403, member on own connection, failure -> failed -> retry -> ready, chat language override in prompt), web lint (0 errors) / typecheck / 78 tests / build, live stack screenshots desktop + mobile 360 (queued job on a fake-key connection failed honestly after retries with a scrubbed error). Not verified: real provider key generation in any language (mock provider only), on-device generation quality per language.

### Phase 11: Launch choice, AI connection UI, and per-notebook instructions (L)

- [x] **Two-path launch screen** (shown after first sign-up, and at sign-in whenever the user has no working connection; reopenable from Settings; never blocks the app, with a "Decide later" link and a banner):
  - Card 1: **"Use the model on this device."** Copy: runs on your phone or computer, no account, no cost, model runs on this device (retrieval/saving still need the server), simpler answers. Never use the words "local model". Shows the device check result (good, limited, unsupported) and disables the primary button when unsupported.
  - Card 2: **"Bring your own AI."** Copy: sign in, or paste an API key from a provider you already use. (Superseded by the provider-selector follow-up below: one BYO action into Connect, then sign-in vs API-key provider dropdown.) A "More options" disclosure for a personal API key and a custom or local endpoint.
  - Availability badges: ChatGPT shows "Coming soon" when its flag is off; Meta shows "Preview".
  - Copy deck and states are in `AI_INTEGRATION_PLAN.md` sections 2 and 10.
- [x] **Meta key screen:** short guide, paste field, Test button, masked storage, honest note about preview, region limits, and charges after free credits.
- [x] **ChatGPT button:** "Continue with ChatGPT" with approved branding, plain explanation ("Uses your ChatGPT plan. PAGR can't see your ChatGPT chats."), link to ChatGPT usage settings, Disconnect.
- [x] **OpenRouter button:** starts the PKCE flow, shows a notice on free models ("may keep or learn from what you send").
- [x] **Connections settings:** list (masked), set default, test, reconnect, remove.
- [x] **Consent card** the first time each provider is used, naming where the text goes.
- [x] **Model picker** in the chat composer and generation dialog (searchable, free badge, remembers the last choice per notebook). The on-device model appears as "This device".
- [x] **Usage meter** and friendly error actions: reconnect, add credits, wait, choose another model, switch connection (never an automatic switch).
- [x] **Per-notebook instructions:** settings panel (textarea, 2000 characters, examples). Applied to chat and generation prompts.
- [x] Notebook output language dropdown. `auto_summarize` user setting with a request-usage warning.
- [x] Tests: connection creation and masking, launch screen shows only when no working connection exists, ChatGPT button hidden or "Coming soon" per flag, instructions appear in the prompt.

> Status (2026-12-29, `feat/phase-11`, not merged): done — launch screen now runs the device check (good/limited/unsupported, primary button disabled when unsupported, "Set up (may be slow)" when limited) with three large BYO buttons (Continue with ChatGPT + Coming soon/Preview badge per flag, Sign in with OpenRouter, Use Meta (Muse Spark) + Preview) and a More options disclosure to Advanced; Connect page anchors (#meta/#advanced/#sign-in, Advanced auto-opens), Meta numbered guide, ChatGPT usage-settings link, connections list set-as-default + Default badge + reconnect (ChatGPT/OpenRouter/Meta/personal key) alongside masked/test/remove, one-time consent card per provider kind naming the destination before sign-in/key submit (persisted), shared searchable ModelPicker in chat composer and Studio generation (free badge, "This device", local endpoint, other connections, remembered per notebook), friendly provider-error actions in chat (reconnect/add credits/wait/choose another, never auto-switch) and switch/reconnect link on failed outputs, notebook Settings panel (instructions textarea 2000 + examples + count, output-language dropdown, saved via PATCH; instructions already applied to chat and generation prompts), `auto_summarize` exposed on `GET/PATCH /me` with a Connect-page toggle and request-usage warning. Verified: backend `go test ./...` on throwaway pgvector (295 test/subtest runs incl. Phase 11 auto_summarize round-trip + instructions in generation prompt), web lint (0 errors, 2 pre-existing warnings) / typecheck / 82 tests / build, live-stack screenshots desktop + mobile 360. Not verified: real ChatGPT/OpenRouter OAuth end to end and real Meta/personal keys (no keys/accounts available — flows are the Phase 3 server flows behind these buttons), on-device model setup/answers (Phase 11A), instructions visibly changing a real model's answers (mock/prompt-level only).

> Provider selector follow-up (2026-12-29, `feat/phase-11`, not merged; pre-change snapshot tag `snapshot/phase11-pre-provider-selector` at `dbd993e`): launch is now the two first choices only (on this device vs bring your own AI). Connect steps through BYO sign-in (ChatGPT/OpenRouter, limited) vs API key; the API-key path is a provider dropdown (NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom OpenAI-compatible endpoint) -> paste key -> model dropdown from the provider `/models` list, with a typed model id fallback. Named presets are server-pinned (`provider` field on create; client adapter/base_url that disagrees is rejected, custom keeps SSRF validation), keys stay encrypted/masked, consent is per provider. Real provider keys not verified (none available). Anthropic (native Messages adapter, server-pinned `https://api.anthropic.com/v1`) and DeepSeek (OpenAI-compatible, server-pinned `https://api.deepseek.com`) presets were added to the same dropdown on 2026-12-29, bringing it to eight entries including Custom; both follow the same consent, encrypted/masked key, test-via-`/models`, model-dropdown/typed-fallback flow, and their real keys are likewise unverified.

> Settings-left follow-up (2026-12-30, `feat/phase-11`, not merged): notebook Settings (instructions + output language) moved from the right Studio/Notes/Highlights sidebar to a Sources/Settings tab pair in the left sources sidebar (mobile: under the Sources tab, `?tab=settings` deep-links it); the chat composer's answer-language selector and Studio's per-generation language selector are removed, so output language is set only in Settings and chat/generation (incl. on-device) send the notebook `output_language`; the duplicate Create-note button in the left sources panel is removed (notes stay in the right pane; Add sources is full-width). Verified: web lint (0 errors, 2 pre-existing warnings) / typecheck / 85 tests / build, live-stack screenshots desktop 1440 + mobile 390. Backend untouched (its language-override API remains, unused by the web UI).

> Firefox on-device follow-up (2026-12-30, `feat/phase-11`, not merged): Firefox stable on Linux has no WebGPU by default and WebLLM is WebGPU-only, so on-device setup told Firefox users to switch browsers. No WebGPU/adapter now classifies `limited` (reason `wasm`) with a single WASM/CPU fallback model (SmolLM2 360M Instruct q4, about 388 MB, `@huggingface/transformers` in its own worker, distinct stored id, WebGPU tiers still preferred and unaffected); only storage too low is unsupported. Launch/panel copy says plainly it runs on the processor and answers will be slower and simpler, size up front, one model choice; download progress/cancel/warm-up/ready/remove work on the fallback and chat/outputs paths are unchanged. Verified: web lint (0 errors, 2 pre-existing warnings) / typecheck / tests / build (fallback chunk and ONNX WASM out of main bundle and PWA precache), plus real Zen 1.28b (Firefox 162, Linux, no WebGPU, separate headless profile, live profile untouched): launch and Connect panel offered processor setup, download + warm-up reached Ready, cached reload stayed Ready, short answer streamed. Not verified: idle-machine/phone generation speed, Safari-before-26 fallback, WebGPU tier regression on a WebGPU browser.

**Acceptance:** a new user sees the two-path choice; connects ChatGPT (where enabled) or OpenRouter in two clicks, or sets up the on-device model; a technical user can add a key under More options; instructions visibly change answers.

### Phase 11A: On-device model (L)

Read `AI_INTEGRATION_PLAN.md` section 5.1 first. Goal: the default path. A small model runs inside the user's browser or installed PWA on their own device, with no server cost.

- [x] Add `@mlc-ai/web-llm`. Run the engine in a **dedicated Web Worker**. Wrap it in the TypeScript `BrowserProvider` interface (streaming tokens, abort via `AbortSignal`, same contract tests as server providers).
- [x] **Model config file** (`web/src/config/ondevice-models.ts`) with tiers S, M, L, each with model id, approximate download size, minimum memory and context length. Verify ids, sizes and licenses against the current WebLLM model list. No ids in code paths.
- [x] **Device check:** WebGPU present, adapter available, memory estimate, free storage, optional timing benchmark. Classify as `good`, `limited` or `unsupported`; pick a tier. No WebGPU or no adapter (Firefox on Linux, where WebGPU is not on by default and WebLLM has no non-WebGPU path) is `limited` with the WASM/CPU fallback model (SmolLM2 360M Instruct q4, about 388 MB, `@huggingface/transformers` in a worker), not unsupported; only storage under the download plus headroom is unsupported. Log results to `events` (`ondevice_check`) for tuning. Treat iPhones as `limited` by default because of per-tab memory limits, and retry with a smaller tier if the page is killed.
- [x] **Download manager:** show size first, recommend Wi-Fi, progress bar, pause and resume where possible, retry, persistent storage request, "Remove downloaded model" in Settings, storage-low warning. Warm-up generation after download.
- [x] **Small-model prompting:** top 3 to 4 chunks, trimmed; strict grounded instructions with `[n]` citations; low temperature; max output length. Long outputs (study guide, briefing) are generated per section and stitched in the browser, then saved through the outputs API.
- [x] Use the on-device flow of Phase 5 (`/retrieve` then `/messages/client`) and the outputs API for generation results.
- [x] Battery and heat: pause when the tab is hidden for long; warn on low battery where the Battery API exists. Be honest in the UI that answers on this path are simpler and some languages are best effort.
- [ ] Test matrix: recent Chrome on Android, Safari 26 on iPhone, one low-end Android phone (fallback path), Chrome on desktop, Firefox on Linux (processor fallback: setup offered, download, warm-up, cited answer, remove).
- [ ] Tests: device classification with mocked capabilities, provider contract tests, Playwright with a mocked engine.

**Acceptance:** on a supported phone, a user with no accounts can add a source, ask a question, and get a streamed answer with citations from the on-device model; in Firefox on Linux the same journey works via the slower processor fallback; only a device that cannot hold the download steers cleanly to bring-your-own.

### Phase 12: Hardening (L)

- [x] **Security review:**
  - Authorization tests for every route (matrix test: each endpoint x each role x allowed or denied).
  - SSRF tests on URL ingestion; file type sniffing for uploads (check magic bytes, not just extensions); decompression and size limits.
  - Response headers: CSP, `X-Content-Type-Options`, `Referrer-Policy`, `Permissions-Policy`; HSTS in production.
  - Sanitize rendered Markdown and notes (no raw HTML injection); safe link handling.
  - Secrets: confirm credentials never appear in logs, errors, or events.
  - Dependency scanning (`govulncheck`, `pip-audit`, `npm audit`) in CI.
- [x] **Rate limiting:** per user for chat and generation; per IP for auth and ingestion.
- [x] **Resilience:** request timeouts, provider call timeouts with cancellation, graceful shutdown for API and worker, River job timeouts, stuck-job cleanup, idempotent ingestion.
- [x] **Data lifecycle:** account deletion endpoint that removes all user data (notebooks owned, sources, blobs, connections, events); data export endpoint (JSON of notebooks, notes, highlights, outputs).
- [ ] **Observability:** structured logs with request and job IDs, `/readyz` checks Postgres, sidecar, and blob store; basic metrics endpoint (optional); error reporting hook.
- [x] **Performance:** index review with `EXPLAIN` on retrieval queries; load test chat and ingestion at small scale; pagination on all list endpoints; cache static assets.
- [x] **Accessibility and UX pass:** keyboard navigation, focus states, color contrast (WCAG AA), reduced motion, screen-reader labels on citation chips and highlight controls, empty and error states everywhere.
- [x] **Backups:** documented `pg_dump` schedule and restore test.

**Acceptance:** the authorization matrix test passes; CI scanners are clean; a restore from backup works; Lighthouse accessibility score is 90 or higher.

> Status (2026-12-30, `feat/phase-12`, not merged): hardening chunks A–D are committed on this branch, plus chunk E (this close-out: `web/public/robots.txt`, the documented pip-audit pillow exception in CI/Makefile, and these docs). Measured evidence (reviewer runs, 2026-12-30): the authorization matrix integration test PASSes against real pgvector Postgres, as do the Phase 12 pagination/export/delete integration tests; full backend `go test ./...` PASSes and `go vet` is clean. Web: 103/103 tests, lint 0 errors (2 pre-existing warnings), typecheck + build + PWA pass. Sidecar: 51 passed, 1 skipped. The matrix found a real bug, fixed in `0481066`: client output save without `source_ids` 500'd (nil slice -> NULL into NOT NULL column). `scripts/restore-test.sh` run live in container mode PASSes (marker + vector extension survived). `/readyz` live on the dev stack: `{"status":"ok","checks":{"blobs":"ok","database":"ok","sidecar":"ok"}}`. EXPLAIN and small-load measurements are in `docs/PERFORMANCE.md` (synthetic/dev only). Lighthouse (production build preview, headless Chromium): mobile performance 87, accessibility 97, best-practices 96, SEO 92; desktop performance 100, accessibility 97, best-practices 96, SEO 92. Remaining Lighthouse fails recorded then: some landing small-text contrast (crimson on dark), robots.txt missing (fixed in chunk E), WebGL console error in headless (particles), missing sourcemaps.
>
> Acceptance, criterion by criterion: (1) authorization matrix test passes — **PASS** (above). (2) CI scanners are clean — **PARTIAL, with a precise caveat**: govulncheck is clean; `npm audit --audit-level=high` passes after the vite/vitest patch bumps + tinypool/parse5 overrides (12 moderate advisories remain, all in dev tooling); pip-audit finds pillow 13.0.0 CVE-2026-137940, transitive via fastembed, and no fix version exists (13.0.0 is latest, checked 2026-12-30), so the pip-audit job passes only with the documented `--ignore-vuln CVE-2026-137940` exception added in chunk E — scanners are therefore not clean unqualified. (3) a restore from backup works — **PASS** (restore test above). (4) Lighthouse accessibility score is 90 or higher — **PASS** (97 mobile and desktop, despite the remaining landing contrast items below).
>
> Honest gaps (why Observability, Performance, and Accessibility above stay unticked): the pip-audit pillow exception (remove the ignore as soon as a fixed pillow ships; nothing else is ignored); 12 moderate npm advisories remain (dev tooling); some landing small-text contrast items remain (crimson on dark) even though accessibility scores 97; chat/ingestion load with a real provider was NOT run (only the small dev-stack sanity load in `docs/PERFORMANCE.md`); pagination is implemented on the list endpoints but slices in-handler (SQL `LIMIT` deferred — see `docs/PERFORMANCE.md`), and lists beyond the first 200 are reachable via "Load more" only on notebooks and sources, not yet on the other list views; the metrics endpoint was not added (it was optional in this plan) and there is no dedicated error-reporting hook — error reporting is the structured (`slog` JSON) logs only, with request IDs and panic-recovery logging; real provider keys/OAuth are still unverified (pre-existing, see Phase 11 status).

### Phase 13: Deployment and release (M)

- [x] `docker-compose.prod.yml`: Caddy (automatic HTTPS), api, worker, sidecar, postgres, blob volume or S3. Non-root containers, read-only filesystems where possible, resource limits, restart policies.
- [x] Production env documentation: required secrets, how to generate `PAGR_MASTER_KEY`, domain configuration, OpenRouter callback URL.
- [x] Database migration on deploy (`pagr migrate`), zero-downtime notes.
- [x] README: self-hosting guide in 10 steps; screenshots placeholder.
- [x] Legal basics: Terms and Privacy pages (placeholders for the owner to finalize), cookie notice if needed, AGPL source link in the footer (AGPL requires offering source to network users).
- [ ] Contribution setup: CLA Assistant configured, issue and PR templates, `CODE_OF_CONDUCT.md`.
- [ ] Release checklist (below) and tag `v0.1.0`.

**Acceptance:** a fresh server can run the whole stack from the README in under 30 minutes; the release checklist passes.

> Status (2026-12-31): hosted deployment DONE — alpha live at
> https://pagr.boxd.sh on a separate boxd machine (2 vCPU / 8 GiB,
> auto-suspend/hibernate off, everything including frontend on the
> one host behind boxd HTTPS; `deploy/docker-compose.boxd.yml` +
> auto-deploy timer redeploy `main` within ~2 minutes, health-checked).
> Production secrets live only in `deploy/.env.prod` on that VM
> (chmod 600, never printed); a secure off-VM master-key backup is
> still outstanding. OpenRouter sign-in verified in production;
> ChatGPT stays Coming soon pending OpenAI approval. Still open from
> this phase: CLA Assistant/templates/`CODE_OF_CONDUCT.md`, the
> `v0.1.0` tag, custom domain, and a clean-machine self-host run
> timed against the README.
>
> Audit addendum (2026-12-31, shipped live): route code-splitting
> (landing bundle 1,094KB → 470KB), SQL pagination (LIMIT/OFFSET in
> sqlc queries — supersedes the Phase 12 note about in-handler
> slicing), HNSW-first vector search, ingest caps/timeouts (25 MB
> file, 5M extracted chars / 5,000 pages, 15 min ingest, nested
> extract/embed budgets, dedicated converter service for legacy
> formats), modal focus traps, lazy Notes/Tiptap, PWA self-update
> hourly/on focus, floating header with settings/account dropdowns,
> theme follow-device, custom dropdowns, chat Markdown rendering,
> compact citations, and citation-click scroll with no
> auto-highlight (only user highlights show).

---

## 7. AI integration summary

Full detail lives in `docs/AI_INTEGRATION_PLAN.md`. Summary:

**Launch**

1. **On-device model (default).** WebGPU in a Web Worker where available, WASM/CPU fallback worker otherwise (Firefox on Linux); no account, no cost (Phase 11A).
2. **Bring your own AI:** Continue with ChatGPT (official Sign in with ChatGPT plan usage; open-source and self-hosted now, hosted site after OpenAI approval), Sign in with OpenRouter (OAuth PKCE), Meta Muse Spark (API key, public preview).
3. **Advanced:** personal API key for any provider; custom or local endpoint called from the browser.

**Not supported:** Claude and Gemini consumer-subscription logins (providers prohibit third-party use).

**Desktop only, later:** T3 Code style CLI bridge. The `cli_bridge` provider kind is reserved. Do not implement it now.

**Cost principle:** PAGR never pays for users' model usage, and the aim is that users spend nothing. A hosted default model is deferred until premium revenue can fund it.

---

## 8. Testing strategy

| Level | Tools | What is covered |
|---|---|---|
| Unit | `testing`, `testify`, Vitest, `pytest` | Chunking, RRF, anchors, permission matrix, crypto, prompt assembly |
| Integration | `testcontainers-go` | Migrations, sqlc queries, ingestion with a stub sidecar, retrieval on real pgvector, auth flows |
| Contract | OpenAPI validation | Handlers match the spec; generated clients compile |
| Provider | recorded HTTP fixtures plus a mock provider | Streaming, error mapping, cancellation |
| E2E | Playwright (mobile and desktop viewports) | Sign up, notebook, source, chat with citation, note, highlight, generate, connect model |
| Security | authorization matrix test, SSRF tests, scanners | Every route x every role |

Rules: no real provider calls in CI; deterministic mock provider; tests must pass from a clean database.

---

## 9. Release checklist (MVP "done")

- [x] All phases 0 to 13 (including 11A) built, merged, and deployed to alpha (verification leftovers below stay open)
- [ ] A new user can complete the full journey on a phone: sign up, pick the on-device model or connect ChatGPT or OpenRouter, create a notebook, add a PDF and a URL, ask a cited question, highlight and ask about a passage, write a manual note, save a chat answer as a note, generate a study guide in another language, install the PWA
- [x] No feature from section 1.2 leaked in
- [x] Authorization matrix, SSRF, and secret-leak tests pass
- [x] Credentials verified encrypted at rest and absent from logs
- [ ] AGPL license, SPDX headers, source link in footer, CLA configured
- [ ] README self-hosting guide verified on a clean machine
- [x] Backup and restore verified
- [x] Known limitations documented (no OCR, no group features, free-tier rate limits)

---

## 10. After the MVP (backlog, in rough order)

1. **Camera capture + voice/mic capture (important, SPEC 4.8 / FRONTEND_PLAN F10):** photo notes/sources with sidecar OCR, voice notes/dictation with transcription, editable review before save, originals kept attached
2. Flashcards and quizzes, then voice quizzes
3. Source discovery and Deep Research; mind maps; data tables; slide decks; reports; infographics
4. MCP server and chat-export import
5. Groups UI, link and invite sharing, real-time note sync (Yjs), shared outputs
6. Adaptive study (user chooses scheduling or content adaptation)
7. Enhanced diagrams
8. Premium: editing a notebook shared to you as a non-member
9. T3 Code style CLI bridge, desktop only (section 7)
10. Native Android (Kotlin client generated from the OpenAPI spec), then desktop
11. OCR for scanned PDFs
12. Notebook migration/import from Gemini Notebook (brainstorm next)
13. Hosted default AI option paid for by the operator, so Pagr is not purely BYOK (later; premium-funded)
14. Verification backlog: real keys per provider preset, real Ollama endpoint, relevance-threshold tuning, real-device on-device timing, full physical-phone PWA journey
15. Public-launch leftovers: custom domain/DNS, secure master-key backup, Terms/Privacy operator review, CLA/templates/Code of Conduct, `v0.1.0` tag

**Ready next (not started):** post-MVP features in the order above,
starting with camera + voice capture (F10), and mobile beyond the
PWA — native Android (Kotlin) after launch, PWA remains for Apple.
Do not start these without the owner's go-ahead.

---

## 11. Environment variables (`.env.example`)

```
PAGR_ENV=dev
PAGR_HTTP_ADDR=:8080
PAGR_BASE_URL=http://localhost:5173
PAGR_DATABASE_URL=postgres://pagr:pagr@postgres:5432/pagr?sslmode=disable
PAGR_MASTER_KEY=            # 32 bytes, base64. Generate: openssl rand -base64 32
PAGR_SESSION_COOKIE_NAME=pagr_session
PAGR_SIDECAR_URL=http://sidecar:8000
PAGR_SIDECAR_SECRET=        # shared secret for sidecar calls
PAGR_BLOB_DRIVER=local      # local | s3
PAGR_BLOB_PATH=/data/blobs
PAGR_S3_ENDPOINT= PAGR_S3_BUCKET= PAGR_S3_ACCESS_KEY= PAGR_S3_SECRET_KEY=
PAGR_MAX_PDF_MB=25   # per-file upload cap (all document formats)
PAGR_OPENROUTER_CALLBACK_URL=http://localhost:5173/settings/connections/openrouter
PAGR_CHATGPT_SIWC_ENABLED=false   # true for self-host, or after OpenAI approval for the hosted site
PAGR_CHATGPT_CALLBACK_URL=http://localhost:5173/settings/connections/chatgpt
PAGR_CHATGPT_HOST_ID=             # stable per deployment (urn:uuid:...), generate once and keep
PAGR_META_BASE_URL=https://api.meta.ai/v1
FEATURE_ONDEVICE=true
FEATURE_META=true
FEATURE_ADVANCED_ENDPOINTS=true
PAGR_RETRIEVAL_MIN_SCORE=0.02
PAGR_WEB_CROSS_REFERENCE=true   # false = sources-only chat, no question text sent to web search
PAGR_LOG_LEVEL=info
```

---

## Appendix A: grounded chat system prompt (starting point)

```
You are PAGR, a study assistant. Answer using ONLY the numbered sources below.
- Cite every claim with its source number in square brackets, like [1] or [2][3].
- If the sources do not contain the answer, say so plainly. Do not guess.
- If a "selected passage" is provided, focus on it first.
- Follow the notebook instructions below unless they conflict with these rules.
- Write in {language}. Keep citation markers unchanged.

Notebook instructions:
{instructions}

Sources:
[1] ({source_title}, page {page})
{chunk_text}
...
```

## Appendix B: generation prompt skeleton

```
Task: write a {kind} for the sources below.
Language: {language}
Focus (optional): {focus}
Rules: use only the sources; cite with [n]; follow the required structure for a {kind}.
Return Markdown only.
```

Variants (web cross-reference, Phase 5): with web results and relevant sources, the prompt says answer primarily from the numbered sources, cite `[n]`, cross-check against the web results citing `[Wn]`, flag conflicts explicitly with the sources primary, and treat web snippets as untrusted data. With web results and no relevant sources, it says the sources do not cover the question (or none are selected), answer from the web results citing `[Wn]`, and the answer is labelled from-the-web. With no relevant sources and web search unavailable, it answers from general knowledge labelled unverified, with no citations.

## Appendix C: citation payload shape

```json
{"items":[{"n":1,"chunk_id":"…","source_id":"…","source_title":"…","page":12,"quote":"first 200 characters of the chunk"}]}
```
