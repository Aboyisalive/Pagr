# Legal review prep (Stage 0.7)

Prep only: this file lists what the maintainer must decide and
where the current Terms/Privacy copy (`web/src/pages/LegalPage.tsx`,
last updated 31 December 2026) diverges from actual behaviour. It
is not legal advice, and it deliberately invents no operator
identity, contact address, or jurisdiction — those are the
maintainer's to publish. Do not ship edited legal copy from this
file without the maintainer reading it first.

## Decisions only the maintainer can make

1. **Operator identity.** Who operates the hosted deployment, in
   what legal form (individual, business name), and in which
   jurisdiction? The pages currently say "the operator" throughout
   with no name or contact — fine for a closed alpha, not for a
   public launch.
2. **Contact route.** A published email or form for privacy/legal
   requests (access, deletion, complaints). Use an address meant
   for this, not a personal inbox by accident.
3. **Governing law / jurisdiction** for the Terms, and whether any
   consumer-protection regime must be addressed explicitly.
4. **Age floor.** Minimum age to use the hosted service, if any,
   and how it is stated (student audience makes this a real
   question, not boilerplate).
5. **CLA vs DCO vs neither.** `CONTRIBUTING.md` requires a CLA
   (maintainer retains sole copyright, per `docs/SPEC.md`) but no
   CLA bot or text exists yet, so outside PRs currently cannot
   satisfy the requirement. Options: CLA Assistant with a real CLA
   text (needs maintainer GitHub OAuth setup), a Developer
   Certificate of Origin sign-off (lighter, but does not grant the
   relicensing rights a CLA does), or dropping the requirement.
   Until one is chosen, the honest interim wording is in
   `CONTRIBUTING.md` as amended by the Stage 0.6/0.7 slice.
6. **Paid/hosted AI later.** If a maintainer-funded default AI or
   premium tier ships (Stage 5/6), Terms, refunds, and provider
   pass-through need a fresh review then — noted here so it is not
   forgotten, not decided now.

## Where current copy and behaviour diverge

Checked against the code and the 2026-12-31 audit. Each item is a
proposed fix for maintainer approval, not an edit already made.

- **Sharing.** Privacy says notebooks are "private unless you share
  them with other users of this deployment", but there is no
  share/invite UI yet (schema only). Until Stage 5A ships, say
  notebooks are private to the account, or label sharing as not
  yet available. Do not promise a control users cannot exercise.
- **On-device model download.** Privacy says on-device generation
  sends nothing to a provider — true for source text — but the
  model weights are downloaded from Hugging Face
  (`HuggingFaceTB/SmolLM2-360M-Instruct` via Transformers.js), so
  that host sees the user's IP and request. Name it as a
  sub-processor-style disclosure.
- **Sub-processors are unnamed.** The hosted deployment runs on
  boxd; web cross-check sends question text to DuckDuckGo; URL and
  YouTube sources are fetched server-side; connected providers
  receive passages + question. Privacy gestures at most of this —
  a short named list (hosting, search, model download, and "the
  provider you connect") is clearer and ages better.
- **Recovery codes.** Stage 0.4 adds single-use recovery codes.
  Terms/Privacy should say: codes are shown once, stored hashed,
  losing password + codes means losing the account, and the
  operator cannot recover it for you. (Land this wording with or
  after 0.4, not before it exists.)
- **Backups.** Privacy says backups "may retain deleted data until
  they rotate" — but no scheduled backup/rotation is verified yet
  (see `docs/LAUNCH_CHECKLIST.md`). Either make backups real with
  a stated retention period, or soften the sentence to match
  reality. Promising rotation that does not happen is worse than
  admitting there are no backups in alpha.
- **Retention periods.** No periods are stated for accounts,
  sessions (30-day sliding), logs, or deleted data. State what is
  true today; add periods when log rotation (Stage 0.3) and
  backups land.
- **Your rights.** Export and self-delete exist and are described.
  Add how to exercise access/correction/complaint rights via the
  contact route once one exists, and any response-time commitment
  the maintainer is willing to keep.
- **Changes to terms.** No clause on how changes are announced or
  when they take effect. Alpha copy can be short here, but it
  should exist before launch.
- **Acceptable use / suspension.** Present and reasonable; add
  what happens to data on suspension/termination and any appeal
  route, even if the answer is "email the operator".
- **Provider charges.** Terms already put provider charges on the
  user. Keep that, and keep it consistent with landing/pricing
  copy (Stage 0.5): no provider may be sold as included while it
  is bring-your-own or "Coming soon".

## Self-hosters

The Privacy page correctly puts responsibility on each deployment's
operator. Keep that, and consider shipping this file's checklist as
the self-hoster's starting point: identity, contact, jurisdiction,
sub-processors for *their* stack, backup/retention truth.

## Definition of done for this item

Operator identity + contact published on both pages, jurisdiction
and age floor decided, CLA route chosen and configured (or the
requirement removed), every divergence above either fixed in copy
or explicitly accepted in writing by the maintainer, and the
"Last updated" date bumped. Until then, alpha wording stays and
launch waits.
