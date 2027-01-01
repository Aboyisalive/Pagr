# Voice capture and dictation (post-MVP Phase 1C, slice B): decision and design

Status: **implemented behind `PAGR_FEATURE_VOICE_ENABLED`, off by
default everywhere including production.** Flip it only after the
real-device validation below passes. Voice quizzes are Phase 2D and
are not part of this slice; only their text-to-speech choice is made
here, with the utility shipped and used as a transcript proofreader.

## Decision

**Dictation offers three modes, chosen by the user on a settings
sheet before the microphone first opens, and persisted on the
device (`pagr.voice.dictationMode` + a v2 consent,
`pagr.voice.dictationConsent`; the old on-device-only consent does
not count for the new modes).** The default is cloud when a
dictation-capable connection exists, else browser speech when the
browser supports it, else on-device.

1. **Cloud via the user's own connected provider (default when
   available).** The recording is forwarded — once, server-side,
   with the user's own encrypted credential — to their connected
   provider's transcription endpoint, and **never stored by
   Pagr**. Pagr pays nothing; every charge lands on the user's
   own provider account. Only connections that expose an
   OpenAI-compatible `/audio/transcriptions` endpoint qualify:
   - OpenRouter (`openai/whisper-large-v3`): about $0.03/hour of
     audio.
   - OpenAI (`gpt-transcribe`): $0.0045/minute.
   - Groq (`whisper-large-v3`, via the new Groq preset in
     `providers.go` / `providerPresets`): free tier first, then
     about $0.11/hour.
   - Any other OpenAI-compatible endpoint (`whisper-1`): the
     endpoint's own pricing.
   Anthropic, Meta, ChatGPT-plan, local-endpoint connections and
   the chat-only hosts (Google, NVIDIA, DeepSeek, Anthropic,
   Meta) never qualify. With no qualifying connection the cloud
   choice is disabled and the UI says to connect OpenRouter,
   OpenAI or Groq. Endpoint: `POST /api/v1/dictation/transcribe`
   (multipart `file` + `duration_ms`, optional `language` primary
   subtag and `connection_id`; omit `connection_id` to auto-pick
   the most recently used capable connection). Caps: 15 MiB /
   10 minutes of audio, 20 requests/minute per client.
   `PAGR_FEATURE_VOICE_ENABLED` off answers 403; no capable
   connection answers 422; a foreign `connection_id` answers
   404. The credential is decrypted only to build the upstream
   request — never logged, returned, or recorded (usage events
   carry the provider/model/status, never audio, transcript or
   key).
2. **Browser speech (`SpeechRecognition`).** Free and live
   (interim text as you speak), but **in most browsers the audio
   goes to the browser maker's cloud** — your voice goes to them,
   not to Pagr. The UI says so plainly. Disabled where the API
   is unsupported (e.g. Firefox on Android).
3. **On-device Whisper (explicit opt-in).** Private and offline.
   - **Accurate (default):** `onnx-community/whisper-base`, about
     80 MB one-time download on the CPU/WASM (q8) path, about
     146 MB on WebGPU (fp16), from Hugging Face, cached after
     first use.
   - **Fast:** `onnx-community/whisper-tiny`, about 39 MB WASM /
     73 MB WebGPU, for slow connections and weaker devices; more
     mistakes, and the UI says so.
   - The model choice is persisted on the device
     (`pagr.voice.whisperModel`) and the size for this device is
     stated before the microphone opens, in both the voice sheet
     and chat dictation.
   - **Never auto-downloaded:** the Whisper model only downloads
     when the user has explicitly chosen on-device mode *and*
     pressed Transcribe. Viewing the settings sheet, choosing
     cloud/browser, or recording in another mode downloads
     nothing.

Other shared rules:

- **Language hint:** the notebook output language first, then the
  UI language; an unknown language passes no hint and the engine
  auto-detects. Cloud calls forward only a sanitized 2–3 letter
  primary subtag.
- **Silence handling (on-device):** recordings are decoded to
  16 kHz mono, leading/trailing silence is trimmed and the peak
  is normalised before inference. A recording with no speech
  never reaches the model, so silence cannot be hallucinated
  into words; the UI says no speech was heard. Cloud/browser
  modes report no-speech the same way from their own results.
- **Microphone:** every recording path asks for echo
  cancellation, noise suppression, auto-gain and mono.
- **Chat dictation:** while the flag is on, the chat composer has
  a waveform (dictation) button — the mic icon stays reserved
  for voice notes. The first tap shows the mode settings before
  the mic opens; later taps record straight away in the saved
  mode (if a saved cloud connection has gone, the sheet reopens
  with a notice instead of failing). The transcript is inserted
  into the composer as an editable draft and is never
  auto-sent. Recording, transcribing and error states are
  announced (`aria-live`), and the status panel offers
  "Dictation settings" to change mode.
- Chat dictation keeps its 120-second cap; voice notes keep
  10 minutes.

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
- Transcription in the mode chosen on the settings choice
  (shared `DictationModeChoice`): cloud via the user's provider
  through `POST /api/v1/dictation/transcribe`; browser speech
  running alongside the recording, its final text filling the
  transcript on Transcribe; or on-device Whisper in a Web Worker
  (base by default, tiny as the Fast choice; WebGPU fp16 where
  available else WASM q8, self-hosted ONNX runtime like the
  on-device chat fallback), with download progress and cancel;
  or type it yourself. A transcription result never silently
  overwrites edits, and chat dictation only ever fills the
  editable draft.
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
  bucket. Cloud dictation reuses the same audio caps/sniff plus
  its own 20/minute bucket, language sanitization and
  connection-ownership checks; upstream failures are mapped to
  the typed provider errors with the credential scrubbed from
  every message. Deleting a source, note, notebook or account
  removes the audio blobs; account export carries the audio
  metadata and transcript (the audio file itself downloads from
  the source/note endpoints, like other originals).
- Offline queue: a save that fails on the network (never a server
  rejection) is kept in IndexedDB on that device — audio included —
  and uploads when back online or on next workspace visit, with
  per-item retry/delete. Capped at 5 queued captures. Queued audio
  is only as private as the device; the UI says it stays there.

## Limitations (known, deliberate)

- 10-minute cap: this is voice notes and dictation, not lectures.
  Chat dictation is capped at 2 minutes.
- Cloud transcription depends on the user's provider: pricing,
  free-tier limits and model availability are theirs, and a
  custom endpoint without a `whisper-1`-compatible transcription
  route will fail upstream (shown honestly, with the provider's
  error detail).
- Browser speech sends audio to the browser maker's cloud in
  most browsers, its quality/privacy terms are the maker's, and
  it is unavailable in some browsers (e.g. Firefox on Android).
- Whisper base accuracy, especially names/accents/Pidgin; no
  speaker labels. The notebook/UI language is hinted when known;
  otherwise the model auto-detects.
- First on-device transcription needs the model download; on a
  slow connection that is minutes, and the UI must keep saying
  so. It only ever starts after an explicit on-device choice.
- Safari records `audio/mp4`; Chrome/Firefox `audio/webm`. Both
  are accepted; playback uses the stored mime.
- Duration is client-reported (the server cannot cheaply decode
  every container); size and magic bytes are server-enforced.
- The offline queue is per-browser-profile, not synced, and does
  not survive clearing site data.

## Before flipping the flag in production

1. Real Android Chrome + iOS Safari: record/pause/resume, format
   accepted, playback of the saved note/source, permission-denied
   path, mic release after close.
2. Cloud dictation on the live build: connect Groq (free tier),
   OpenAI and OpenRouter in turn; confirm the transcript, the
   provider label/model shown, the charge landing on that
   provider account, and that no audio is stored by Pagr
   (server/blob storage stays empty for dictation calls).
   Confirm 403 with the flag off, 422 with no capable
   connection, and the settings sheet reopening when the saved
   cloud connection is deleted.
3. Browser dictation: Chrome (interim + final text, vendor-cloud
   warning shown) and Firefox on Android (browser choice
   disabled, device still offered).
4. Model download + first transcription time on a mid-range phone
   on Nigerian mobile data; WASM vs WebGPU timings; memory.
   Confirm no download happens until on-device is chosen and
   Transcribe pressed.
5. Accuracy sample: Col reading course notes, plus Pidgin and
   accented English; record WER for base (default) vs tiny (Fast),
   and spot-check cloud/browser accuracy on the same audio.
6. Offline: capture in airplane mode, kill the tab, reconnect,
   confirm upload; queue cap behaviour.
7. Chat dictation: first-tap settings sheet (cloud default when
   connected), transcript lands editable in the composer and
   never auto-sends, silence gives the no-speech message, mic
   release after stop/discard, and the composer still fits at
   320px wide.
8. Set `PAGR_FEATURE_VOICE_ENABLED=true` in `deploy/.env.prod`,
   redeploy, and verify the mic appears and a spoken note becomes
   a citable source on the live build.
