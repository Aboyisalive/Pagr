# Pagr — Software Requirements Specification (Alpha/Beta)

Version 0.2 · 2026-12-31 · Owner: Col · Status: alpha live at https://pagr.boxd.sh since 2026-12-30

Derived from `docs/SPEC.md` (v0.4) and `docs/MVP_BUILD_PLAN.md`
(Phases 0–13, deployed; hosted on boxd, `main` auto-deploys in ~2 min). Where this SRS and those documents disagree on scope,
SPEC.md wins for product intent and MVP_BUILD_PLAN.md wins for build
status. AI connection details also follow `docs/AI_INTEGRATION_PLAN.md`
and `docs/FRONTEND_PLAN.md` section 5.5.

## 1. Purpose

Pagr (PaGR) is an open-source (AGPL-3.0), AI-powered study and
research notebook — a NotebookLM replacement where the user picks
the AI. Users build notebooks from their own sources and notes, chat
with an AI that answers from those sources with citations, and
generate study material. Pagr never pays for users' model usage:
answers run on the model on the user's device or on the user's own
AI account/key (bring your own AI, BYOAI).

This SRS defines the alpha/beta release: the MVP loop end to end for
a small group of real users, with honest labelling of anything not
yet verified against real provider accounts. Alpha testing officially
started 2026-12-30 on the hosted deployment; public launch is a
later, separate event.

## 2. Users and roles

- Every account is the same kind of user; roles belong to a notebook:
  **owner** (manages access/members/sharing, full access), **member**
  (edits notes synced, adds sources, generates), **recipient** (views
  and uses existing material, cannot generate, edits never sync back).
- Notebook access setting: invite-only or anyone-with-the-link
  (link visitors become recipients). Members are added by the owner.
- Primary audience: students and self-learners who want control over
  their AI and their data.
- Alpha status: owner rows only in practice; member/recipient roles,
  sharing, and collections are schema/groundwork with honest empty
  states — group/sharing UI is post-MVP, not in the alpha.

## 3. Functional requirements

### 3.1 Accounts and notebooks

- FR-1: Sign up / sign in with email and password (cookie sessions,
  argon2id). No "Sign in with Google" in alpha/beta.
- FR-2: Create, rename, list and delete notebooks. Notebook home
  groups: All / My / Shared / Collections (Downloaded is parked
  until public launch). A notebook may exist with no sources.
- FR-3: Per-notebook settings: assistant instructions (max 2000
  characters, applied to chat and generation prompts) and output
  language (launch languages; set only in notebook Settings in the
  left sources sidebar — chat and generation use it, with no
  per-chat/per-generation selector).

### 3.2 Sources and ingestion

- FR-4: Add sources by document upload (PDF, Word (.docx/.docm/.dotx/.dotm/.doc/.dot/.rtf), LibreOffice/OpenDocument (.odt/.ott/.fodt and legacy writer formats), Markdown, plain text, HTML/MHTML, EPUB and XPS), URL, pasted text, and YouTube
  transcript. Ingestion is asynchronous with visible status
  (queued, processing, ready, failed) and retry.
- FR-5: Extraction (Python sidecar), chunking, and embeddings stored
  in Postgres/pgvector. The embedding model id is stored per chunk;
  one embedding model per notebook so retrieval stays consistent
  whichever chat model is picked.
- FR-6: Optional per-source summary and key topics on add
  (auto-summarize setting, off/on per user, with a usage warning
  because each summary is one request on the user's connection).
- FR-7: Toggle sources on/off per chat; only active sources ground
  answers.

### 3.3 Cited chat

- FR-8: Streaming chat (SSE) grounded in active sources via hybrid
  retrieval (pgvector + full-text, reciprocal rank fusion). Every
  source claim carries a `[n]` citation opening the source at the
  exact passage (scroll only — citations never auto-highlight;
  only user-created highlights are shown). Answers render Markdown
  with compact citations.
- FR-9: Sources first, no flat refusal: grounded answers are
  cross-checked against web search (distinct `[Wn]` citations);
  conflicts are flagged with sources primary; questions the sources
  don't cover are answered from the web, clearly labelled. Web
  citations are never fabricated; operator can disable cross-reference
  (`PAGR_WEB_CROSS_REFERENCE=false`) for sources-only behaviour.
- FR-10: Save a chat response as a note. Chat requires a working AI
  path; without one the composer shows "Connect a model".

### 3.4 Notes and highlights

- FR-11: Manual notes (TipTap) with no source required.
- FR-12: Highlights in five colours, anchored by text quote plus
  context (survives re-rendering), with an optional note; personal
  by default. Select text and Ask sends it as priority context.

### 3.5 Generated study material

- FR-13: Generators for summaries, study guides, FAQs and briefing
  docs (template + structured schema, map-reduce over large
  notebooks). Outputs are saved per notebook with language/focus
  controls, job progress, retry, copy-as-Markdown, delete, and
  save-to-notes. Generation runs on the triggering user's
  connection; recipients cannot generate.

### 3.6 AI connection (provider selector)

- FR-14: **First choice** at launch and on Connect a model:
  **On this device** vs **Bring your own AI**. The interface never
  says "local model". The launch screen shows only this choice
  (plus device check result and Decide later).
- FR-15: On-device path: device check (good / limited /
  unsupported), model download, answers in the browser. Simpler
  answers, no account, no cost. WebGPU is preferred; a browser
  without it (Firefox on Linux today) is `limited`, not
  unsupported, and gets the WASM/CPU fallback model (SmolLM2 360M
  Instruct q4, about 388 MB) with plain copy that it runs on the
  processor and answers will be slower and simpler. Only storage
  too low for the download is unsupported.
- FR-16: **BYO second choice: Sign in vs Use an API key.**
  Sign-in is limited to a few providers and labelled as such:
  Continue with ChatGPT (plan usage; Coming soon/Preview per flag;
  hosted use needs OpenAI approval) and Sign in with OpenRouter
  (OAuth PKCE).
- FR-17: **API-key path:** provider dropdown (NVIDIA, Google, Meta,
  OpenAI, OpenRouter, Anthropic, DeepSeek, Custom
  OpenAI-compatible endpoint) -> paste
  key -> test -> **model dropdown** filled from the provider's
  `/models` list (searchable, free models first), with a typed
  model-id fallback when the list is empty or incomplete. The
  chosen model becomes the connection's default model. Providers
  can be added to the dropdown over time; the UI does not advertise
  how many are supported.
- FR-18: Named providers are pinned server-side: the client sends
  only a provider id, the server sets kind/adapter/base URL, and a
  disagreeing client adapter/base URL is rejected. Custom endpoints
  keep SSRF validation (https, blocked private/loopback/metadata
  ranges, pinned dial, redirect re-check). An endpoint on the
  user's own machine (e.g. Ollama) is browser-side under Advanced;
  its credential never reaches the server.
- FR-19: A key that fails its test is not kept as a broken
  connection. Provider errors are friendly and actionable
  (reconnect / add credits / wait / choose another model); Pagr
  never silently switches providers.
- FR-20: One-time consent card per provider naming where source
  text and questions are sent, before first sign-in or key submit.
- FR-21: Connections list: masked credential (last 4), status,
  default model, set-as-default, test again / pick model,
  reconnect, disconnect. Per-notebook model picker in chat and
  Studio, remembered per notebook.
- FR-22: Usage meter for today (requests, ok/failed, tokens in/out)
  with honest free-tier limit copy. On-device answers don't count.

### 3.7 Platform

- FR-23: Web first, installable PWA, mobile-first (works at 360px);
  desktop and mobile layouts genuinely differ (desktop
  Sources | Chat | Studio, mobile segmented tabs). Floating header
  with settings/account dropdowns (custom dropdowns); theme dark,
  light, or follow device (dark by default); account page; crimson
  design language, no green. PWA self-updates hourly and on focus.
- FR-24: Camera/voice capture entry points ship labelled "Soon"
  until the capture phase lands; capture itself is post-alpha
  (SPEC 4.8, important).

## 4. Non-functional requirements

- **Security:** API keys/OAuth tokens encrypted at rest
  (AES-256-GCM, per-record nonce and key id), never returned to the
  client, never logged (scrubbed errors/logs). Ownership check on
  every connection use; group members never share connections.
  Per-notebook authorization on every endpoint; CSRF protection on
  mutations. ChatGPT refresh is serialised per connection.
- **Privacy:** behavioural data is per user, exportable and
  deletable. Only the question text goes to web search. Chat
  history is never read through provider connections.
- **Cost control:** chat/generation run on the caller's connection;
  Pagr minimises provider requests (batched generation, cached
  outputs, optional summaries) because free tiers allow only tens
  to a few thousand requests a day.
- **Performance/reliability:** ingestion and generation are
  asynchronous jobs (River) with visible status and retry; first
  chat token streams quickly; failed jobs fail honestly with a
  scrubbed, actionable error.
- **Accessibility:** keyboard navigation, labelled controls,
  status shown with icon + text, readable highlight colours.

## 5. Architecture (summary)

Go backend (chi, pgx, sqlc, goose; one binary, `serve` + `worker`),
Postgres + pgvector, River job queue, Python extraction sidecar,
OpenAPI contract with generated Go/TypeScript clients, React +
TypeScript + Vite PWA frontend, WebLLM (WebGPU) on-device provider
in a Web Worker, with a Transformers.js WASM/CPU fallback worker
for browsers without WebGPU (Firefox on Linux). Provider layer: one Go `Provider` interface with
`openai_chat` (all dropdown presets + custom), `openai_responses`
(ChatGPT plan) and `anthropic` adapters; reserved on-device /
own-endpoint kinds run in the browser.

## 6. Out of scope for alpha/beta

Native apps, video/audio overviews, public notebooks, flashcards/
quizzes, mind maps, Deep Research, group real-time sync, adaptive
study, camera/voice capture (entry points only), Claude/Gemini
consumer-subscription logins (prohibited by those providers),
hosted default model, premium features.

## 7. Acceptance criteria (alpha/beta entry)

Status at alpha start (2026-12-30) and since: criteria 1–5 are met
for the OpenRouter and API-key paths as deployed (OpenRouter sign-in
verified in production; ChatGPT remains Coming soon pending OpenAI
approval, so that half of criterion 1 is explicitly deferred).
Real-device on-device timing and the full physical-phone journey
remain verification backlog, not blockers to alpha testing.

1. A new user signs up, sees the two first choices, and can either
   set up on-device (supported device) or connect BYO by sign-in or
   by provider dropdown -> key -> model dropdown, then get a cited
   answer from their own source.
2. A bad key fails with a friendly error and leaves no broken
   connection; a provider with no model list still allows a typed
   model id.
3. Notes, highlights, outputs, notebook settings and the usage
   meter work on desktop and at 360px mobile.
4. Backend `go test ./...` passes against pgvector; web lint,
   typecheck, tests and build pass.
5. No credential appears in API responses, logs, or the UI beyond
   the masked last 4.

## 8. Known gaps and risks (honest status, 2026-12-31)

- OpenRouter sign-in is verified in production (connected, model
  selected, cited chat answered). Real API keys for the other
  presets (NVIDIA, Google, Meta, OpenAI, Anthropic, DeepSeek,
  custom) are not yet each verified with live accounts; verify each
  preset with a real key before inviting beta users who depend on it.
- On-device model setup/answers need real-device verification
  (Phase 11A). Browsers without WebGPU no longer report
  unsupported: they get the slower processor fallback (see FR-15),
  which still needs real Firefox download/generation timing on
  representative hardware before its speed is promised anywhere.
- Hosted Sign in with ChatGPT needs OpenAI approval; until then it
  stays Coming soon/Preview on hosted deployments.
- Free-tier rate limits and Meta preview region limits will surface
  as provider errors; copy must stay honest about them.
- Guest Start-free bypass: removed before alpha (Start free goes to
  sign-up; /app is session-gated).
- Phase 12 hardening (merged and deployed): the Privacy
  requirement above is now implemented — account data export and
  account deletion endpoints exist and are covered by integration
  tests. See the Phase 12 status note in `docs/MVP_BUILD_PLAN.md`
  for the measured evidence and remaining gaps (including the
  documented pip-audit pillow exception).

- 2026-12-31 audit optimisations shipped live: route code-splitting,
  SQL pagination, HNSW-first vector search, ingest caps/timeouts
  (25 MB/file, 5M extracted chars, 15 min ingest budget), modal focus
  handling, lazy Notes, PWA self-update. Remaining: metrics endpoint
  and dedicated error reporting (structured logs only), real-provider
  load testing, documented pip-audit pillow exception, landing
  small-text contrast items.
- Outstanding before public launch: ChatGPT hosted approval, custom
  domain/DNS, secure off-VM backup of the production master key,
  Terms/Privacy operator review, alpha tester feedback loop, and the
  `v0.1.0` release tag. Post-MVP/mobile work (camera/voice capture,
  flashcards/quizzes, Deep Research, groups/sharing, adaptive study,
  native Android) is ready to plan next and has not started.
