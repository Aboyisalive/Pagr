# Study generation (post-MVP Stage 2): structured items, flashcards, quizzes

Status: **Stage 2 implemented (2A structured backend, 2B
flashcards, 2C quizzes) behind `PAGR_FEATURE_STUDY_ENABLED`, off
by default everywhere including production.** Flip it only after
the validation below passes on the deployed build.

## Shape

- Flashcards and quizzes are outputs (`kind` = `flashcards` /
  `quiz`) like the Phase 10 kinds, but their content is validated
  structured JSON persisted as `study_items` rows (migration
  0016), never free Markdown. The output payload keeps the union
  of item citations; the items are the content.
- Generation runs through the existing River `GenerateOutput` job
  on the triggering user's connection (BYO providers; Pagr never
  pays for model calls). Map-reduce context handling is shared
  with Markdown generation, so call counts stay batched and
  capped: small notebooks take one call.
- Schema validation is server-side (`internal/outputs/structured.go`):
  item counts (flashcards default 20, max 50; quiz default 10,
  max 30), prompt/answer/choice shape, exactly one correct choice,
  an explanation per quiz question, no repeated prompts, and every
  item citing a source section that was actually in the generation
  context. Invalid JSON gets exactly one repair retry with the
  validation error fed back, then generation fails clearly.
  Invalid output is never stored.
- On-device generation saves through `POST .../outputs/client`
  with `study_items`, validated again server-side with smaller
  caps (10 flashcards, 5 quiz questions) and citations rebuilt
  from database chunks. UI copy says "on-device", never "local
  model".
- Attempts (`study_attempts`) are recorded from day one, per user,
  so Stage 6 scheduling/adaptation has history to read. Review
  state (`study_review_state`, know / don't know) is per user.
- Permissions: generate/edit/delete needs the generate role
  (owner/member); studying — listing items, reviewing, submitting
  and reading attempts — needs the use role, so recipients can
  study material they cannot generate. Attempts and progress are
  always the caller's own.
- Quiz grading: multiple choice is graded server-side. Short
  answers are graded in one batched call on the caller's own
  connection, returning a verdict and reasoning; with no usable
  connection they are recorded ungraded (`correct: null`) for
  self-check, never silently marked wrong. "I was right" override
  flips the owner's own verdict and keeps the original note.
- Export includes study items, the caller's attempts and review
  state; account/notebook/output deletion cascades through the
  foreign keys.

## Flag and rollout

1. `PAGR_FEATURE_STUDY_ENABLED` (default `false`) gates study
   generation, on-device study saves, and the study item /
   attempt / review endpoints (403 `feature_disabled` while off).
   `GET /api/v1/config` exposes it as `study_generation` so the UI
   hides the entry points.
2. Flashcard UI (2B) and quiz UI (2C) are in Studio: source/count
   (and difficulty) choice, flip deck with progress/shuffle/
   resume/edit/delete/CSV, quiz taking with scoring, cited
   explanations, attempt history and override.
3. Validate on the deployed build with the flag on in a test
   deployment: generate a deck and a quiz from real sources
   (connected model and on-device), study, leave, come back, see
   progress and attempt history; recipient can study but not
   generate; phone at 360px and desktop.
4. Set `PAGR_FEATURE_STUDY_ENABLED=true` in `deploy/.env.prod`
   and redeploy.

Migration note: 0016 was claimed by this slice. If the camera lane
(Phase 1B) merges a 0016 first, this branch renumbers on rebase —
migrations are forward-only and the study tables are additive.
