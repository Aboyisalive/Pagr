# PAGR: Frontend Plan

Companion to `SPEC.md`, `MVP_BUILD_PLAN.md` (Phases 6 to 11A) and `AI_INTEGRATION_PLAN.md`.

> **Status (2026-12-31): F1–F9 shipped in the live alpha** (https://pagr.boxd.sh). F10 camera/voice capture is post-MVP: entry points labelled "Soon", ready to build next, not started. This file is now the as-built record plus the F10 plan.
Where this file differs from them on the items in sections 5 and 6, this file wins.

## 1. Stack

- Vite, React, TypeScript (strict), React Router
- TanStack Query (server state), Zustand (UI state)
- Tailwind, shadcn/ui
- PDF.js (source viewer), TipTap (notes)
- `react-i18next`: every string goes through `t()`, English only for now
- `@mlc-ai/web-llm` in a Web Worker (on-device model, WebGPU, preferred), plus `@huggingface/transformers` in its own worker as the WASM/CPU fallback for browsers without WebGPU (Firefox on Linux): SmolLM2 360M Instruct q4, about 388 MB, slower and simpler. Both lazy-loaded, out of the main bundle and PWA precache; the device check offers only the fallback model there, never WebGPU tiers that cannot run
- `vite-plugin-pwa`
- `openapi-typescript` + `openapi-fetch`, generated from `api/openapi.yaml`; mutating calls send `X-Pagr-CSRF`

## 2. Rules

- Mobile-first. Everything works at 360px.
- Dark by default; light and follow-device themes supported. No green.
- Never cache API responses that hold user data.
- The interface never says "local model".
- Highlights are personal.
- The UI shows only what the user's role allows.

Brand tokens, kept in one file:

| Token | Value |
|---|---|
| Background | `#1A0508` |
| Crimson | `#C8102E` |
| Off-white | `#EDEAE6` |
| Accent | `#D9D5D2` |

Contrast: crimson on the background is too faint for small text. Use crimson as a fill with off-white text, including citation chips. Status chips carry an icon and a label.

Logo/wordmark assets live in `assets/` and `web/public/`; the floating header shows the coloured logo + PaGR name (icon only on mobile landing).

## 3. Screens and layout

1. Sign up and sign in
2. Launch choice (first launch, and when there is no working AI connection)
3. Notebook list
4. Notebook workspace: Sources, Chat, Notes, Outputs
5. Settings: connections, model defaults, language, summaries, notebook instructions

- **Desktop:** Sources left, Chat center, Studio (Studio/Notes/Highlights) right; notebook Settings sits with Sources on the left.
- **Mobile:** segmented tabs, genuinely different from desktop. The source viewer opens full screen, and Back returns to the same place in chat.
- **Header:** no top bar — a clean floating header (logo/name left; search, view toggle, settings gear, account avatar right) on notebooks home and Connect, with solid settings/account dropdowns. Theme submenu: Dark / Light / Follow device. All dropdowns are custom components, not native selects.
- **Chat:** answers render Markdown with compact citations; clicking a citation scrolls the source viewer to the passage and never auto-highlights it — only user-created highlights are marked. Markdown sources render formatted in the viewer.
- **Performance/a11y as built:** route code-splitting, lazy Notes/Tiptap, modal focus traps, PWA self-update hourly and on tab focus.

## 4. Build order

Before F1: `api/openapi.yaml` must exist. Where a backend endpoint is not ready, mock it. (Historical: F1–F9 now run against the real backend.)

| Step | Build | Done when |
|---|---|---|
| F1 | App shell, tokens, API client, sign up, sign in, PWA base | A user can sign in on a phone |
| F2 | Notebook list: create, rename, delete | Notebooks persist after reload |
| F3 | Basic model connection: provider dropdown, paste a key, test, pick a model from the model dropdown | A model is connected |
| F4 | Sources and chat: add, status, toggle, streaming, citations, stop | A question gets a cited answer |
| F5 | Notes: TipTap, autosave, save from chat | Notes work with zero sources |
| F6 | Source viewer highlights, Ask, Save to note | Highlights survive a reload |
| F7 | Outputs: summary, study guide, FAQ, briefing | Several versions coexist |
| F8 | Launch choice (on-device vs BYO), Connect steps (sign-in vs API-key provider dropdown -> key -> model dropdown), usage meter | Both paths are reachable |
| F9 | On-device model: device check, download manager, short prompts; no WebGPU (e.g. Firefox on Linux) classifies `limited` with the processor fallback instead of unsupported | A cited answer comes from the device, including in Firefox via the slower fallback |
| F10 | **Capture (important):** camera photo notes/sources with OCR review, mic voice notes/dictation with transcript review; entry points on notebook home bottom bar and in-notebook | A photographed page and a spoken note each become an editable, citable note/source |

Without a connection, the chat composer is disabled and shows "Connect a model".

Chat streaming: read the SSE stream with `fetch`, not `EventSource`. Events: `token`, `citations`, `done`, `error`.

Not in this MVP: flashcards and quizzes, mind maps and diagrams, group sync, sharing UI, premium, native Android. Camera capture and voice/mic capture are important planned features (F10, SPEC 4.8): the home bottom-bar camera/mic actions ship labelled "Soon" until F10 lands, then open capture directly. Mobile uses the device camera/mic via `getUserMedia`/file capture with permission prompts and a gallery/recording fallback; desktop offers webcam, drag-drop image, and mic recording.

## 5. Frontend issues and fixes

### 5.1 Accounts and launch copy

- PAGR has its own accounts (email and password). "Sign in with Google" is not in the MVP.
- The on-device card reads: "Runs on your phone or computer. No AI account needed. No cost. Answers are simpler."
- Remove "works offline": retrieval and saving still need the server. Show "You're offline" as its own state, separate from "No model connected".

### 5.2 Summaries

- No summary is made when a source is added.
- Each source has a "Generate summary" button (summary and key topics).
- An "always summarize new sources" setting may exist, off by default.

### 5.3 Model before chat

F3 comes before F4 (see build order). F8 later adds the full connection screens.

### 5.4 PDF highlighting

The problem: the server reads a PDF's text to index it, and the browser reads it again to display it. The two readings can differ in spaces, line breaks and hyphens, so "characters 120 to 180" may point at the wrong words.

The fix: locate passages by their words, not their positions.

1. Store each highlight as `quote`, `prefix`, `suffix`, `page`, with `start` and `end` optional.
2. Before matching, normalize both texts: collapse whitespace, rejoin hyphenated line breaks, unify Unicode forms.
3. Find the quote on that page, using prefix and suffix to pick between repeats.
4. If it is not found, open the page and say the passage could not be marked.
5. Citations use the same matching. The backend sends the full cited text plus `char_start` and `char_end`.

Test this on five varied PDFs before starting F6.

## 6. Backend work

### 6.1 Needed before F9: saving on-device work

On-device results are made in the browser, but the current endpoints only queue server jobs. Add:

| Endpoint | Purpose |
|---|---|
| `GET /notebooks/{id}/generation-context?source_ids=&max_tokens=` | Source text in sections, with a citation map |
| `POST /notebooks/{id}/outputs/client` | Save an output: kind, title, language, payload, source_ids, model |
| `POST /sources/{id}/summary/client` | Save a summary: summary, key_topics, model |

Each needs the usual permission and CSRF checks, and none calls a provider. Chat already has `/retrieve` and `/messages/client`.

### 6.2 After the frontend

- [ ] **OAuth callbacks:** the env file points to frontend routes, the API defines server routes. Use the server routes, then redirect to the app. The service worker must not intercept `/api`.
- [ ] **Feature flags:** add `GET /config` so the UI can show "Coming soon" and "Preview". Use one name for the ChatGPT flag.
- [ ] **Regenerate:** add an endpoint that replaces the answer without duplicating the question. Hide the button until then.
- [ ] **On-device context:** cap chunks near 500 tokens (3 to 4 chunks) and history at about 2 turns, to stay within 4,096 tokens.

The first two affect F8, so until they are done, F8 runs against mocks.

### 5.5 Provider selector flow (Phase 11 follow-up)

One decision at a time, same flow on desktop and mobile (cards side by
side on desktop, stacked on mobile):

1. **Where should PaGR think?** On this device vs bring your own AI.
   The launch screen shows only this first choice; BYO continues on
   Connect a model.
2. **How do you want to connect?** Sign in (ChatGPT, OpenRouter —
   labelled as limited to a few providers) vs use an API key.
3. **Use an API key:** provider dropdown (NVIDIA, Google, Meta, OpenAI,
   OpenRouter, Anthropic, DeepSeek, Custom OpenAI-compatible endpoint), paste the key, test,
   then a model dropdown from the provider's model list (searchable,
   free first) with a typed model id fallback. The endpoint-on-your-own
   -machine form is an Advanced disclosure inside this path.

Consent (once per provider), masked connections, set-as-default, the
usage meter and friendly provider errors stay as built in Phase 11.
Old anchors keep working: `#on-device`, `#sign-in`, `#meta` (BYO ->
API key -> Meta preselected), `#advanced` (Custom preselected),
`#byo` / `#api-key`.
