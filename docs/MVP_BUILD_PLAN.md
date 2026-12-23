# PAGR: MVP Build Plan

Audience: the coding agent building PAGR.
Companion document: `docs/SPEC.md` (product spec). If the two disagree, ask the owner.

---

## 0. How to use this document

1. Work **phase by phase, in order**. Do not start a phase until the previous phase's acceptance criteria pass.
2. At the start of each phase: summarize your plan in 5 to 10 lines and wait for approval. Then implement.
3. Commit in small steps. Each commit builds and passes tests. Use Conventional Commits (`feat:`, `fix:`, `chore:`, `test:`, `docs:`).
4. Every phase ends with: tests green, docs updated, a short PR description listing assumptions made.
5. When something is ambiguous, pick the simplest option, write the assumption in the PR description, and continue. Do not stall.
6. Never build anything listed in **Out of scope** (section 1.2).
7. Every source file gets the header `SPDX-License-Identifier: AGPL-3.0-only`.

Effort labels: S (under half a day), M (about a day), L (2 to 3 days).

---

## 1. MVP definition

**Goal:** a fully functional website (installable PWA, mobile-first) where a signed-in user can create notebooks, add sources, take notes, highlight, chat with their sources using citations, and generate study material, all running on an AI model of their own choosing.

### 1.1 In scope (MVP)

| Area | Feature |
|---|---|
| Accounts | Sign up, sign in, sessions. Per-notebook roles in the schema from day one |
| Notebooks | Create, rename, delete, list. Per-notebook chat instructions. Notebook output language |
| Sources | PDF, URL, pasted text, YouTube transcript. Status tracking. Per-source summary and key topics. Per-source on/off toggle for chat |
| Chat | Source-grounded, streaming, with clickable citations. Chat history per notebook. Save a chat response as a note |
| Notes | Manual notes with no source required (rich text editor). Autosave |
| Highlighting | Colored highlights anchored to text ranges in sources. Personal to the user. Optional note on a highlight |
| Specific replying | Select text, ask about it in chat (selection becomes priority context and citation target) |
| BYOAI | OpenRouter sign-in (default), personal API key, local OpenAI-compatible endpoint. Model picker. Usage meter |
| Generation | Summary, study guide, FAQ, briefing doc. Multiple saved outputs per notebook. Multi-language outputs |
| Platform | Responsive web app, installable PWA, works at 360px width |
| Groundwork | `events` table logging; `notebook_access` roles; `groups` tables created but unused in UI |

### 1.2 Out of scope (do NOT build now)

Flashcards and quizzes, dictation, voice quizzes, Deep Research and source discovery, mind maps, data tables, slide decks, reports, infographics, enhanced diagrams, adaptive study, real-time group sync (Yjs), group UI, sharing UI and link access, premium features, MCP server, chat-export import, OCR for scanned PDFs, native Android, desktop app, public notebooks, audio and video overviews, subscription logins (Claude, Gemini).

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
| Frontend | Vite, React, TypeScript, TanStack Query, Zustand, Tailwind, shadcn/ui, `vite-plugin-pwa`, PDF.js, TipTap, `react-i18next` |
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
- **BYOAI:** chat and generation always run on the credentials of the user who triggered them. PAGR never pays for model usage. Credentials are encrypted at rest and never returned to the client.
- **Free-tier frugality:** providers' free tiers allow few requests per day. Batch generation into one request, cache outputs, make summaries lazy by default, local embeddings (zero API cost).
- **Grounding:** answers come from the selected sources and cite them. If sources do not contain the answer, say so.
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
| `provider_connections` | id, user_id, provider, kind (`openrouter_oauth`\|`api_key`\|`local`), base_url, credential_enc (bytea), nonce, label, last_used_at | |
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
- **Providers:** `GET/POST /connections`, `DELETE /connections/{id}`, `GET /connections/{id}/models`, `GET /connections/openrouter/start`, `GET /connections/openrouter/callback`, `GET /usage/today`
- **Ops:** `GET /healthz`, `GET /readyz`

Chat SSE events: `event: token` (`{text}`), `event: citations` (`{items:[{n, chunk_id, source_id, page, quote}]}`), `event: done` (`{message_id, tokens_in, tokens_out}`), `event: error` (`{code, message}`).

---

## 6. Phases

### Phase 0: Scaffold and tooling (M)

**Goal:** an empty but fully wired repo that builds, tests, and runs locally with one command.

- [ ] Create the repo layout from section 3. Add `LICENSE` (AGPL-3.0 full text), `README.md` (what it is, quickstart), `CONTRIBUTING.md` (states a CLA is required before outside PRs are merged), `.gitignore`, `.editorconfig`.
- [ ] `go mod init`, add chi, pgx, sqlc, goose, River, oapi-codegen, testify, testcontainers-go.
- [ ] `docker-compose.yml`: `postgres` (image with pgvector), `api`, `worker`, `sidecar`, `web` (dev). Healthchecks and a named volume for blobs.
- [ ] `Makefile` targets: `up`, `down`, `migrate`, `sqlc`, `gen` (oapi-codegen + openapi-typescript), `test`, `lint`, `fmt`.
- [ ] `.env.example` with every variable (section 11).
- [ ] CI (`.github/workflows/ci.yml`): Go lint (`golangci-lint`) and test, sidecar `pytest`, web lint, typecheck and test, and a **drift check** (`make gen sqlc` then `git diff --exit-code`).
- [ ] SPDX header lint script.
- [ ] `pagr serve` prints "hello" on `/healthz`.

**Acceptance:** `make up` starts all containers; `curl /healthz` returns 200; CI is green on an empty PR.

### Phase 1: Database and backend foundation (M)

- [ ] Config package: parse env, fail fast with clear errors.
- [ ] goose migrations `0001` to `0006` creating every table in section 4 (enable `vector`, `citext`, `pgcrypto` extensions; River migrations run through its migrator).
- [ ] sqlc config and query files for each table (CRUD plus the specific queries needed later).
- [ ] `httpapi` skeleton: chi router, middleware (request ID, structured logging, panic recovery, timeouts, CORS for dev origin only), RFC 7807 error helper.
- [ ] Draft `openapi.yaml` for auth and notebooks. Generate the Go server interface and wire it up.
- [ ] `BlobStore` interface and local-disk implementation with tests.
- [ ] `events.Log(ctx, userID, notebookID, type, payload)` helper.
- [ ] Integration test harness using testcontainers (starts Postgres with pgvector, runs migrations).

**Acceptance:** migrations apply from scratch and roll back; a test inserts and reads a row for every table; OpenAPI codegen is reproducible.

### Phase 2: Auth, notebooks, and the permission core (M)

- [ ] Signup and login with argon2id (memory 64 MiB, iterations 3, parallelism 2; make configurable). Email normalized to lowercase.
- [ ] Sessions: random 32-byte token in an `HttpOnly; Secure; SameSite=Lax` cookie; store only the SHA-256 hash; 30-day sliding expiry; logout deletes the row.
- [ ] CSRF: require a custom header (`X-Pagr-CSRF`) on all mutating requests plus `Origin` check.
- [ ] Rate limiting on auth endpoints (per IP and per email).
- [ ] `access.Can(ctx, userID, notebookID, action)` with actions: `view`, `use`, `edit_notes`, `add_source`, `generate`, `manage_access`. Matrix:

| Action | owner | member | recipient |
|---|---|---|---|
| view, use | yes | yes | yes |
| edit_notes, add_source, generate | yes | yes | no |
| manage_access | yes | no | no |

- [ ] Notebook CRUD. Creating a notebook inserts the `owner` row in `notebook_access` in the same transaction. Listing returns only notebooks the user can `view`.
- [ ] Notebook fields: `title`, `instructions` (validated length), `output_language`.
- [ ] Tests: every endpoint rejects unauthenticated, non-members get 404 (not 403) on notebooks they cannot see, table-driven tests for `Can`.

**Acceptance:** two users cannot see each other's notebooks; the permission matrix is covered by tests; password hashes never appear in logs or responses.

### Phase 3: Provider layer and credentials (L)

This phase makes the AI layer swappable. See section 7 for the later "T3 Code style" extension.

- [ ] Define in `providers/`:

```go
type Provider interface {
    Kind() ProviderKind
    Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
    Complete(ctx context.Context, req ChatRequest) (*Completion, error) // non-streaming, for generation
    ListModels(ctx context.Context) ([]Model, error)
}
type ChatRequest struct { Model string; System string; Messages []Message; MaxTokens int; Temperature *float32; JSONSchema json.RawMessage }
```

- [ ] Adapter 1: **OpenAI-compatible** (configurable `base_url`; covers OpenRouter, OpenAI, Ollama, Groq, local servers). Streams via SSE. Maps errors (401, 402, 429, 5xx) to typed errors (`ErrAuth`, `ErrCredits`, `ErrRateLimited`, `ErrUpstream`).
- [ ] Adapter 2: **Anthropic native** (Messages API with streaming).
- [ ] `ProviderKind` enum includes `openai_compat`, `anthropic`, `local`, and a **reserved** `cli_bridge` (not implemented; see section 7).
- [ ] Credential crypto: AES-256-GCM, master key from `PAGR_MASTER_KEY` (32 bytes, base64), fresh random nonce per record. Never log or return credentials. Provide key rotation notes in the README.
- [ ] `ConnectionService`: create (API key or local endpoint), list (masked: label plus last 4 characters), delete, test (calls `ListModels`), resolve (`user + connection id` to ready `Provider`).
- [ ] **OpenRouter OAuth (PKCE):** `GET /connections/openrouter/start` generates a `code_verifier` and `code_challenge` (S256), stores the verifier in a short-lived server-side session, and redirects to OpenRouter's auth page with the callback URL. The callback exchanges the code for a user-controlled API key and stores it as an encrypted `openrouter_oauth` connection. Verify the exact endpoints against the current OpenRouter OAuth docs before implementing.
- [ ] Usage tracking: every provider call writes an `events` row (`provider_call`, model, tokens, status). `GET /usage/today` returns request counts so the UI can show a meter.
- [ ] Mock provider for tests (deterministic streaming).

**Acceptance:** with a mock provider and a recorded-HTTP test for the OpenAI-compatible adapter, streaming and error mapping pass; stored credentials are unreadable in the DB; the OAuth flow works end to end against a real OpenRouter account in a manual test.

### Phase 4: Sidecar and ingestion pipeline (L)

**Sidecar (Python, FastAPI):**

- [ ] `POST /extract/pdf` (file) returns `{pages:[{page, text}], page_count}` using PyMuPDF. If a PDF has almost no extractable text, return error `scanned_pdf_unsupported` (OCR is post-MVP).
- [ ] `POST /extract/url` (url) fetches with a 15s timeout and a 10 MB cap, extracts main article text (e.g., `trafilatura`). **SSRF protection:** resolve DNS first, reject private, loopback, link-local and metadata IP ranges, re-check after redirects, limit redirects to 3, allow only http(s).
- [ ] `POST /extract/youtube` (url) fetches captions via `yt-dlp` (manual captions preferred, auto captions fallback) and returns timestamped text. Error `no_captions` when none exist.
- [ ] `POST /embed` (`{texts:[...]}`) returns 384-dim vectors using a small multilingual model through `fastembed` (for example `paraphrase-multilingual-MiniLM-L12-v2`; confirm availability, and record the exact model id returned in the response). Batch size cap. Model loaded once at startup.
- [ ] `GET /healthz`. Internal network only; shared-secret header between the Go app and the sidecar.
- [ ] `pytest` coverage for each endpoint, including SSRF rejection cases.

**Go ingestion:**

- [ ] `POST /notebooks/{id}/sources`: validate type, size (PDF max 25 MB, text max 500k chars), `Can(add_source)`. Store the file via `BlobStore`, insert `sources` row `queued`, enqueue River job `IngestSource`. Return 202 with the source.
- [ ] `IngestSource` worker: set `processing`, call the sidecar to extract, **chunk**, embed in batches, insert chunks, set `ready`. On failure set `failed` with a user-readable `error`. Retries: 3 attempts with backoff; non-retryable errors (`scanned_pdf_unsupported`, `no_captions`, 4xx) fail immediately.
- [ ] **Chunking:** about 800 tokens (approximate by characters, 3,200) with 15% overlap, splitting on paragraph then sentence boundaries. Store `page`, `char_start`, `char_end` relative to the source's extracted text so citations and highlights can anchor back.
- [ ] Store the full extracted text (per page) as a blob so `GET /sources/{id}/content` can serve the reader view.
- [ ] Source deletion removes chunks, blobs, and highlights.
- [ ] Per-source summary and key topics: `POST /sources/{id}/summarize` enqueues `SummarizeSource` (one provider call returning JSON `{summary, key_topics[]}` in the notebook's output language). Setting `auto_summarize` (per user, default off) triggers it automatically after ingestion.
- [ ] Event logging: `source_added`, `source_ready`, `source_failed`.

**Acceptance:** upload a sample PDF, URL, pasted text, and a captioned YouTube link; each reaches `ready` with chunks and embeddings; failure cases show clear messages; deleting a source cleans up everything.

### Phase 5: Retrieval and cited chat (L)

- [ ] **Hybrid retrieval** in `retrieval/`: given `notebook_id`, selected `source_ids`, query text:
  1. Embed the query (sidecar).
  2. Vector search: top 30 by cosine distance, restricted to the selected sources.
  3. Full-text search: top 30 by `ts_rank_cd` using `websearch_to_tsquery`.
  4. Merge with **Reciprocal Rank Fusion** (`score = sum(1 / (60 + rank))`) and keep the top 8.
  5. Return chunks with source title, page, and offsets.
- [ ] **Prompt assembly** (`chat/prompt.go`):
  - System: role and rules (see Appendix A), the notebook's `instructions`, output language, today's date.
  - Context: numbered blocks `[1]..[k]` containing the chunk text and its source title and page.
  - If a `selection` is attached (specific replying), include it first as "The user is asking about this passage" and give it priority.
  - History: last 10 turns (token-budgeted).
- [ ] `POST /chats/{id}/messages` streams SSE: forward `token` events; parse `[n]` markers from the output; emit a `citations` event mapping `n` to chunk and source; persist the assistant message with `citations` and token counts; emit `done`.
- [ ] If retrieval returns nothing relevant (all scores below a configurable threshold), the assistant says the sources do not cover it. Also handle the zero-sources case by answering normally and labeling it "not from your sources".
- [ ] Chat titles: derive from the first user message (no extra model call).
- [ ] Error handling: map provider errors to friendly SSE `error` events (no credits, rate limited, invalid key, model unavailable) with a code the UI can act on.
- [ ] Tests: retrieval ranks a known passage first; RRF merging is deterministic; the prompt contains only selected sources; citations map back to real chunk ids; cancelling the HTTP request cancels the provider call.
- [ ] Events: `chat_message_sent`, `chat_answered`.

**Acceptance:** with a real model, asking a question about an uploaded PDF returns a streamed answer with working `[n]` citations that resolve to the right passages; toggling a source off removes it from the context.

### Phase 6: Frontend foundation and PWA (L)

- [ ] Scaffold `/web`: Vite + React + TS (strict), Tailwind, shadcn/ui, React Router, TanStack Query, Zustand, `react-i18next` (English only now, but every string goes through `t()`).
- [ ] Generated API client from `openapi.yaml` (`openapi-typescript` + `openapi-fetch`); a wrapper that injects the CSRF header and handles 401 by redirecting to sign in.
- [ ] Design tokens: use the PAGR palette (background `#1A0508`, crimson `#C8102E`, off-white `#EDEAE6`, accent gray-white `#D9D5D2`). Light and dark theme support; dark is the default. Keep tokens in one file so the logo and brand can change.
- [ ] App shell: top bar, notebook switcher, responsive layout (sidebar becomes a drawer under 768px).
- [ ] Auth screens (sign up, sign in) with validation and error states.
- [ ] Notebook list screen (create, rename, delete with confirmation, empty state).
- [ ] **PWA:** `vite-plugin-pwa` with manifest (name, short name, theme color, icons 192/512/maskable as placeholders), service worker precaching the app shell, runtime caching for static assets only (never cache API responses with user data), update prompt, offline fallback page.
- [ ] Global error boundary and toast system. Loading skeletons.
- [ ] Vitest setup and a Playwright smoke test (sign up, create notebook).

**Acceptance:** installable on Chrome and Android; usable at 360px; Lighthouse PWA checks pass; no hard-coded strings.

### Phase 7: Sources and chat UI (L)

- [ ] **Notebook workspace layout:** three regions: sources (left), chat (center), notes and outputs (right). On mobile, bottom tab bar switches between Sources, Chat, Notes, Outputs.
- [ ] **Sources panel:** add source dialog (drag and drop PDF, URL field, paste text, YouTube link), list with status chips (queued, processing, ready, failed with error text and a retry or delete action), per-source checkbox toggle, "select all", per-source summary and key topics (expandable) with a "Generate summary" button. Poll or subscribe to status updates every 2s while any source is processing.
- [ ] **Chat panel:** message list, composer, model badge, streaming render of tokens, **citation chips** `[n]` that open a source viewer scrolled to the cited passage with the passage visibly marked, stop-generation button, regenerate, copy, and "Save as note". Friendly inline errors with action buttons (for example "Connect a model" when no connection exists).
- [ ] **Source viewer:** a modal or side panel. PDFs render with PDF.js (text layer enabled). URL, text, and YouTube sources render as clean readable text from `/sources/{id}/content`.
- [ ] First-run onboarding: empty states that guide the user (create notebook, add a source, connect a model).
- [ ] Tests: Playwright flow for add source, wait for ready, ask a question (mock provider in the test environment), click a citation.

**Acceptance:** a new user can sign up, create a notebook, add a PDF, connect a model, ask a question, and open a citation, all on a phone-size viewport.

### Phase 8: Notes (M)

- [ ] TipTap editor (headings, bold, italic, lists, links, code, quote). Content stored as ProseMirror JSON plus a `plain_text` copy.
- [ ] Notes list per notebook, create from scratch with **no source required**, rename, delete, search by text.
- [ ] Autosave with debounce (1s) and a clear "Saved" indicator; handle offline errors without data loss (keep local draft until saved).
- [ ] **Save chat response as a note:** `POST /messages/{id}/save-as-note` creates a note containing the answer's formatted text plus its citations as footnote links; store `from_message_id`.
- [ ] Keyboard shortcuts for formatting. Accessible labels.
- [ ] Events: `note_created`, `note_edited` (debounced, not per keystroke).
- [ ] Tests: create, edit, reload persistence, save-from-chat.

**Acceptance:** notes work in a notebook with zero sources; saved chat answers appear as notes with working citation links.

### Phase 9: Highlighting and specific replying (L)

- [ ] **Anchor model** (stored in `highlights.anchor`): `{quote, prefix, suffix, start, end, page}` where `start` and `end` are offsets in the source's extracted text and `quote`, `prefix`, `suffix` allow re-anchoring (W3C text-quote selector style). Resolve by offsets first, fall back to quote with context.
- [ ] Selection toolbar in the source viewer: **Highlight** (choose from 5 colors), **Ask** (specific replying), **Save to note**.
- [ ] Rendering: overlay marks on the PDF.js text layer and on plain-text views; clicking a highlight opens a small card (change color, add note, delete). Highlights are personal: always filtered by `user_id`.
- [ ] Highlights panel: list per source and per notebook, click to jump.
- [ ] **Specific replying:** pressing **Ask** attaches the selection (`source_id`, `quote`, anchor) to the composer as a removable chip. The backend places it in the prompt as priority context, and the answer's citations can point at the selection.
- [ ] Mobile: long-press selection works; toolbar is touch-friendly.
- [ ] Tests: anchor creation and re-anchoring (unit tests with text edits), Playwright test for highlight persistence after reload, test that the selection reaches the prompt.

**Acceptance:** highlights persist across reloads and devices, stay personal, and **Ask** produces an answer about the selected passage.

### Phase 10: Generation, outputs, and languages (L)

- [ ] **Generators** in `outputs/` as prompt templates plus output schema. Kinds: `summary`, `study_guide`, `faq`, `briefing`. Each takes: selected sources (default: all ready sources), language, optional focus text.
- [ ] Context strategy: for small notebooks include the full text; otherwise use a map-reduce style (summarize per source, then combine) with a hard token budget. Always batch into the fewest provider calls possible.
- [ ] Output format: Markdown with `[n]` citations plus a citations array (same shape as chat). Study guide sections: key concepts, glossary, review questions (open-ended), things to revisit. FAQ: 8 to 15 Q&As. Briefing: title, executive summary, key points, open questions.
- [ ] River job `GenerateOutput` with statuses `queued`, `running`, `ready`, `failed`; UI shows progress and handles retries.
- [ ] **Multiple saved outputs per notebook:** each generation creates a new row (never overwrites). "Regenerate" creates a new version linked by `title` and `kind`.
- [ ] **Multi-language:** the notebook has a default `output_language`; every generation and chat can override. Language list: start with English, French, Spanish, Portuguese, German, Arabic, Hindi, Chinese, Yoruba, Igbo, Hausa (prompts say "Write in {language}" and keep citation markers unchanged). UI strings are already i18n-ready; add translation files for English now, others later.
- [ ] Outputs panel: list, open in a reader view with citation chips, copy as Markdown, delete, "Save to notes".
- [ ] Permission: `generate` only for owner and member. Generation runs on the triggering user's connection.
- [ ] Events: `output_generated`.
- [ ] Tests: schema validation of outputs, language injected into the prompt, multiple outputs coexist.

**Acceptance:** from a notebook with two sources, the user can generate each of the four output kinds in two different languages, and all are saved and viewable.

### Phase 11: BYOAI UI and per-notebook instructions (M)

- [ ] **Connections screen** (Settings): cards for **Sign in with OpenRouter** (default, primary button), **Use an API key** (provider dropdown, key field, optional base URL), **Local model** (endpoint URL). Test button shows models found or the error. List existing connections (masked), set default, remove.
- [ ] **Model picker** in the chat composer and generation dialog (searchable; show a "free" badge when the provider marks a model free; remember last choice per notebook).
- [ ] **Guided free-key help:** a short helper explaining how to get a free key from providers with free tiers, with deep links and screenshots-free text steps. No provider is endorsed in code.
- [ ] **Usage meter:** show "requests today" with a note when a free-tier limit is likely; friendly error copy for rate-limit and credit errors.
- [ ] **Per-notebook instructions:** a settings panel in the notebook (textarea, 2000-char limit, examples like "Explain like I'm new to this" or "Use Nigerian examples"). Applied to chat and generation system prompts.
- [ ] Output language setting for the notebook (dropdown).
- [ ] `auto_summarize` user setting with a clear warning about request usage.
- [ ] Tests: connection creation and masking, test-connection failure messages, instructions appear in the prompt.

**Acceptance:** a user with no technical knowledge can connect OpenRouter in two clicks; a technical user can add an API key or local endpoint; instructions visibly change answers.

### Phase 12: Hardening (L)

- [ ] **Security review:**
  - Authorization tests for every route (matrix test: each endpoint x each role x allowed or denied).
  - SSRF tests on URL ingestion; file type sniffing for uploads (check magic bytes, not just extensions); decompression and size limits.
  - Response headers: CSP, `X-Content-Type-Options`, `Referrer-Policy`, `Permissions-Policy`; HSTS in production.
  - Sanitize rendered Markdown and notes (no raw HTML injection); safe link handling.
  - Secrets: confirm credentials never appear in logs, errors, or events.
  - Dependency scanning (`govulncheck`, `pip-audit`, `npm audit`) in CI.
- [ ] **Rate limiting:** per user for chat and generation; per IP for auth and ingestion.
- [ ] **Resilience:** request timeouts, provider call timeouts with cancellation, graceful shutdown for API and worker, River job timeouts, stuck-job cleanup, idempotent ingestion.
- [ ] **Data lifecycle:** account deletion endpoint that removes all user data (notebooks owned, sources, blobs, connections, events); data export endpoint (JSON of notebooks, notes, highlights, outputs).
- [ ] **Observability:** structured logs with request and job IDs, `/readyz` checks Postgres, sidecar, and blob store; basic metrics endpoint (optional); error reporting hook.
- [ ] **Performance:** index review with `EXPLAIN` on retrieval queries; load test chat and ingestion at small scale; pagination on all list endpoints; cache static assets.
- [ ] **Accessibility and UX pass:** keyboard navigation, focus states, color contrast (WCAG AA), reduced motion, screen-reader labels on citation chips and highlight controls, empty and error states everywhere.
- [ ] **Backups:** documented `pg_dump` schedule and restore test.

**Acceptance:** the authorization matrix test passes; CI scanners are clean; a restore from backup works; Lighthouse accessibility score is 90 or higher.

### Phase 13: Deployment and release (M)

- [ ] `docker-compose.prod.yml`: Caddy (automatic HTTPS), api, worker, sidecar, postgres, blob volume or S3. Non-root containers, read-only filesystems where possible, resource limits, restart policies.
- [ ] Production env documentation: required secrets, how to generate `PAGR_MASTER_KEY`, domain configuration, OpenRouter callback URL.
- [ ] Database migration on deploy (`pagr migrate`), zero-downtime notes.
- [ ] README: self-hosting guide in 10 steps; screenshots placeholder.
- [ ] Legal basics: Terms and Privacy pages (placeholders for the owner to finalize), cookie notice if needed, AGPL source link in the footer (AGPL requires offering source to network users).
- [ ] Contribution setup: CLA Assistant configured, issue and PR templates, `CODE_OF_CONDUCT.md`.
- [ ] Release checklist (below) and tag `v0.1.0`.

**Acceptance:** a fresh server can run the whole stack from the README in under 30 minutes; the release checklist passes.

---

## 7. AI integration: "T3 Code style" (to be completed by the owner)

> **STATUS: placeholder.** Do not implement beyond what is listed under "Prepare now". The owner will add the full specification here.

**What is known so far**

- T3 Code is a server that wraps the official provider CLIs (such as Codex and Claude Code) and drives them on the host machine, instead of reselling tokens or reading subscription tokens directly. Users sign in to each CLI locally.
- This works naturally on a **local or desktop** deployment where the user's CLIs live on their own machine. A hosted web instance cannot run a user's CLI.
- CLIs are agent tools, not plain chat endpoints, so they need an adapter that maps notebook chat and generation requests to a CLI session.
- Provider terms vary. Anthropic prohibits third-party use of consumer-subscription logins; the legality of wrapping the official Claude Code CLI is **unconfirmed**. OpenAI offers an official "Sign in with ChatGPT" program. Check each provider's current terms before enabling any route.

**Prepare now (small, safe)**

- [ ] The `Provider` interface and `ProviderKind` enum already reserve `cli_bridge`. Keep `Chat` and `Complete` generic enough that a CLI-backed implementation fits (streaming events, cancellation, model listing optional).
- [ ] `provider_connections.kind` allows adding new kinds without a migration of existing rows.
- [ ] Capability flags on providers (`SupportsStreaming`, `SupportsJSONSchema`, `SupportsModelList`) so the UI can adapt per provider.

**To be filled in by the owner**

| Question | Answer |
|---|---|
| Target providers and CLIs for the bridge (Codex, Claude Code, others) | _TBD_ |
| Where does the bridge run: user's machine (desktop app or local helper), or self-hosted server? | _TBD_ |
| How does the web app talk to a local bridge (localhost WebSocket, native messaging, desktop shell)? | _TBD_ |
| Authentication between PAGR and the bridge | _TBD_ |
| How are notebook context and citations passed to a CLI session? | _TBD_ |
| Terms-of-service review per provider (link and date) | _TBD_ |
| Release phase (post-MVP, with the desktop app?) | _TBD_ |
| UI for choosing and troubleshooting this connection type | _TBD_ |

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

- [ ] All phases 0 to 13 acceptance criteria pass
- [ ] A new user can complete the full journey on a phone: sign up, connect OpenRouter, create a notebook, add a PDF and a URL, ask a cited question, highlight and ask about a passage, write a manual note, save a chat answer as a note, generate a study guide in another language, install the PWA
- [ ] No feature from section 1.2 leaked in
- [ ] Authorization matrix, SSRF, and secret-leak tests pass
- [ ] Credentials verified encrypted at rest and absent from logs
- [ ] AGPL license, SPDX headers, source link in footer, CLA configured
- [ ] README self-hosting guide verified on a clean machine
- [ ] Backup and restore verified
- [ ] Known limitations documented (no OCR, no group features, free-tier rate limits)

---

## 10. After the MVP (backlog, in rough order)

1. Flashcards and quizzes, then dictation and voice quizzes
2. Source discovery and Deep Research; mind maps; data tables; slide decks; reports; infographics
3. MCP server and chat-export import
4. Groups UI, link and invite sharing, real-time note sync (Yjs), shared outputs
5. Adaptive study (user chooses scheduling or content adaptation)
6. Enhanced diagrams
7. Premium: editing a notebook shared to you as a non-member
8. T3 Code style integration (section 7)
9. Native Android (Kotlin client generated from the OpenAPI spec), then desktop
10. OCR for scanned PDFs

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
PAGR_MAX_PDF_MB=25
PAGR_OPENROUTER_CALLBACK_URL=http://localhost:5173/settings/connections/openrouter
PAGR_RETRIEVAL_MIN_SCORE=0.02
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

## Appendix C: citation payload shape

```json
{"items":[{"n":1,"chunk_id":"…","source_id":"…","source_title":"…","page":12,"quote":"first 200 characters of the chunk"}]}
```
