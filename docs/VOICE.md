# Voice capture and dictation (post-MVP Phase 1C): decision and design

Status: **implemented behind `PAGR_FEATURE_VOICE_ENABLED`, off by
default everywhere including production.** Flip it only after the
real-device validation below passes. Voice quizzes are Phase 2D and
are not part of this slice; only their text-to-speech choice is made
here, with the utility shipped and used as a transcript proofreader.

## Decision

**On-device Whisper tiny is the default transcription engine.**
Live dictation via the Web Speech API is an explicit alternative,
never the silent default. Self-hosted server Whisper and the user's
BYO provider are rejected for v1 (provider transcription stays a
possible future opt-in, labelled with its privacy cost).

Plainly, where your voice goes in each option:

- **On-device Whisper (default):** nowhere. The recording is
  transcribed in your browser tab. The only download is the model
  itself (about 39 MB on the CPU/WASM path, about 73 MB on WebGPU,
  from Hugging Face, cached after first use) — and the UI says so
  before you tap. Works with no AI connection, and offline once the
  model is cached.
- **Web Speech live dictation (opt-in):** it depends on your
  browser. Chrome and Edge send your voice to Google/Microsoft to
  transcribe; Safari uses Apple's dictation, which may run on
  Apple's servers. Firefox desktop transcribes on-device, and
  Chrome can too where on-device recognition is available — Pagr
  asks for that first and labels it. Where it cannot promise
  on-device, dictation stays off until you tick a box that says
  your voice goes to your browser maker. Pagr's server never
  receives audio for transcription in this mode.
- **Self-hosted Whisper on Pagr's server (rejected for v1):** your
  voice would leave your device and be transcribed on a 2 vCPU VM
  that already runs embeddings and OCR. Worse privacy than
  on-device, real latency and queueing risk, and a model to operate
  — for accuracy the editable transcript mostly covers.
- **Your BYO AI provider (rejected for v1):** needs an AI
  connection, so capture would stop working for exactly the users
  with no connection; transcription support and pricing vary by
  provider and it burns your quota. Revisit as a labelled opt-in.

| Criterion | On-device Whisper tiny | Web Speech | Self-hosted Whisper | BYO provider |
|---|---|---|---|---|
| Privacy | Audio never leaves the device | Browser maker's cloud by default; on-device only in Firefox desktop / Chrome on-device mode | Audio uploaded to Pagr's VM | Audio sent to your provider |
| Works with no AI connection | Yes | Yes (but needs network in cloud mode) | Yes | No |
| Offline | Yes, after model download | Only on-device modes | No | No |
| Cost | One ~39–73 MB model download, cached | Free, no key | VM CPU/RAM, ops | Your provider quota |
| Support | Any modern browser with WASM; WebGPU faster where present | Chrome/Edge/Safari; no Firefox Android | Any browser | Provider-dependent |
| Accuracy | Weakest of the four: names, accents and Pidgin will err; transcript is editable before save | Good | Depends on model size the VM can afford | Usually best |
| Failure shape | Slow first download; visible progress; recording + manual typing always remain | `network`/`not-allowed` errors; recording continues | Queue delays under load | Provider errors, quota |

Accuracy honesty: whisper-tiny is the smallest model. It is chosen
because a 39 MB download is already a real cost on Nigerian mobile
data; base (about 73 MB WASM / 139 MB WebGPU) is the obvious future
quality toggle once real-device numbers exist. Nothing here is
marketed as lecture transcription: captures are capped at
**10 minutes and 15 MiB**, and lecture-audio copy stays out of the
landing page until long-file upload actually works.

## Text-to-speech for voice quizzes (Phase 2D)

**Web Speech `speechSynthesis`, local voices only by default.**
The utility (`web/src/features/voice/speech.ts`) prefers a
`localService` voice matching the language. A remote voice means
the text is sent to the voice provider to synthesise, so it is
never picked silently — only behind an explicit opt-in, and the
silent tap-to-answer path always exists. No server TTS, no provider
TTS, no cost. Voice quality varies by device; that is accepted for
reading a question aloud.

## What shipped in this slice

- Flag `PAGR_FEATURE_VOICE_ENABLED` (default `false`; API service
  only). `GET /api/v1/config` reports `voice_capture`; the mic UI
  renders only when true, and voice create endpoints answer 403
  while off. Existing voice audio stays playable if the flag is
  turned back off. `Permissions-Policy: microphone=(self)` in
  Caddy and the Go API (camera stays denied).
- Capture UI (lazy-loaded, flag-off users download none of it):
  record / pause / resume / stop / discard, elapsed timer,
  auto-stop at the caps, playback, editable transcript, title,
  save as note or source. Mic-permission-denied and no-mic states
  are plain errors with retry. All tracks stop on close.
- Transcription: on-device Whisper in a Web Worker
  (`onnx-community/whisper-tiny`, WebGPU fp16 where available else
  WASM q8, self-hosted ONNX runtime like the on-device chat
  fallback), with download progress and cancel; or live Web Speech
  dictation under the opt-in rule above; or type it yourself. A
  transcription result never silently overwrites edits.
- Save as source: `type=voice` on the existing source create —
  audio blob + transcript stored on the row, ingestion chunks and
  embeds the transcript (no sidecar call), so the spoken note is
  citable like any source. Save as note:
  `POST /notebooks/{id}/voice-notes` — transcript becomes the note
  text, audio attached and playable via `GET /notes/{id}/audio`
  (view role). Audio-only notes are allowed and labelled not
  searchable/citable; sources require a transcript.
- Validation is server-side: flag, permission (`add_source` /
  `edit_notes`; recipients cannot create), 15 MiB, 10-minute
  duration, transcript cap, mime allowlist **and** magic-byte
  sniff must agree. Voice creates share the ingest rate-limit
  bucket. Deleting a source, note, notebook or account removes
  the audio blobs; account export carries the audio metadata and
  transcript (the audio file itself downloads from the source/note
  endpoints, like other originals).
- Offline queue: a save that fails on the network (never a server
  rejection) is kept in IndexedDB on that device — audio included —
  and uploads when back online or on next workspace visit, with
  per-item retry/delete. Capped at 5 queued captures. Queued audio
  is only as private as the device; the UI says it stays there.

## Limitations (known, deliberate)

- 10-minute cap: this is voice notes and dictation, not lectures.
- Whisper tiny accuracy, especially names/accents/Pidgin; no
  speaker labels; language is auto-detected by the model.
- First transcription needs the model download; on a slow
  connection that is minutes, and the UI must keep saying so.
- Safari records `audio/mp4`; Chrome/Firefox `audio/webm`. Both are
  accepted; playback uses the stored mime.
- Duration is client-reported (the server cannot cheaply decode
  every container); size and magic bytes are server-enforced.
- The offline queue is per-browser-profile, not synced, and does
  not survive clearing site data.

## Before flipping the flag in production

1. Real Android Chrome + iOS Safari: record/pause/resume, format
   accepted, playback of the saved note/source, permission-denied
   path, mic release after close.
2. Model download + first transcription time on a mid-range phone
   on Nigerian mobile data; WASM vs WebGPU timings; memory.
3. Accuracy sample: Col reading course notes, plus Pidgin and
   accented English; record WER and decide tiny vs base default.
4. Offline: capture in airplane mode, kill the tab, reconnect,
   confirm upload; queue cap behaviour.
5. Dictation: Chrome cloud opt-in copy, Firefox on-device label,
   Safari behaviour; confirm no cloud recognition without the tick.
6. Set `PAGR_FEATURE_VOICE_ENABLED=true` in `deploy/.env.prod`,
   redeploy, and verify the mic appears and a spoken note becomes
   a citable source on the live build.
