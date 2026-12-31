# Launch checklist (Stage 0.7)

The public-launch leftovers that are not code features. Alpha has
been live at https://pagr.boxd.sh since 2026-12-30; deployment,
alpha/beta testing, launch, and publicity are separate events, and
this file is only about the launch gate. Companion:
`docs/VERIFICATION.md` (Stage 0.6) and `docs/LEGAL_REVIEW.md`.

Items are split by who can do them. Nothing here needs a purchase
until the domain item, and that item is a maintainer decision —
do not buy a domain just to tick a box.

## Done in the Stage 0.6/0.7 prep slice

- [x] Issue templates (`.github/ISSUE_TEMPLATE/`), PR template
      (`.github/PULL_REQUEST_TEMPLATE.md`)
- [x] `CODE_OF_CONDUCT.md`, `SECURITY.md`
- [x] Dependabot config (`.github/dependabot.yml`): GitHub Actions,
      npm (`web/`), pip (`sidecar/`), Go modules (`backend/`),
      Dockerfiles — weekly, grouped, capped
- [x] `.env.example` sweep: sidecar embed vars, converter URL, and
      test-only vars now listed (see "Env sweep" below)
- [x] Branch-cleanup inventory prepared (below) — **not executed**
- [x] Legal review prep (`docs/LEGAL_REVIEW.md`) — decisions listed,
      no operator identity invented

## Maintainer-only (keys, money, accounts)

These cannot be delegated to a tester or an agent without handing
over secrets or spending money. Each is written so it can be done
in one sitting.

### Master-key backup and restore test (highest severity)

Production secrets exist only in `deploy/.env.prod` on the boxd VM.
If that VM is lost, every stored provider key becomes undecryptable.

- [ ] Copy `PAGR_MASTER_KEY` (and the rest of `.env.prod`) into an
      encrypted, off-VM backup only the maintainer can open
      (password manager secure note, or an age/gpg-encrypted file in
      two places). Never commit it, never paste it into chat/issues.
- [ ] Scheduled encrypted database + blob backups off the VM, with
      a stated retention period (the Privacy page already promises
      backups rotate — make that true and dated).
- [ ] Restore test on a scratch host from those backups alone:
      app boots, a pre-backup account can sign in, a stored provider
      connection still decrypts. Record date and result here.
      `scripts/restore-test.sh` and `deploy/restore.sh` exist —
      verify they still match the current compose layout.

### Custom domain (decision, then mechanics)

No domain is bought yet. When the maintainer chooses one:

- [ ] Buy/point the domain; Cloudflare DNS is the planned route.
- [ ] Set `PAGR_DOMAIN`, `PAGR_BASE_URL`, and the OAuth callback
      URLs (`PAGR_OPENROUTER_CALLBACK_URL`,
      `PAGR_CHATGPT_CALLBACK_URL`) in `deploy/.env.prod`; update the
      OpenRouter app registration to the new callback.
- [ ] Cookies: confirm the session cookie is host-only on the new
      domain and that the old `pagr.boxd.sh` origin redirects or is
      retired deliberately (existing sessions will not carry over).
- [ ] PWA manifest `start_url`/scope and icons under the new origin;
      installed PWAs from the old origin are a separate install.
- [ ] Footer source link, README live URL, legal pages operator
      identity (see `docs/LEGAL_REVIEW.md`).
- [ ] Only then: submit OpenAI's hosted-app interest form for
      Sign in with ChatGPT and record the date/correspondence.

### GitHub settings (maintainer account)

- [ ] Enable private vulnerability reporting (Settings → Security)
      so `SECURITY.md`'s reporting route actually works.
- [ ] CLA mechanism: decide CLA Assistant vs DCO vs no-CLA (see
      `docs/LEGAL_REVIEW.md`); `CONTRIBUTING.md` currently says a
      CLA is required but no bot is configured — that contradiction
      must not survive to launch.
- [ ] Branch protection on `main` once CI is green (require the
      aggregate CI check; the deploy gate from Stage 0.2 is the
      other half of this).
- [ ] Code-of-conduct enforcement contact: add a private contact
      method to `CODE_OF_CONDUCT.md` (currently routes via GitHub
      only, deliberately — no personal email was invented).

### Tag and release

- [ ] Tag `v0.1.0` on the launch commit; release notes from the
      README feature list plus known limitations (keep the honest
      gaps honest — link `docs/VERIFICATION.md` statuses).
- [ ] Confirm the source link in the app footer points at the
      tagged tree (AGPL network-use obligation).

### Alpha testers and feedback loop

- [ ] Tester list (names/handles + contact route) kept outside the
      repo if it contains personal data.
- [ ] One feedback route, stated where testers will see it (issue
      templates now exist; say whether alpha feedback goes there or
      to a chat). Triage cadence: who reads, how often, what gets
      labelled launch-blocking.

## Branch cleanup (prepared, not executed)

Inventory taken 2026-12-31 against `origin/main` (`89d1d85`).
21 remote branches are fully merged into `main` and are deletion
candidates; the three `postmvp/0.3`–`0.5` branches were **not**
merged at inventory time and must not be deleted. Deleting merged
branches loses no commits (they are reachable from `main`), but it
is still a maintainer-visible action, so it is prepped here rather
than executed in the prep slice.

Merged, safe to delete after a final `--merged` re-check:

```text
chore/ember-default        feat/phase-3-providers
chore/opencode-setup       feat/phase-3b-oauth
docs/build-plan            feat/phase-4a-sidecar
docs/updated-plan-v03      feat/phase-4b-ingestion
feat/add-sources-ui        feat/phase-5a-retrieval
feat/mvp-finish            feat/phase-5b-chat
feat/phase-0-scaffold      feat/phase-6-frontend
feat/phase-1-foundation    feat/phase-8-notes
feat/phase-10              feat/phase-9-highlighting
feat/phase-11
feat/phase-12
feat/phase-2-auth-notebooks
```

Keep: `main`, the `postmvp/*` Stage 0 branches until each merges,
and the snapshot tags (`landing-minimal-2026-12-27`,
`snapshot/phase11-pre-provider-selector`,
`snapshot/pre-topbar-20261231`) — tags are the deliberate
restore points and are not branch clutter.

When approved, re-verify then delete (fish or bash):

```sh
git fetch origin --prune
git branch -r --merged origin/main   # re-check the list above
git push origin --delete chore/ember-default chore/opencode-setup \
  docs/build-plan docs/updated-plan-v03 feat/add-sources-ui \
  feat/mvp-finish feat/phase-0-scaffold feat/phase-1-foundation \
  feat/phase-10 feat/phase-11 feat/phase-12 \
  feat/phase-2-auth-notebooks feat/phase-3-providers \
  feat/phase-3b-oauth feat/phase-4a-sidecar feat/phase-4b-ingestion \
  feat/phase-5a-retrieval feat/phase-5b-chat feat/phase-6-frontend \
  feat/phase-8-notes feat/phase-9-highlighting
```

- [ ] Maintainer approves; deletion run; `git branch -r` re-checked.

## Env sweep (done 2026-12-31)

Every `PAGR_*` variable read by backend, sidecar, web, and compose
was diffed against `.env.example`. Missing and now added:
`PAGR_CONVERTER_URL`, `PAGR_SIDECAR_EMBED_MODEL`,
`PAGR_SIDECAR_EMBED_CACHE_DIR`, `PAGR_SIDECAR_EMBED_PRELOAD`
(plus `FASTEMBED_CACHE_PATH` fallback noted), and test-only
`PAGR_TEST_REAL_EMBED`. `PAGR_DOMAIN` is deploy-only and stays in
`deploy/.env.prod.example`; it is now noted as such in
`.env.example` rather than duplicated. Re-run the diff whenever a
variable is added — the README claim is only true if this stays
swept. (Stage 0.3 adds `PAGR_TRUSTED_PROXIES` on its own branch;
whichever slice merges second keeps both.)

## Docs checkbox sweep

Unchecked boxes in `docs/` were audited 2026-12-31. Genuinely open
items now live in `docs/VERIFICATION.md` and this file. The stale
ones (work done, box unticked) in `docs/AI_INTEGRATION_PLAN.md`
and `docs/FRONTEND_PLAN.md` should be ticked or struck in a
follow-up docs commit by whoever next edits those files — they
were left untouched here to avoid colliding with the other
Stage 0 slices editing around them. `docs/MVP_BUILD_PLAN.md`
keeps its open boxes: Playwright flow, device matrix,
observability metrics, CLA/templates/Code of Conduct (templates
and CoC land in this slice; CLA does not), `v0.1.0` tag, and the
physical-phone journey.

## Launch rule

No Stage 1+ feature merges to `main` before launch unless the
maintainer explicitly trades the date for it — auto-deploy means
every merge is production. Launch = this file and
`docs/VERIFICATION.md` ticked or explicitly waived in writing by
the maintainer, master key survivable off-VM, and legal operator
identity published.
