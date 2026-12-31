# Verification checklist (Stage 0.6)

Status as of 2026-12-31, against `main` at `89d1d85`. This is the
pre-launch verification gate from the post-MVP plan: every provider
preset and every hardware path is either verified with evidence
recorded here, or honestly labelled unverified in the product copy
and the README "Honest gaps" section. Nothing in this file may be
ticked from a mock, a fake key, or a contract test — those already
exist and are not what this gate is for.

## Rules for recording evidence

- Record: date, tester, commit or deployed build, provider/model id,
  and pass/fail per step. Screenshots are welcome; scrub them first.
- **Never** paste an API key, session cookie, recovery code, or
  master key into this file, an issue, or a screenshot. A key that
  has been pasted anywhere is a leaked key: revoke it.
- Use a throwaway account and a small known source (one short PDF
  whose answer you already know) so citation correctness is checkable
  at a glance.
- Prefer the cheapest or free-tier model the provider offers; note
  what the run cost, if anything. Verification should not need a
  paid plan unless the provider has no free tier — if it does need
  one, that is a maintainer decision, not a tester expense.
- A failure is a result. Record the exact error text (scrubbed) and
  file an issue; do not quietly retry until it passes.

## Provider presets (real-key round-trip)

Presets are server-pinned in `backend/internal/providers/providers.go`
(`ProviderPresets`); the client sends only the preset id. The script
below is the same for every row.

| Preset | Adapter | Pinned base URL | Status |
| --- | --- | --- | --- |
| NVIDIA | OpenAI chat | `https://integrate.api.nvidia.com/v1` | Not verified |
| Google | OpenAI chat | `https://generativelanguage.googleapis.com/v1beta/openai` | Not verified |
| Meta | OpenAI chat | `https://api.meta.ai/v1` (env-overridable) | Not verified |
| OpenAI | OpenAI chat | `https://api.openai.com/v1` | Not verified |
| OpenRouter | OpenAI chat | `https://openrouter.ai/api/v1` | Verified 2026-12-30 (sign-in in production: connected, model selected, cited chat answered) |
| Anthropic | Anthropic Messages | `https://api.anthropic.com/v1` | Not verified |
| DeepSeek | OpenAI chat | `https://api.deepseek.com` (no `/v1`) | Not verified |
| Custom | OpenAI chat | User-supplied, SSRF-checked | Not verified |
| Local endpoint (Ollama etc.) | Browser-direct | User's own machine | Not verified |

Confirm the pinned URLs against the code before testing; if they
have drifted from this table, fix the table in the same commit.

### The script (per preset)

1. **Bad key first.** Connect with a deliberately wrong key. Expect a
   clear error and no saved connection. (Known gap: the OpenRouter
   connection test hits the public `/models` endpoint, so it can pass
   with a fake key — record whether that is still true.)
2. **Connect** with the real key. Expect the model dropdown to fill
   from the provider's live model list, not a hardcoded fallback.
3. **Pick a model** (cheapest/free). Reload the page; the selection
   must persist. The key must never be shown again after saving.
4. **Cited chat.** In a notebook with the known source, ask a
   question the source answers. Expect an answer whose citation
   opens the exact passage. Ask one question the source does not
   cover; expect the web cross-check behaviour to be labelled, or an
   honest refusal with web cross-reference off.
5. **Generation.** Generate one Studio output (study guide is fine).
   Expect a ready output with citations, not a stuck or failed job.
6. **Error honesty.** If the provider rate-limits or the model is
   removed mid-test, the error shown must say so plainly.
7. **Disconnect.** Delete the connection. Chat must then refuse or
   prompt to reconnect — never silently use a cached key.
8. **Log check.** Search the server logs for the test window: the
   key must not appear anywhere.

Pass = all eight. Anything less stays "Not verified" above, with the
failing step named.

### Preset-specific notes

- **Meta** is a preview API: region limits may apply and charges
  start after free credits. The default model id in code is only a
  fallback; the live list wins. Record whether the key flow works
  from the tester's country.
- **OpenAI API key** is not "Sign in with ChatGPT". The API-key
  preset can be verified today; ChatGPT sign-in stays "Coming soon"
  until OpenAI approves the hosted app (see below).
- **Anthropic** uses the native Messages adapter, not the
  OpenAI-compatible surface, so it is the preset most likely to
  diverge — do not skip it because "the others passed".
- **Custom** is server-side and SSRF-guarded: private, loopback, and
  metadata addresses are rejected by design. A `localhost` Ollama
  will fail here — that is correct behaviour, not a bug.
- **Local endpoint (Ollama)** is the browser-direct path under
  Advanced. Test against a real Ollama: start it, set
  `OLLAMA_ORIGINS` to include the Pagr origin, connect from the
  browser, list models, run the cited-chat step. Record browser and
  OS, and whether plain `http://localhost` worked from the hosted
  (HTTPS) origin or only from a local dev origin.

## On-device and phone paths

- [ ] WebGPU path on a real phone (Android Chrome): model download
      size/time, warm-up, first cited answer latency, memory
      pressure with a large notebook, remove-model frees the cache.
- [ ] WASM/CPU fallback (Firefox): same measurements; copy must match
      the numbers (if it is slow, the UI must say so honestly).
- [ ] Physical-phone PWA journey end to end at ~360px: sign up,
      connect or on-device, create notebook, add a PDF and a URL,
      cited chat, highlight, note, generate, install the PWA,
      reopen installed, update behaviour.
- [ ] iOS Safari PWA: install, reopen, session persistence. (Apple
      stays PWA; there is no native iOS client.)

## Retrieval relevance

- [ ] Build a small labelled set (question → should-cite /
      should-not-cite) from real sources, then tune
      `PAGR_RETRIEVAL_MIN_SCORE` (default `0.02`) against it. Record
      the set size, the threshold chosen, and the false-cite /
      missed-cite counts. The set can be built without any provider
      key; embeddings are local (sidecar).

## Load and operations sanity

- [ ] Real-provider load sanity on a staging/self-hosted stack (not
      production): a handful of concurrent chats and generations,
      watch worker backlog, sidecar CPU, and error rates. Decide
      metrics/error-reporting from what this shows; do not load-test
      the live alpha with real users on it.
- [ ] Clean-machine self-host, timed: fresh clone, follow only the
      README, `make up` (or documented equivalent), first cited
      answer in under 30 minutes. Every place the tester had to
      guess is a README bug — file it.

## Dependency and accessibility re-checks

Done 2026-12-31 (re-run before launch; these go stale fast):

- `npm audit --audit-level=high` in `web/`: **pass** — 0 high, 0
  critical, 12 moderate, all in dev tooling chains
  (`typescript-eslint`, `vitest`/`@vitest/mocker`, `glob`/`minimatch`
  via `vite-plugin-pwa`/`workbox-build`). None ship in the browser
  bundle, but they should still be bumped when fixed versions land;
  Dependabot (`.github/dependabot.yml`) now watches this.
- Pillow `CVE-2026-137940` (GHSA-rr9w-vmjp-9cg9): still **no fixed
  release on PyPI** as of 2026-12-31 — 13.0.0 is latest, the fix is
  merged upstream for 13.1.0 (milestone due 2027-01-02). The
  `pip-audit --ignore-vuln CVE-2026-137940` exception in CI and the
  Makefile therefore stays, with its dated comment. Exposure check:
  no `ImageMath` use anywhere in `sidecar/app`, `backend`, or
  `web/src`; Pillow arrives transitively via fastembed. Re-check on
  or after 2027-01-02 and remove the ignore as soon as a fixed
  Pillow is installable.
- SPDX headers: `scripts/check-spdx.sh` passes (275 files).
- [ ] Landing-page contrast re-check (non-text elements were below
      the 3:1 guideline in the 2026-12-31 audit; text was AA).

## Blocked on maintainer decisions (not tester work)

- **ChatGPT hosted approval**: submitting OpenAI's interest form
  needs the production domain. No domain has been bought yet, and
  none should be bought just to tick this box — it is sequenced in
  `docs/LAUNCH_CHECKLIST.md`. Until approval, the button stays
  "Coming soon" and copy must not sell it as available.
- Any preset whose verification needs a paid plan or a key only the
  maintainer holds: the maintainer either supplies a throwaway key,
  verifies it personally, or accepts the "Not verified" label at
  launch. Testers must never be asked to spend money or share keys.

## Launch gate

Launch requires: every preset row above either verified or labelled
unverified in product copy, the phone journey passed on a physical
device, the self-host timing met, and no copy promising behaviour
this file says is unverified. Waivers are the maintainer's call and
must be written here, with a date, not implied.
