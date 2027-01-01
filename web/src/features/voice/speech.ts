// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Text-to-speech helpers (docs/VOICE.md). Transcription is
 * on-device Whisper only (whisper.ts / transcribe.ts): there is
 * deliberately no Web Speech recognition path, because in most
 * browsers that sends the user's voice to the browser maker's
 * cloud.
 *
 * TTS privacy rule: a remote (non-localService) voice sends the
 * text to the voice provider, so it is never picked silently.
 */

// ---- Text-to-speech (voice quizzes, Phase 2D) ----

export interface VoiceLike {
  name: string;
  lang: string;
  localService: boolean;
  default?: boolean;
}

/**
 * Pick a voice for `lang`: exact local match, then same-language
 * local, then (only with allowRemote) exact/same-language remote.
 * Returns undefined rather than silently choosing a remote voice.
 */
export function pickVoice(
  voices: VoiceLike[],
  lang: string,
  allowRemote = false,
): VoiceLike | undefined {
  const wanted = lang.toLowerCase();
  const primary = wanted.split("-")[0];
  const exact = (v: VoiceLike) => v.lang.toLowerCase() === wanted;
  const sameLanguage = (v: VoiceLike) =>
    v.lang.toLowerCase().split("-")[0] === primary;
  const local = voices.filter((v) => v.localService);
  return (
    local.find(exact) ??
    local.find(sameLanguage) ??
    (allowRemote
      ? (voices.find(exact) ?? voices.find(sameLanguage))
      : undefined)
  );
}

export type SpeakResult =
  | { status: "speaking"; voice: VoiceLike }
  | { status: "remote-only" }
  | { status: "unavailable" };

/**
 * Speak text with a local voice. `remote-only` means a voice exists
 * but using it would send the text to a provider; the caller asks
 * the user before retrying with allowRemote. The silent path is
 * always available to the caller.
 */
export function speakText(
  text: string,
  options: { lang?: string; allowRemote?: boolean; win?: Window } = {},
): SpeakResult {
  const win = options.win ?? window;
  const synth = win.speechSynthesis;
  const Utterance = (win as unknown as Record<string, unknown>)
    .SpeechSynthesisUtterance as
    | (new (text: string) => SpeechSynthesisUtterance)
    | undefined;
  if (!synth || typeof Utterance !== "function") {
    return { status: "unavailable" };
  }
  const lang = options.lang ?? "en-US";
  const voices = synth.getVoices() as VoiceLike[];
  const voice = pickVoice(voices, lang, options.allowRemote ?? false);
  if (!voice) {
    return pickVoice(voices, lang, true)
      ? { status: "remote-only" }
      : { status: "unavailable" };
  }
  synth.cancel();
  const utterance = new Utterance(text);
  utterance.lang = lang;
  utterance.voice = voice as SpeechSynthesisVoice;
  synth.speak(utterance);
  return { status: "speaking", voice };
}

export function stopSpeaking(win: Window = window): void {
  win.speechSynthesis?.cancel();
}
