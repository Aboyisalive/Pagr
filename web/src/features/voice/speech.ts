// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Web Speech helpers for Phase 1C dictation and the Phase 2D
 * text-to-speech choice (docs/VOICE.md).
 *
 * Dictation privacy rule: recognition is only ever started in a
 * mode the UI has named. `on-device` means the browser transcribes
 * locally (Firefox desktop, or Chrome with processLocally). `cloud`
 * means the browser maker transcribes (Google/Microsoft/Apple) and
 * requires the user's explicit opt-in tick before start.
 *
 * TTS privacy rule: a remote (non-localService) voice sends the
 * text to the voice provider, so it is never picked silently.
 */

export interface RecognitionAlternativeLike {
  transcript: string;
}
export interface RecognitionResultLike {
  isFinal: boolean;
  0: RecognitionAlternativeLike;
  length: number;
}
export interface RecognitionEventLike {
  resultIndex: number;
  results: ArrayLike<RecognitionResultLike>;
}
export interface SpeechRecognitionLike {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  processLocally?: boolean;
  onresult: ((event: RecognitionEventLike) => void) | null;
  onerror: ((event: { error: string }) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort: () => void;
}

type RecognitionConstructor = new () => SpeechRecognitionLike;

export function speechRecognitionConstructor(
  win: Window = window,
): RecognitionConstructor | undefined {
  const w = win as unknown as Record<string, unknown>;
  const ctor = w.SpeechRecognition ?? w.webkitSpeechRecognition;
  return typeof ctor === "function"
    ? (ctor as RecognitionConstructor)
    : undefined;
}

export type DictationMode = "on-device" | "cloud" | "unsupported";

/**
 * Where live dictation would run in this browser. Creating one
 * recognition object to probe `processLocally` does not start the
 * microphone.
 */
export function dictationMode(win: Window = window): DictationMode {
  const ctor = speechRecognitionConstructor(win);
  if (!ctor) return "unsupported";
  // Firefox desktop ships on-device-only recognition and has no
  // processLocally switch to ask for.
  if (/Firefox\//.test(win.navigator.userAgent)) return "on-device";
  try {
    const probe = new ctor();
    if ("processLocally" in probe) return "on-device";
  } catch {
    return "unsupported";
  }
  return "cloud";
}

/**
 * Start recognition in the named mode. Callers must have the
 * opt-in tick before passing mode "cloud"; this function refuses
 * cloud mode without it as a backstop.
 */
export function startDictation(options: {
  mode: Exclude<DictationMode, "unsupported">;
  cloudOptIn: boolean;
  lang?: string;
  onFinal: (text: string) => void;
  onInterim: (text: string) => void;
  onError: (error: string) => void;
  onEnd: () => void;
  win?: Window;
}): SpeechRecognitionLike | undefined {
  if (options.mode === "cloud" && !options.cloudOptIn) {
    options.onError("cloud-opt-in-required");
    return undefined;
  }
  const ctor = speechRecognitionConstructor(options.win ?? window);
  if (!ctor) {
    options.onError("unsupported");
    return undefined;
  }
  const recognition = new ctor();
  recognition.lang = options.lang ?? "en-US";
  recognition.continuous = true;
  recognition.interimResults = true;
  if (options.mode === "on-device" && "processLocally" in recognition) {
    recognition.processLocally = true;
  }
  recognition.onresult = (event) => {
    let interim = "";
    for (let i = event.resultIndex; i < event.results.length; i++) {
      const result = event.results[i];
      const text = result[0]?.transcript ?? "";
      if (result.isFinal) {
        if (text.trim()) options.onFinal(text.trim());
      } else {
        interim += text;
      }
    }
    options.onInterim(interim);
  };
  recognition.onerror = (event) => options.onError(event.error);
  recognition.onend = () => options.onEnd();
  recognition.start();
  return recognition;
}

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
  const Utterance = (
    win as unknown as Record<string, unknown>
  ).SpeechSynthesisUtterance as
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
