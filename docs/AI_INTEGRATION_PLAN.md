# PAGR: AI Integration Plan

Audience: the coding agent building PAGR, and the owner.
Companion documents: `docs/SPEC.md` (product spec), `docs/MVP_BUILD_PLAN.md` (build plan).
Research date: December 2026. **Status (2026-12-31): alpha live at https://pagr.boxd.sh** (deployment/alpha, not public launch). OpenRouter sign-in verified in production; hosted ChatGPT Coming soon pending OpenAI approval; on-device WebGPU tiers + Firefox WASM fallback shipped. Provider terms and APIs change. Every item marked **VERIFY** must be checked against the provider's current docs before implementing.

---

## 1. Goals and principles

1. **Nobody pays by default.** PAGR never pays for users' model usage. Users should be able to use PAGR at zero cost. If money is spent at all, it is the user's own, on their own account, and as small as possible.
2. **Two paths on the first screen:** use the model on this device, or bring your own AI.
3. **No terms-of-service games.** Only use official programs. No scraping consumer logins, no reusing another app's OAuth client.
4. **One interface, many providers.** The rest of the app never knows which provider answered. It talks to a `Provider` interface (server side in Go, and a matching one in the browser in TypeScript).
5. **Privacy honesty.** Tell users where their text goes before it goes there.
6. **Never silently switch providers.** If a provider fails, show the error and offer alternatives. Do not quietly send data somewhere else.
7. **Degrade gracefully.** Small on-device models are weaker. Prompts, context size, and expectations adapt to the connection in use.

### Wording rule

The interface never says "local model", "LLM", or "WebGPU" to ordinary users. Use: **"Use the model on this device"** and **"Bring your own AI"**. Technical terms live only under Advanced settings.

---

## 2. Launch choice screen

Shown (a) after first sign-up and (b) at sign-in whenever the user has no working connection. It can be reopened any time from Settings. A "Decide later" link goes to the notebook list with a banner.

```
How do you want PAGR to think?

[ Use the model on this device ]            [ Bring your own AI ]
  Runs on your phone or computer.             Sign in, or paste an API key
  No account. No cost.                        from a provider you already use.
  Simpler answers.                            [Bring your own AI]
  [Check my device]
```

### 2.1 Card behavior

- **Device card.** Runs the device check (section 5.1.2) when the screen opens. Result states:
  - `good`: button reads "Set up on this device".
  - `limited`: button reads "Set up (may be slow)" with a one-line warning.
  - `unsupported`: the button is disabled, with copy "This device can't run it. Bring your own AI instead." and the other card is highlighted.
- **Bring your own AI card.** One action into the Connect flow, where the second choice is **Sign in** vs **Use an API key**:
  - **Sign in** is limited to a few providers: Continue with ChatGPT (availability badge "Coming soon" when its flag is off, else "Preview") and Sign in with OpenRouter. The UI says plainly that sign-in only works with a few providers right now.
  - **Use an API key** is a provider dropdown (NVIDIA, Google, Meta — "Preview" badge, OpenAI, OpenRouter, Anthropic, DeepSeek, Custom OpenAI-compatible endpoint), then paste the key, then a model dropdown filled from the provider's `/models` list with a typed-model-id fallback. The endpoint-on-your-own-machine form lives under Advanced inside this path.
  - The UI never advertises how many providers are supported; providers are added to the dropdown over time.
- **Both can be configured.** The user can set up the on-device model and one or more provider connections. A default is chosen automatically (the most recently connected provider if any, else on-device) and can be changed in the model picker.

### 2.2 State machine

```
no_connection -> chooser
chooser -> device_setup -> downloading -> ready(on_device)
chooser -> byo -> sign_in (chatgpt | openrouter) -> ready(provider)
chooser -> byo -> api_key -> provider_dropdown -> paste_key -> test
        -> model_dropdown (or typed model id) -> ready(provider)
ready -> (provider error) -> error_banner with actions: retry | switch | disconnect
```

---

Provider and model pickers are custom dropdown components (not native `<select>`); the model list is searchable with a typed-id fallback.

## 3. Provider matrix

| Option | Who pays | How the user connects | Where requests run | Availability in alpha |
|---|---|---|---|---|
| On-device model | Nobody | None (device check, then model download) | In the user's browser (WebGPU Web Worker preferred; WASM/CPU fallback worker without WebGPU, e.g. Firefox on Linux) | Yes; slower fallback where WebGPU is missing |
| Continue with ChatGPT | The user's existing ChatGPT plan | Sign in with ChatGPT (OAuth + PKCE) with ChatGPT plan usage | PAGR server calls the Responses API with the user's token | Behind a flag. Open-source and locally hosted apps are supported now. Hosted/commercial apps need OpenAI's approval (interest form) |
| Sign in with OpenRouter | The user's OpenRouter credits (free models available) | OAuth PKCE returns a user-controlled API key | PAGR server | Live — sign-in verified in production 2026-12-30 (connected, model selected) |
| Meta Muse Spark | The user's Meta Model API credits | API-key dropdown: Meta; paste a key from dev.meta.ai (not a login) | PAGR server | Yes, as Preview. Region limits may apply |
| NVIDIA / Google / OpenAI / OpenRouter / Anthropic / DeepSeek API key | The user (free tiers where offered) | API-key dropdown: pick provider, paste key, pick model from dropdown | PAGR server | Yes |
| Custom OpenAI-compatible endpoint | The user | API-key dropdown: Custom; adapter + base URL + key (Anthropic adapter also available) | PAGR server | Yes |
| Endpoint on your own machine (Advanced) | The user | URL, such as Ollama on their own machine | **Browser** (see 5.5) | Yes |
| Claude or Gemini consumer subscriptions | n/a | **Not supported** (providers prohibit third-party use) | n/a | No |
| T3 Code style CLI bridge | The user's own subscription via their own CLI | Sign in to the official CLI on their machine | The user's machine | **Desktop app only, later** |

---

## 4. Architecture

### 4.1 Two Provider interfaces, one contract

**Server (Go)**, used for chat, generation jobs (River), summaries:

```go
type Provider interface {
    Kind() ProviderKind
    Capabilities() Capabilities
    Chat(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
    Complete(ctx context.Context, req ChatRequest) (*Completion, error)
    ListModels(ctx context.Context) ([]Model, error)
}

type Capabilities struct {
    Streaming     bool
    JSONSchema    bool   // structured output
    ModelList     bool
    MaxContext    int    // tokens, best known
    Free          bool   // no marginal cost to the user
}

type ProviderKind string // openai_chat | openai_responses | anthropic | on_device | local_endpoint | cli_bridge (reserved)
```

**Browser (TypeScript)**, used for the on-device model and local endpoints:

```ts
interface BrowserProvider {
  kind: 'on_device' | 'local_endpoint'
  capabilities(): Capabilities
  chat(req: ChatRequest, signal: AbortSignal): AsyncIterable<StreamEvent>
  complete(req: ChatRequest, signal: AbortSignal): Promise<Completion>
  listModels(): Promise<Model[]>
}
```

Shared shapes (`ChatRequest`, `StreamEvent`, error codes) are defined once in the OpenAPI spec and generated for both languages.

### 4.2 Adapters

| Adapter | Used for | Notes |
|---|---|---|
| `openai_chat` | NVIDIA, Google, Meta, OpenAI, OpenRouter, DeepSeek presets, custom OpenAI-compatible endpoints | Chat Completions format, SSE streaming. Configurable base URL, headers, model id |
| `openai_responses` | ChatGPT plan usage | Different request and stream format from Chat Completions. Needs its own adapter |
| `anthropic` | Anthropic API-key preset (and custom Anthropic endpoints) | Native Messages API (`x-api-key` + `anthropic-version` headers, `/v1/messages`, `/v1/models`), SSE streaming. No JSON-schema structured output: such requests fail as `unsupported_request` rather than being silently ignored |
| `on_device` (browser) | On-device model | WebLLM engine in a Web Worker where WebGPU exists; Transformers.js WASM/CPU engine in its own worker otherwise. One `streamOnDevice` surface, routed by the stored model id |
| `local_endpoint` (browser) | Ollama and similar on the user's machine | Browser calls the endpoint directly |
| `cli_bridge` | Desktop only, later | Reserved, not implemented |

### 4.3 Where each call runs

- **Server side** (key stored encrypted): ChatGPT, OpenRouter, and every API-key dropdown provider (NVIDIA, Google, Meta, OpenAI, OpenRouter, Anthropic, DeepSeek, custom). This lets River generation jobs run even if the user closes the tab.
- **Browser side**: on-device model and local endpoints. Generation for these runs in the browser, and the finished output is saved through the normal outputs API. Chat messages from these paths are saved through the normal messages API, and the server never calls a provider for them.

### 4.4 Routing and fallback

- Each request carries a `connection_id` (or `on_device`). The server resolves it to a provider, checking that the connection belongs to the requesting user.
- There is a per-notebook "last used connection" and a user default.
- On provider failure the API returns a typed error: `auth_failed`, `no_credits`, `rate_limited`, `model_unavailable`, `upstream_error`, `unsupported_request`, `region_blocked`. The UI maps each to an action (reconnect, add credits, wait, choose another model, switch connection).
- No automatic cross-provider fallback. The UI offers "Try with the on-device model" as a button, never as a silent retry.

### 4.5 Prompt adaptation by capability

| Situation | Chunks in context | Output style |
|---|---|---|
| Strong remote model | Top 8 | Full-length, structured |
| Free-tier remote model | Top 6 | Moderate length, one request per output |
| On-device model | Top 3 to 4, each trimmed | Short answers; long outputs built per section and stitched |

---

## 5. Provider specifications

### 5.1 On-device model

**What it is:** a small open model that runs on the user's own phone or computer inside the browser or installed PWA. WebGPU is preferred (faster, stronger tiers); browsers without WebGPU get a WASM/CPU fallback that is slower with simpler answers but actually runs there. No account, no server cost, runs on this device (retrieval/saving still need the server) after the first download.

**Facts (verified December 2026, re-check at implementation):**
- WebLLM (`@mlc-ai/web-llm`, version 0.2.85 at the time) is WebGPU-only, offers an OpenAI-shaped `chat.completions.create()` API, and ships about 163 prebuilt model builds.
- WebGPU support: Chrome and Edge 113+ on desktop, Chrome on Android 121+, Safari 26 on macOS and iOS, Samsung Internet 25, Firefox 141+ on Windows and 145/147+ on Apple Silicon Macs. **Firefox stable on Linux does not enable WebGPU by default** (Nightly only), and WebLLM has no WASM path — so without a fallback, Firefox/Linux users were told to switch browsers. That is the gap the fallback closes.
- WASM fallback (implemented 2026-12-30, `feat/phase-11`): `@huggingface/transformers` 4.4.0, dynamically imported inside its own Web Worker (`wasmWorker.ts`), out of the main bundle and PWA precache like WebLLM. One model only: `HuggingFaceTB/SmolLM2-360M-Instruct`, dtype `q4`, device `wasm`, about 388 MB download, stored under a distinct `wasm:`-prefixed id so routing is explicit and a downloaded WebGPU model is unaffected. ONNX Runtime WASM binaries are self-hosted (not the library's CDN default) and excluded from the precache; weights are cached by the library in the Cache API (`transformers-cache`), and remove deletes those entries. Measured 2026-12-30 in Zen 1.28b (Firefox 162, Linux, `navigator.gpu` absent, separate headless profile, i5-1235U under load): setup offered with processor copy, worker download to ready in about 70 s, panel download + warm-up to Ready, cached reload still Ready, and a short cited-style answer streamed (first token about 6 s, complete in about 16 s). That is slow — honest `limited` copy, never a speed promise; idle-machine and phone timing still owed. Two Firefox traps found by that check: its storage estimate reported a 781 MiB quota with tens of GB free (so the fallback storage headroom is 100 MB, not 500 MB), and `navigator.storage.persist()` shows a permission prompt (so setup must not await it).
- Rough sizes (4-bit): Qwen3 0.6B about 335 MB download and about 1.4 GB GPU memory; Llama 3.2 1B about 695 MB download and about 880 MB GPU memory; Qwen3.5 2B about 1.06 GB download and about 2.2 GB GPU memory. Llama 3.2 3B and similar are larger.
- Weights are cached in the browser (IndexedDB or Cache API), so the download happens once.

#### 5.1.1 Setup steps (implementation)

1. Add `@mlc-ai/web-llm`. Run the engine inside a **dedicated Web Worker** (WebLLM supports this) so the UI never freezes. Add `@huggingface/transformers` for the no-WebGPU fallback, likewise in its own worker, with token streaming (`TextStreamer`), temperature 0.3, the same max-token caps, and abort/cancel by terminating the worker.
2. Wrap the engine in the `BrowserProvider` interface (streaming tokens, abort via `AbortSignal`).
3. Put the model list in a **config file** (`web/src/config/ondevice-models.ts`), not in code paths:

```ts
export const ONDEVICE_MODELS = [
  { tier: 'S', id: '<verify: Qwen3 0.6B q4 id>', approxDownloadMB: 335,  minMemoryMB: 1400, ctx: 4096 },
  { tier: 'M', id: '<verify: Llama 3.2 1B q4 id>', approxDownloadMB: 695, minMemoryMB: 900,  ctx: 4096 },
  { tier: 'L', id: '<verify: Qwen3.5 2B or Llama 3.2 3B q4 id>', approxDownloadMB: 1060, minMemoryMB: 2200, ctx: 4096 },
]
```

   Model ids must come from the current WebLLM prebuilt model list. Check each model's license before shipping it.
4. Download manager: size shown up front, "use Wi-Fi" suggestion, progress bar, pause and resume where the engine allows, retry on failure, request persistent storage (`navigator.storage.persist()`), "Remove downloaded model" in Settings, and a storage-low warning.
5. Health: run a one-sentence warm-up generation after the download to confirm it works, and record tokens per second.

#### 5.1.2 Device check

Classify the device before offering the option:

```
checks:
  hasWebGPU = 'gpu' in navigator
  adapter   = await navigator.gpu.requestAdapter()   // null means processor fallback
  limits    = adapter.limits (maxBufferSize, maxStorageBufferBindingSize)
  memory    = navigator.deviceMemory (approximate, may be missing)
  storage   = (await navigator.storage.estimate()).quota - usage
  benchmark = optional: tiny matmul or 1-token generation timing after model load

classification:
  unsupported: storage under the offered model's size + 500 MB (the only hard floor)
  limited:     no WebGPU or no adapter (processor fallback, reason `wasm`),
               deviceMemory <= 4, benchmark under ~5 tokens/s, or iOS (per-tab memory risk)
  good:        otherwise
tier selection:
  unsupported -> none
  limited     -> fallback model when reason is `wasm` (the only choice offered there;
                 never WebGPU tiers that cannot run), else tier S (or M if memory allows)
  good        -> tier M by default; tier L if memory >= 8 and benchmark is high
```

Thresholds are starting points. Record real-world results in `events` (`ondevice_check`) so they can be tuned.

#### 5.1.3 Quality and limits (be honest in the UI)

- Small models are weaker at long, cited answers. Use short context, strict instructions ("answer only from the sources, cite with [n]"), low temperature, and a maximum output length.
- Long outputs (study guide, briefing) are generated **per section** and stitched together in the browser.
- Multi-language quality varies by model. Mark languages as "best effort" on this path.
- Heat and battery: pause generation when the tab is hidden for long, and warn when the battery is low if the Battery API exists.
- iPhone caution: per-tab memory limits can kill large models. Default iOS to tier S or M, and handle the "page reloaded" case by retrying with a smaller tier.
- Embeddings stay server-side in the Python sidecar (local multilingual model), so retrieval quality does not depend on the chat model.

#### 5.1.4 Tests

- Unit: device classification with mocked capabilities.
- Contract: the on-device provider passes the same provider contract suite as remote providers (streaming, abort, error mapping).
- E2E: Playwright with a mocked engine. Manual matrix: recent Chrome on Android, Safari 26 on iPhone, one low-end Android phone, Chrome on desktop, Firefox on Linux (fallback setup offered, download, warm-up, answer, remove).

---

### 5.2 ChatGPT (Sign in with ChatGPT, ChatGPT plan usage)

**What it is:** OpenAI's official program that lets a user sign in with ChatGPT and let an app use their ChatGPT plan for AI requests, with no API key.

**Facts (verified December 2026, re-check at implementation):**
- Eligible users are ChatGPT Plus and Pro. Usage counts against the user's plan, and users can see per-app usage and set a weekly limit for each app in ChatGPT settings.
- It does **not** give access to the user's ChatGPT conversations or memory, and does not give access to their API key.
- Availability: ChatGPT plan usage is open to open-source partners. OpenAI's open-source docs explain it for **open-source and locally hosted apps**, and say that for a **paid or remotely hosted** app you must complete OpenAI's interest form (`https://openai.com/form/sign-in-with-chatgpt-interest/`). Sign-in itself is in a limited trial for selected commercial partners.
- **Consequence for PAGR:** self-hosted installs and the future desktop app qualify under the open-source path. The hosted pagr website counts as remotely hosted and needs OpenAI's approval. Treat the hosted button as "Coming soon" behind a feature flag until approved.

#### 5.2.1 Flow (open-source path; VERIFY every detail against the current docs)

1. **Host id:** generate and persist a stable, opaque `ext_agent_host_id` (format `urn:uuid:...`) for each host. For a server deployment, there is one id per deployment. Never reuse a host id across hosts.
2. **First registration:** open the browser to OpenAI's authorize endpoint using OpenID Connect with PKCE and:
   - `client_id=dynamic_agent_client`
   - `agent_name_hint=PAGR` (use it consistently and only on first registration)
   - `ext_agent_host_id=<host id>`
   - scopes: `openid profile email offline_access resource.invoke chatgpt.tokens.use.direct`
   - `resource=https://api.openai.com/v1`
   - PKCE challenge, `state`, and `nonce`
3. The user signs in, picks a workspace, and approves ChatGPT plan usage. The callback returns a code and the **issued `client_id`** (looks like `oaiapp_...`). **Save the issued client id.** Never save `dynamic_agent_client`. If the callback has no issued id, treat registration as incomplete.
4. **Exchange the code** for tokens (no client secret and no partner API key in this flow).
5. **Validate** the ID token: signature against OpenAI's published JWKS, issuer, audience equals the issued client id, expiry, and the saved nonce. Check that the granted scopes include `chatgpt.tokens.use.direct`. A valid ID token alone does not authorize plan usage.
6. **Store** credentials (ID token claims, access token, refresh token, expiry, scopes, issued client id, host id, verified account identity) encrypted, one record per issued client id.
7. **Reauthorize** later with the saved issued client id (not `dynamic_agent_client`).
8. **Refresh** tokens before expiry (about an hour lifetime was shown; refresh tokens rotate, so persist the new one atomically and guard with a per-connection lock).

#### 5.2.2 Inference

- Call the **Responses API** (`https://api.openai.com/v1/responses`) with `Authorization: Bearer <access token>`, `store: false`, `stream: true`, and process the stream through `response.completed`.
- List the models available to the user's plan from the plan model catalog endpoint (see the "Models and inference" doc). Show only those. Cache the list briefly.
- The preview rejects some request parameters and tools. **VERIFY the "Preview limitations" page** and strip unsupported fields in the `openai_responses` adapter, and report `unsupported_request` clearly instead of failing silently.
- Map errors: declined consent, revoked sessions (force reconnect), usage limit reached (tell the user the plan or the per-app cap is exhausted), request failures.

#### 5.2.3 UX rules

- Use the labels **Continue with ChatGPT** or **Sign in with ChatGPT**, approved OpenAI branding, and comparable visual weight to other sign-in options (follow the UI/UX guidelines page).
- Explain plainly: "Uses your ChatGPT plan. PAGR cannot see your ChatGPT chats."
- Show per-app usage guidance: point users to ChatGPT Settings > Usage to cap PAGR's usage.
- Provide Disconnect, which deletes stored tokens and, where available, revokes them.

#### 5.2.4 Approval and rollout

- [ ] Submit OpenAI's interest form for the hosted app as soon as the production domain exists. Record the date and any correspondence in `docs/`.
- [ ] Build and test the full flow now behind `PAGR_CHATGPT_SIWC_ENABLED`.
- [ ] Hosted button shows "Coming soon" until approval. Self-hosters can enable the flag themselves.
- [ ] Open question for the owner: whether performing the sign-in and requests from the user's own browser (so each user's browser acts as the host) is permitted under OpenAI's terms and technically possible (CORS). Do **not** assume it. Ask OpenAI in the interest form.

---

### 5.3 OpenRouter

**What it is:** a router with one API for many models. The user signs in to OpenRouter and PAGR receives an API key tied to that user's own OpenRouter account. Usage bills to the user's own credits, so PAGR pays nothing. OpenRouter also lists some free models.

**Facts (from OpenRouter's OAuth docs):** PKCE flow, S256 recommended, localhost callbacks supported, codes expire after 10 minutes, optional `state` is returned unchanged on the callback.

#### 5.3.1 Flow

1. `GET /api/v1/connections/openrouter/start` (authenticated):
   - generate a random `code_verifier` (43 to 128 characters) and `state`
   - store both server-side, keyed to the user's session, with a 10-minute expiry
   - compute `code_challenge = base64url(SHA-256(code_verifier))`
   - redirect to `https://openrouter.ai/auth?callback_url=<PAGR_OPENROUTER_CALLBACK_URL>&code_challenge=<challenge>&code_challenge_method=S256&state=<state>&key_label=PAGR`
2. The user signs in and authorizes. OpenRouter redirects to the callback with `code` and `state`.
3. `GET /api/v1/connections/openrouter/callback`:
   - check `state` matches the stored one (CSRF protection) and the user is the same
   - `POST https://openrouter.ai/api/v1/auth/keys` with JSON `{ "code", "code_verifier", "code_challenge_method": "S256" }`
   - response contains `key`
   - encrypt and store it as a `provider_connections` row (`kind = openrouter`)
   - delete the stored verifier and state
4. Return the user to the app with a success state.

Error handling: `400` method mismatch, `403` invalid code or verifier or expired code (restart the flow), `405` wrong HTTP method.

#### 5.3.2 Inference

- Use the `openai_chat` adapter with base URL `https://openrouter.ai/api/v1` and `Authorization: Bearer <key>`. Optionally send attribution headers (`HTTP-Referer`, `X-Title`) per OpenRouter's current docs.
- `ListModels` for the picker. Mark free models (those with a `:free` suffix or zero pricing in the model list).
- Error mapping: `401` means reconnect, `402` means no credits (show an "add credits or use a free model" action), `429` means rate limited (honor `Retry-After`, back off).

#### 5.3.3 Free models

- Earlier research found free model limits of roughly 20 requests per minute and 50 per day (higher after a small credit purchase), and that some free endpoints may use prompts for training. **VERIFY the current numbers.** Show a clear notice on free models: "Free models may keep or learn from what you send."
- Free tiers allow few requests, so see section 7 (frugality).

---

### 5.4 Meta (Muse Spark)

**What it is:** Meta's Model API for Muse Spark models. It is not a login. The user creates an API key at the Meta developer site and pastes it into PAGR.

**Facts (verified December 2026, re-check at implementation):**
- Base URL `https://api.meta.ai/v1`, bearer-token auth (the key is commonly called `MODEL_API_KEY`), model id such as `muse-spark-1.1` (other ids exist; list models at runtime).
- OpenAI-compatible (Chat Completions and Responses) and also an Anthropic-compatible Messages endpoint.
- **Public preview.** Launched for US developers. One source reported it was not yet open to the EU, while Meta's own page later mentioned expanded global access. Treat region availability as unknown and show a clear message when a key or region is rejected.
- Pricing reported at about $1.25 per million input tokens and $4.25 per million output tokens, with a reported $20 of free credits for new API accounts. **VERIFY**, since this is not free after credits run out.

#### 5.4.1 Implementation

- [ ] Use the `openai_chat` adapter with a `meta` preset (base URL, default model, brand name).
- [ ] Key entry screen: short guide ("Create a key at dev.meta.ai, then paste it here"), a Test button (calls `ListModels`), and masked storage afterwards.
- [ ] Copy that is honest: "Meta's API is in preview, may not be available in every country, and charges after free credits."
- [ ] Do not rely on a model id staying fixed. Fetch the list, store the chosen id per connection, and handle "model not found" by prompting the user to pick again.
- [ ] Read Meta's data-use and retention terms for the preview and summarize them in the consent text before the first use.

---

### 5.5 API-key provider dropdown and custom endpoints

#### Provider presets (server side)

- The client sends only a preset id (`provider`: `nvidia`, `google`, `meta`, `openai`, `openrouter`, `anthropic`, `deepseek`, `custom`) with the pasted key. Kind, adapter and base URL are chosen server-side from the preset registry (`backend/internal/providers`), so a named preset can never be pointed at a client-supplied host: a client adapter/base URL that disagrees with the preset is rejected.
- Preset base URLs: NVIDIA `https://integrate.api.nvidia.com/v1`, Google `https://generativelanguage.googleapis.com/v1beta/openai`, Meta `https://api.meta.ai/v1` (deployment-configurable for preview), OpenAI `https://api.openai.com/v1`, OpenRouter `https://openrouter.ai/api/v1`, DeepSeek `https://api.deepseek.com` (all OpenAI-compatible; the adapter appends `/models` and `/chat/completions`). Anthropic is the exception: base `https://api.anthropic.com/v1` on the native `anthropic` adapter (`x-api-key` + `anthropic-version` headers, `POST /messages`, `GET /models` for test/model list), not the OpenAI-compatible surface.
- Adding a provider later is one server preset plus one dropdown entry. Connection kinds in storage do not change (`api_key` for NVIDIA/Google/OpenAI/Anthropic/DeepSeek/custom, `meta`, `openrouter`), so no migration is needed per provider.
- After create, the connection is tested with `ListModels` (`GET /models` with the key); a key that does not test clean is deleted again rather than left broken. The returned models fill the model dropdown (free models first, searchable); when the list is empty or incomplete the user can type an exact model id instead. The chosen model is stored as the connection's default model.
- Keys are stored encrypted, shown masked (last 4), and never returned or logged. A one-time consent card names the provider before the first key submit or sign-in for that provider.

#### Custom endpoint (server side)

- `provider: custom` keeps the client-supplied adapter (`openai_chat`, `openai_responses`, `anthropic`), optional base URL and label.
- **SSRF protection:** because the PAGR server will call the URL, resolve DNS first and block private, loopback, link-local, and metadata ranges, allow only https for remote hosts, re-check after redirects (pinned dial), set short timeouts and response size caps. Named presets rely on the same guard at dial/redirect time for their allowlisted hosts.

#### Endpoint on your own machine (browser side)

- A server cannot reach `localhost` on the user's machine, so these connections run **from the browser**.
- Example: Ollama at `http://localhost:11434`. The user may need to set Ollama's allowed origins to include PAGR's origin. Show these instructions.
- Browser rules: calling `http://localhost` from an HTTPS page is allowed by modern browsers, but other `http://` hosts are blocked as mixed content. State that clearly in the UI.
- Credentials for these connections are never sent to PAGR's server.
---

## 6. Credential and token security

- **At rest:** AES-256-GCM, master key from `PAGR_MASTER_KEY` (32 bytes, base64), a fresh random nonce per record. Support key rotation (store a key id per record, re-encrypt in a job).
- **In transit and to clients:** credentials are never returned to the browser after saving. The API returns only masked labels and metadata.
- **Logs:** a scrubbing logger. Tests assert that no request or error log contains a key or token.
- **Ownership:** every use of a connection checks `connection.user_id == request user`. Group members never share connections.
- **Refresh locking:** OAuth refresh (ChatGPT) uses a per-connection lock so concurrent requests do not use a rotated refresh token twice.
- **Disconnect and deletion:** a Disconnect action deletes the stored credential (and revokes it where the provider supports it). Account deletion removes all connections.
- **Least scope:** request only the scopes needed.
- **No password handling:** PAGR never sees a user's ChatGPT or OpenRouter password.

---

## 7. Usage, rate limits, and frugality

Free tiers allow tens to a few thousand requests per day, so request count matters more than token count.

- **Budget per feature:** chat answer = 1 request. Generation of a full output = 1 request (batch sections) or N section requests for on-device. Source summary = 1 request, **lazy by default**.
- **Caching:** outputs are stored and shared in the notebook, so nobody regenerates the same thing. Reuse source summaries.
- **Embeddings:** always server-local (Python sidecar), so zero provider requests.
- **Usage meter:** count `provider_call` events per user per day. Show "X requests today" and a soft warning near known free-tier limits.
- **Backoff:** exponential backoff with jitter on `429`, honoring `Retry-After`. Surface "waiting" state to the user.
- **User-visible costs:** when a connection is not free (Meta after credits, OpenRouter paid models), show a small note before large generations.
- **Per-user server limits:** cap concurrent generations per user so one user cannot flood a worker.

---

## 8. Privacy and consent

| Path | Where the user's text goes |
|---|---|
| On-device | Stays on the device. Only the chat text and results are saved to PAGR's database like any other message |
| ChatGPT | PAGR server, then OpenAI (under the user's ChatGPT plan terms) |
| OpenRouter | PAGR server, then OpenRouter and the chosen model provider. Free models may log or train on prompts |
| Meta | PAGR server, then Meta's Model API (preview terms apply) |
| Local endpoint | Browser to the user's own machine only |

- Show a one-time, plain-language consent card the first time each provider is used, naming the destination.
- Notebook-level note: highlighting that sources sent to a provider as context leave the user's control.
- The privacy page lists these destinations.

---

## 9. Data model and API changes

`provider_connections` (extends the table in the build plan):

| Column | Notes |
|---|---|
| `id`, `user_id`, `created_at`, `last_used_at` | |
| `kind` | `openrouter`, `meta`, `chatgpt_plan`, `api_key`, `local_endpoint` (browser-side connections store only a label and non-secret config) |
| `adapter` | `openai_chat`, `openai_responses`, `anthropic` |
| `label`, `base_url`, `default_model` | |
| `credential_enc`, `nonce`, `key_id` | encrypted credential bundle (JSON for ChatGPT tokens) |
| `meta` jsonb | ChatGPT: issued client id, host id, scopes, expiry, verified account id. OpenRouter: key hash for deep links |
| `status` | `active`, `needs_reconnect`, `disabled` |

New or changed endpoints:

- `GET /connections`, `POST /connections` (API key or Meta key), `DELETE /connections/{id}`, `POST /connections/{id}/test`, `GET /connections/{id}/models`
- `GET /connections/openrouter/start`, `GET /connections/openrouter/callback`
- `GET /connections/chatgpt/start`, `GET /connections/chatgpt/callback` (feature flagged)
- `GET /usage/today`
- User settings: `default_connection` (id or `on_device`), `auto_summarize`

New events: `connection_added`, `connection_removed`, `provider_call`, `provider_error`, `ondevice_check`, `ondevice_download`, `launch_choice`.

---

## 10. Copy deck (starter text)

- Launch title: "How do you want PAGR to think?"
- Device card: "Use the model on this device. Runs on your phone or computer. No account, no cost. Model runs on this device; retrieval and saving still need the server. Answers are simpler."
- BYO card: "Bring your own AI. Log in to get stronger answers."
- Device unsupported: "This device can't run it. You can still bring your own AI."
- Download: "This takes a one-time download of about {size}. Wi-Fi is recommended. You can remove it any time in Settings."
- ChatGPT: "Uses your ChatGPT plan. PAGR can't see your ChatGPT chats."
- Free OpenRouter: "Free models may keep or learn from what you send. Daily limits apply."
- Meta: "Meta's API is in preview, may not work in every country, and charges after free credits."
- Rate limit: "You've reached today's limit for this model. Try again later, pick another model, or use the model on this device."

---

## 11. Testing

| Level | What |
|---|---|
| Unit | Device classifier, PKCE generator, token refresh locking, error mapping, prompt budgeting per capability |
| Contract | One shared provider contract suite run against every adapter using recorded HTTP fixtures (streaming, abort, error mapping, model list) |
| Integration | OAuth callbacks with stub servers (OpenRouter, OpenAI) including bad state, expired code, replayed code |
| Security | No secret in logs, SSRF rejection on custom base URLs, connection ownership checks |
| E2E | Playwright: launch screen both paths, OpenRouter flow with a stub, API key flow, on-device with a mocked engine |
| Manual | On-device matrix on real phones. Real accounts for OpenRouter, OpenAI (once approved or via self-host), Meta |

---

## 12. Rollout plan and feature flags

Flags: `FEATURE_ONDEVICE`, `PAGR_CHATGPT_SIWC_ENABLED`, `FEATURE_META`, `FEATURE_ADVANCED_ENDPOINTS`.

1. **Step 1: abstraction and OpenRouter.** Provider interface, crypto, OpenRouter OAuth, API key entry, usage meter, error taxonomy. (Build plan Phase 3 and 11.)
2. **Step 2: on-device.** Worker, device check, download manager, small-model prompts. (Build plan Phase 11A.)
3. **Step 3: Meta.** Preset adapter and key guide. Behind a flag in case of region issues.
4. **Step 4: ChatGPT.** Build and test behind the flag now. Submit the interest form. Enable on self-hosted installs immediately and on the hosted site after approval.
5. **Step 5: desktop CLI bridge** (see section 14).

Launch checklist for AI integration:

- [ ] Launch screen works on a phone, with both paths
- [ ] At least OpenRouter and the on-device path are production ready
- [ ] Meta and ChatGPT either work or show honest "Preview" and "Coming soon" states
- [ ] Consent cards, privacy page, and usage meter are live
- [ ] No credential appears in any log, event, or error response

---

## 13. Remaining verification list

1. WebLLM model ids, sizes, licenses, and current Safari and Chrome WebGPU behavior on the target phones.
2. OpenAI: authorize and token endpoints, scopes, token lifetimes, plan model catalog endpoint, rejected parameters and tools, the UI/UX guidelines, and the approval route for hosted apps.
3. OpenRouter: current free-model limits, attribution headers, model list fields for free models.
4. Meta: region availability, current model ids, pricing, free credits, and data-use terms.
5. Whether any provider permits client-side (browser-hosted) use of plan-based sign-in.

---

## 14. Desktop only (later): T3 Code style CLI bridge

- **What it is:** a server component that wraps a provider's official CLI (for example Codex or Claude Code) and drives it on the user's own machine. The user signs in to the CLI themselves, so PAGR never holds their login and never spends the owner's subscription.
- **Why desktop only:** the CLI and its login live on the user's computer. A hosted website cannot run a user's CLI, and running one logged-in CLI on the server would put everyone's usage on the owner's account.
- **Open questions before building:**

| Question | Answer |
|---|---|
| Which CLIs (Codex, others) | _TBD_ |
| How the app talks to the local bridge (localhost WebSocket, native messaging, desktop shell) | _TBD_ |
| Authentication between PAGR and the bridge | _TBD_ |
| How notebook context and citations are passed into a CLI session | _TBD_ |
| Provider terms review per CLI (link and date). Anthropic's stance on wrapping Claude Code is unconfirmed | _TBD_ |
| UI for choosing and troubleshooting this connection | _TBD_ |

- The `ProviderKind` enum already reserves `cli_bridge`. Do not implement it in the MVP.

---

## 15. References

- OpenAI, Sign in with ChatGPT: https://developers.openai.com/siwc/quickstart
- OpenAI, ChatGPT plan usage for open-source apps: https://developers.openai.com/siwc/token-sharing-open-source
- OpenAI, interest form for hosted or paid apps: https://openai.com/form/sign-in-with-chatgpt-interest/
- OpenAI help, using your ChatGPT plan in other apps: https://help.openai.com/articles/20001542
- OpenRouter OAuth PKCE: https://openrouter.ai/docs/guides/overview/auth/oauth
- Meta Model API (Muse Spark): https://developer.meta.com/ai/products/meta-model-api/
- WebLLM: https://github.com/mlc-ai/web-llm
