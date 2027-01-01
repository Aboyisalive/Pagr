# Voice capture and dictation (post-MVP Phase 1C): decision and design

Status: **implemented behind `PAGR_FEATURE_VOICE_ENABLED`, off by
default everywhere including production.** Flip it only after the
real-device validation below passes. Voice quizzes are Phase 2D and
are not part of this slice; only their text-to-speech choice is made
here, with the utility shipped and used as a transcript proofreader.

## Decision

**On-device Whisper is the only transcription engine — no cloud
audio, ever.** Web Speech live dictation was removed: in most
browsers it sends the user's voice to the browser maker's cloud,
which this product will not do. Self-hosted server Whisper and
the user's BYO provider stay rejected for v1.

- **Accurate (default):** `onnx-community/whisper-base`, about
  80 MB one-time download on the CPU/WASM (q8) path, about 146 MB
  on WebGPU (fp16), from Hugging Face, cached after first use.
- **Fast:** `onnx-community/whisper-tiny`, about 39 MB WASM /
  73 MB WebGPU, for slow connections and weaker devices; more
  mistakes, and the UI says so.
- The choice is persisted on the device (`pagr.voice.whisperModel`)
  and the size for this device is stated before the microphone
  opens, in both the voice sheet and chat dictation.
- **Language hint:** the notebook output language first, then the
  UI language; an unknown language passes no hint and Whisper
  auto-detects.
- **Silence handling:** recordings are decoded to 16 kHz mono,
  leading/trailing silence is trimmed and the peak is normalised
  before inference. A recording with no speech never reaches the
  model, so silence cannot be hallucinated into words; the UI
  says no speech was heard.
- **Microphone:** every recording path asks for echo cancellation,
  noise suppression, auto-gain and mono.
- **Chat dictation:** while the flag is on, the chat composer has
  a mic. The first tap shows the privacy note and model size
  before the mic opens; the transcript is inserted into the
  composer as an editable draft and is never auto-sent. Recording,
  transcribing and error states are announced (`aria-live`).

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
- Transcription: on-device Whisper in a Web Worker (base by
  default, tiny as the Fast choice; WebGPU fp16 where available
  else WASM q8, self-hosted ONNX runtime like the on-device chat
  fallback), with download progress and cancel; or type it
  yourself. A transcription result never silently overwrites
  edits, and chat dictation only ever fills the editable draft.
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
- Whisper base accuracy, especially names/accents/Pidgin; no
  speaker labels. The notebook/UI language is hinted when known;
  otherwise the model auto-detects.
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
   accented English; record WER for base (default) vs tiny (Fast).
4. Offline: capture in airplane mode, kill the tab, reconnect,
   confirm upload; queue cap behaviour.
5. Chat dictation: first-tap privacy/size sheet, transcript lands
   editable in the composer and never auto-sends, silence gives
   the no-speech message, mic release after stop/discard.
6. Set `PAGR_FEATURE_VOICE_ENABLED=true` in `deploy/.env.prod`,
   redeploy, and verify the mic appears and a spoken note becomes
   a citable source on the live build.
