# Pagr — Product Specification

Version 0.4 · Alpha live at https://pagr.boxd.sh since 2026-12-30 · Owner: Col

## 1. Overview

Pagr is an open-source, AI-powered study and research notebook, positioned as a NotebookLM replacement. Users build notebooks from their own sources and notes, chat with an AI that answers from those sources with citations, and generate study material (quizzes, flashcards, mind maps, reports and more). The user chooses the AI: Pagr runs a small model on the user’s own device by default and also supports bring-your-own-AI (BYOAI). Groups can share notebooks and study together. The current alpha covers the MVP scope in §3.1; quizzes, flashcards, mind maps, reports, and group study are later phases (§3.2–§3.3).

**One-line pitch:** an AI study notebook where you pick the model, take notes by hand or voice, and learn in a way that adapts to you.

### Goals

- Match NotebookLM’s core loop: sources in, cited chat, generated study material out.
- Beat it on quality of life: manual notes with no source required, highlighting, select-and-ask, easier source selection, any model.
- Make studying active: voice quizzes, spaced repetition, adaptive study.
- Support group study with shared notebooks and shared material.
- Stay open source (AGPL-3.0) with room for a paid hosted tier and premium features.

### Non-goals (for now)

- Native mobile or desktop apps at launch (web first, installable as a PWA on mobile; native Android in Kotlin after launch; desktop later).
- Video overviews.
- Auto-generated 3D models for arbitrary content (curated templates only).
- Logging into Claude or Gemini consumer subscriptions (those providers prohibit third-party use).

## 2. Users and roles

Every account is the same kind of user. Roles belong to a notebook, not to a person: the same user can be the owner of one notebook, a member of another, and a recipient of a third.

| Role (per notebook) | Description |
| --- | --- |
| Owner | Created the notebook. Manages access, members, and the sharing setting. Full access. |
| Member | Added to the notebook’s group. Edits notes (synced), adds sources, generates material, uses everything. |
| Recipient | Received the notebook without being added to its group. Can view and use existing material. Cannot generate new material on it. Edits never sync back to the group. |

Each notebook has an access setting chosen by its owner: **invite only** (recipients must be invited) or **anyone with the link** (anyone who opens the link becomes a recipient). Members are always added by the owner.

Primary audience: students and self-learners who want control over their AI and their data.

## 3. Feature scope

### 3.1 MVP

- Auth, users, notebooks. Schema includes owner and group ownership from day one.
- Source ingestion: document upload (PDF, Word (.docx/.docm/.dotx/.dotm/.doc/.dot/.rtf), LibreOffice/OpenDocument (.odt/.ott/.fodt and legacy writer formats), Markdown, plain text, HTML/MHTML, EPUB and XPS, up to 25 MB per file), URL, pasted text, YouTube transcript.
- Per-source summary generated on demand (**Generate summary**), not on add; optional auto-summarize setting.
- Source selection: toggle sources on or off per chat.
- Source-grounded chat with streaming and citations linking to the exact passage, cross-checked against web search; questions the sources don't cover are answered from the web, clearly labelled.
- Per-notebook chat instructions (persona or goal for the assistant).
- Manual notes: a notebook can exist with no sources.
- Highlighting: user-created colored overlays anchored to text ranges. Citations never auto-highlight; only highlights the user makes are shown.
- Specific replying: select text, ask about it in chat.
- Save a chat response as a note.
- AI connection: a launch choice between the on-device model and bring your own AI; BYO then offers sign-in (OpenRouter, verified working in production; ChatGPT shown as coming soon, pending OpenAI approval for the hosted site — limited providers) or an API key chosen from a provider dropdown (NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom OpenAI-compatible endpoint), followed by a model dropdown. A model picker per chat and a usage meter are included.
- Multi-language outputs.
- Floating header with settings and account dropdowns (custom dropdowns, not native selects); theme dark, light, or follow device; an account page. Chat answers render Markdown with compact citations; clicking a citation scrolls to the cited passage without auto-highlighting it.
- Basic generation: summaries, study guides, FAQs, briefing docs. Multiple saved outputs per notebook.
- Events logging table (append-only) to feed adaptive study later.

### 3.2 Phase 2

- Flashcards and quizzes.
- **Camera capture (important):** photograph handwritten notes, textbook/board pages, or documents to start a note or add a source; OCR extracts the text (editable before saving), the photo is kept alongside, and multi-page capture is supported.
- **Voice capture (important):** dictation (voice to text notes) and voice notes from the mic button; transcription is editable before saving, original audio kept with the note.
- Voice-aided quizzes: questions read aloud via text-to-speech; answer by tap or by speaking.
- Source discovery and Deep Research (Fast and Deep modes).
- Mind maps.
- Data tables, slide decks, reports.
- Infographics.
- Integrations: a Pagr MCP server so users can read and add notes from their own AI chats, and import of exported chat history into notes.

### 3.3 Phase 3

- Groups and real-time sync of notes.
- Shared generated material across the group.
- Adaptive study: a feature where the user chooses one of two modes, scheduling (spaced repetition via FSRS) or content adaptation (adjusts as the user studies).
- Enhanced diagrams: zoom-adaptive detail; 3D limited to curated templates.

### 3.4 Not planned or deferred

- Audio overviews and video overviews: not planned.
- Public notebooks: deferred until after launch.

### 3.5 Premium (after launch)

- Editing a notebook that was shared to you when you are not a group member. Edits stay local and never sync back.
- Further premium features are to be decided. They live in a separate, commercially licensed directory (see Licensing and ownership).

## 4. Key behaviors

### 4.1 Ingestion

Upload or paste a source. A Go background worker sends the file to a small Python extraction service (PDF parsing and OCR), then chunks the text, embeds the chunks, and stores them in Postgres with pgvector. The embedding model id is stored on every chunk, and each notebook keeps one embedding model so retrieval stays consistent whichever chat model the user picks. Summaries are generated on demand per source, not on add. Status is visible in the UI (queued, processing, ready, failed).

### 4.2 Cited chat

The user selects which sources are active. The backend retrieves the top chunks from those sources with hybrid search (pgvector similarity plus Postgres full-text search, merged by reciprocal rank fusion), builds the prompt (notebook instructions plus context plus question), and streams the answer over SSE. Every source claim carries a compact `[n]` citation in Markdown-rendered answers; clicking it scrolls the source viewer to the cited passage without auto-highlighting it — highlights are only the ones the user creates. Sources come first, but chat does not flat-refuse when they lack the answer: grounded answers are cross-checked against web search (distinct `[Wn]` citations with title and URL, linking out), conflicts between the web and the sources are flagged explicitly with the sources remaining primary for what the user's material says, and when no relevant source info exists the assistant answers from web search instead, clearly labelled not-from-sources/from-web. If web search fails or returns nothing, the answer degrades honestly — sources-only when grounded, general knowledge labelled unverified when not — and web citations are never fabricated. Only the question text is sent to the search provider (DuckDuckGo, no key, by default); operators can disable web cross-reference entirely (`PAGR_WEB_CROSS_REFERENCE=false`), which restores sources-only chat with a plain "your sources don't cover this" refusal. This is a single search per turn for verification, not Deep Research or source discovery (still Phase 2): no crawling, no research reports, and web results never become sources automatically.

### 4.3 Highlights and specific replying

A highlight stores the source id, a text-quote anchor (exact text with surrounding context, plus offsets), a color, and an optional note, so it survives re-rendering. Selecting text and choosing Ask adds that range as priority context for the next message and as a citation target. Highlights are personal by default and can be shared with others on request. Citation navigation scrolls only and never creates a highlight.

### 4.4 BYOAI

On first launch and at sign-in, the user chooses between two paths. The interface never uses the words “local model”.

- **Use the model on this device (the default).** A small model runs on the user’s own phone or computer. No account, no cost. The model runs on the device after a one-time download; retrieval and saving still need the server, so Pagr is not an offline app. The app checks the device first and suggests bring-your-own when the device is too weak. Answers are simpler than with a stronger model.
- **Bring your own AI.** Two ways in, chosen after the first choice:
  - **Sign in** (limited providers): **Sign in with OpenRouter** (OAuth; the user's own OpenRouter credits, with free models available — verified working in production, connected with a model selected) and **Continue with ChatGPT** (the user's ChatGPT plan through OpenAI's Sign in with ChatGPT; open-source and self-hosted use is allowed now, the hosted site needs OpenAI's approval, so it is shown as coming soon there).
  - **Use an API key:** a provider dropdown — **NVIDIA**, **Google**, **Meta** (Muse Spark; preview, region limits may apply, charges after free credits), **OpenAI**, **OpenRouter**, **Anthropic** (native Messages API), **DeepSeek**, and **Custom** (any other OpenAI-compatible endpoint) — then paste the key, then pick a model from a dropdown filled from the provider's model list (a typed model id is the fallback when the list is empty or incomplete). More providers can be added to the dropdown over time; the UI never advertises how many are supported. An endpoint on the user's own machine (such as Ollama) stays available under Advanced and is called from the user's browser.

Rules: Pagr never pays for users’ model usage and aims for users to spend nothing. Credentials are encrypted at rest and never returned to the client. A chat or generation job always runs on the connection of the person who triggered it. Claude and Gemini consumer-subscription logins are not supported, because those providers prohibit third-party use. Chat history is never read through these connections; Pagr offers an MCP server and chat-export import instead (Phase 2). A hosted default model is deferred until premium revenue can fund it. A CLI-based login in the style of T3 Code (driving each provider’s official CLI) is desktop only. Full details are in docs/AI\_INTEGRATION\_PLAN.md.

### 4.5 Generation

Each generator is a template plus a structured output schema (JSON for quizzes, flashcards, tables, mind maps). Outputs are stored at notebook level with `notebook_id` and `created_by`, so several versions can coexist and be shared.

### 4.6 Groups and sync

- Notes use a CRDT (Yjs) over WebSockets for conflict-free multi-user editing. The Go server relays and persists opaque update blobs; merging happens in the TypeScript clients.
- Notebook-level material is visible and usable by all group members.
- Study progress (answers, scores, review schedule) is per user, even on shared material.
- Recipients (people with access who are not in the group) can view and use the notebook. Editing a notebook shared to a non-member is a premium feature planned after launch; those edits stay local, never sync back, and group members never see them.

### 4.7 Adaptive study

Adaptive study is a feature the user switches on and configures by choosing a mode. Scheduling mode uses spaced repetition: quiz and flashcard results update per-item memory state using FSRS and set each item’s next review date. Content adaptation mode adjusts quiz difficulty, explanation depth and next-step suggestions progressively as the user studies. Both modes draw on the same per-item memory tracking, which runs underneath. Aggregated events (weak topics, session length, best study hours) are summarized and fed to the model to tune difficulty and suggestions. Statistics find the patterns; the LLM acts on them.

### 4.8 Capture (camera and voice)

Capture is a first-class way to start, not an afterthought: from the notebook home and inside a notebook, the camera and mic actions sit beside manual notes. Camera capture photographs handwritten notes, textbook or board pages, and documents; OCR (in the extraction sidecar) turns the photo into editable text, the original image stays attached, and the result can be saved as a note or added as a source (chunked and embedded like any source, so it is citable). Voice capture records a voice note or dictates straight into a note; transcription (on-device where possible, otherwise the user's connected provider) is editable before saving and the audio stays attached. Both work offline-first where the device allows, queueing extraction/transcription until reconnected, and neither requires an AI connection to capture.

## 5. Permissions

| Action | Owner | Member | Recipient |
| --- | --- | --- | --- |
| View notes and material | Yes | Yes | Yes |
| Use quizzes, flashcards, etc. | Yes | Yes | Yes |
| Edit notes (synced to group) | Yes | Yes | Premium only (after launch); local, never synced |
| Generate new material | Yes | Yes | No |
| Manage access and members | Yes | No | No |

Rule of thumb: generation is allowed only on notebooks the user owns or is a member of. Roles are resolved per notebook from the user’s access record on that notebook, and one permission check on (user, notebook) guards every action.

## 6. Architecture

| Layer | Choice |
| --- | --- |
| Backend | Go: net/http with chi, pgx, sqlc, goose migrations. One binary with `serve`, `worker`, and `migrate` modes |
| API contract | OpenAPI spec; oapi-codegen for Go, openapi-typescript for the frontend |
| Database | Postgres with pgvector and full-text search |
| Job queue | River (Postgres-backed) for ingestion and generation |
| Extraction sidecar | Small Python service (PyMuPDF or Docling) for PDF parsing and OCR; yt-dlp for YouTube transcripts |
| Realtime | SSE for chat; WebSockets (coder/websocket) for note sync; Yjs on the clients |
| LLM providers | Go provider interface with adapters: OpenAI-compatible chat (server-pinned presets for NVIDIA, Google, Meta, OpenAI, OpenRouter, DeepSeek, plus custom endpoints), OpenAI Responses (ChatGPT plan usage), and Anthropic (native Messages preset) |
| Auth | Cookie sessions with argon2id; OpenRouter OAuth sign-in live in production; ChatGPT sign-in pending OpenAI approval |
| Storage | Local disk behind a `BlobStore` interface; S3-compatible later |
| Frontend | Vite, React, TypeScript, installable PWA (vite-plugin-pwa), TanStack Query, Zustand, Tailwind and shadcn/ui |
| Doc viewer and editor | PDF.js, TipTap |
| Diagrams | D3; Three.js for curated 3D |
| Proxy and packaging | Caddy, Docker and docker-compose; hosted alpha on boxd (2 vCPU / 8 GiB) at https://pagr.boxd.sh, auto-deployed from `main` within about 2 minutes |
| On-device model | WebLLM (WebGPU) in a Web Worker in the browser where WebGPU is available (preferred: faster, stronger tiers); browsers without WebGPU — Firefox on Linux today, where WebGPU is not enabled by default — get a WASM/CPU fallback (`@huggingface/transformers`, SmolLM2 360M Instruct q4, about 388 MB) in its own worker, slower with simpler answers. Matching TypeScript provider interface either way; device check before it is offered, and only storage too low for the download is unsupported |

Go is the main backend language. Python is used for separate services where deep logic, heavy parsing or ML work calls for it, decided per component, and never for the core API. Repo layout: `/backend` (Go), `/web` (React), `/sidecar` (Python extractor), `/api` (OpenAPI spec).

## 7. Data model (initial)

- `users`
- `groups`, `group_members` (a shortcut: sharing a notebook to a group adds its members to that notebook)
- `notebooks` (owner\_id, instructions, language, access\_mode: invite\_only or link)
- `notebook_access` (notebook\_id, user\_id, role: owner, member or recipient, added\_by); the source of truth for every permission check
- `sources` (notebook\_id, type, status, summary, key\_topics)
- `chunks` (source\_id, text, embedding, embedding\_model, position)
- `notes` (notebook\_id, author\_id, content or Yjs state)
- `highlights` (source\_id, user\_id, anchor, color, note, shared flag)
- `chats`, `messages` (citations stored as chunk references)
- `outputs` (notebook\_id, created\_by, kind, payload, version)
- `provider_connections` (user\_id, provider, kind: openrouter, meta, chatgpt\_plan, api\_key or local\_endpoint; adapter; base\_url; encrypted credential; status)
- `quiz_items`, `review_state` (per user, FSRS fields)
- `events` (user\_id, type, payload, timestamp), append-only

## 8. Non-functional requirements

- **Security:** keys encrypted at rest and shown masked, secrets never logged or returned, per-notebook authorization on every endpoint. Named API-key providers are pinned server-side to their known hosts (the client sends only a provider id); custom endpoints are SSRF-validated.
- **Privacy:** behavioral data is per user, exportable and deletable.
- **Cost control:** generation and chat run on the caller’s key; per-user rate limits. Pagr minimizes provider requests (batched generation, cached and shared outputs, lazy per-source summaries on free tiers, local embeddings in the sidecar) because free tiers allow only tens to a few thousand requests a day.
- **Performance:** ingestion is asynchronous; first token of a chat answer should stream quickly.
- **Reliability:** failed ingestion is retryable and visible to the user.
- **Accessibility:** keyboard navigation, readable highlight colors, voice features optional.

## 9. Licensing and ownership

- License: AGPL-3.0-only, with an SPDX header on source files.
- Premium features, if any, live in a separate directory under a commercial license (open core).
- Maintain sole copyright: require a CLA before accepting outside contributions, get written assignment for any collaborator code or design, and check employer and university IP policies.

## 10. Open decisions

| Question | Status |
| --- | --- |
| Platforms | Decided: web first, installable as a PWA on mobile; native Android (Kotlin) after launch; desktop later |
| Backend stack (Go, chi, pgx, sqlc, goose, River, OpenAPI codegen, Python extraction sidecar) | Decided; Python services for deep logic are added per need |
| Highlights in shared notebooks | Decided: personal, shareable on request |
| Recipient edits on shared notebooks | Decided: locked at launch; editing a shared notebook as a non-member is a premium feature after launch |
| Infographics in the generation list | Decided: included |
| Audio overviews, video overviews | Decided: not planned |
| Public notebooks | Open: recommend deferring until after launch |
| Adaptive study scope: scheduling, content adaptation, or both | Decided: a user-selectable feature with two modes, scheduling and content adaptation. Open: whether both can be on at once |
| Product name | Decided: PAGR |
| Sign in with ChatGPT plan usage for the hosted product | Pending: hosted apps need OpenAI approval; open-source and locally hosted use is allowed now. Hosted UI shows ChatGPT sign-in as coming soon until approval lands. OpenRouter sign-in is live and verified in production |
| Default AI at launch | Decided: the on-device model (no cost), with a two-path launch choice screen |
| Bring-your-own options at launch | Decided: sign-in for OpenRouter (live, verified in production) and ChatGPT (coming soon, pending OpenAI approval); API-key provider dropdown (NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom OpenAI-compatible endpoint) -> paste key -> model dropdown. Advanced: endpoint on the user's own machine |
| Hosted default model | Decided: deferred until premium revenue can fund it |
| CLI-based provider login (T3 Code style) | Decided: desktop only, later |

## 11. Milestones

Milestones 1–7 are deployed in the alpha (Phases 0–13, live at https://pagr.boxd.sh since 2026-12-30, `main` auto-deploying within about 2 minutes; 2026-12-31 audit optimisations shipped). Milestone 8 (Phase 2, then Phase 3) remains ahead — ready to start when the owner gives the go-ahead, not started yet.

1. Repo, license, Docker setup, OpenAPI spec, schema and migrations, auth.
2. Ingest a PDF and URL, embed, retrieve via plain endpoint.
3. Cited streaming chat, source toggles, per-notebook instructions.
4. UI: source sidebar, viewer, chat pane, notes editor.
5. Highlighting, specific replying, save-to-note.
6. Launch choice screen, AI connections (sign-in: OpenRouter live in production, ChatGPT coming soon pending OpenAI approval; API-key provider dropdown: NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom), on-device model, and model switching.
7. Basic generation set, multi-language.
8. Phase 2 features, then Phase 3.
