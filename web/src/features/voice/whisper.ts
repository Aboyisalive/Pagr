// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Shared on-device Whisper choices and audio preparation.
 *
 * Accuracy is the default: whisper-base unless the user picks the
 * smaller/faster whisper-tiny. The choice is persisted on this
 * device only. Audio is prepared locally (silence trimmed, peak
 * normalised) before it reaches the worker, and pure silence never
 * reaches the model at all, so Whisper cannot hallucinate words
 * out of an empty recording. No audio is sent anywhere for
 * transcription; the only network use is the one-time model
 * download, whose size the UI states before the mic opens.
 */

export type WhisperModelChoice = "accurate" | "fast";

export interface WhisperModel {
  choice: WhisperModelChoice;
  modelId: string;
  /** Approximate one-time download, CPU/WASM (q8) path. */
  wasmMb: number;
  /** Approximate one-time download, WebGPU (fp16) path. */
  webgpuMb: number;
}

export const WHISPER_MODELS: Record<WhisperModelChoice, WhisperModel> = {
  accurate: {
    choice: "accurate",
    modelId: "onnx-community/whisper-base",
    wasmMb: 80,
    webgpuMb: 146,
  },
  fast: {
    choice: "fast",
    modelId: "onnx-community/whisper-tiny",
    wasmMb: 39,
    webgpuMb: 73,
  },
};

export const DEFAULT_WHISPER_MODEL: WhisperModelChoice = "accurate";

const MODEL_STORAGE_KEY = "pagr.voice.whisperModel";

type StorageLike = Pick<Storage, "getItem" | "setItem">;

function defaultStorage(): StorageLike | undefined {
  try {
    return typeof localStorage !== "undefined" ? localStorage : undefined;
  } catch {
    return undefined;
  }
}

/** Persisted model choice; anything unknown falls back to Accurate. */
export function loadWhisperModelChoice(
  storage: StorageLike | undefined = defaultStorage(),
): WhisperModelChoice {
  try {
    const raw = storage?.getItem(MODEL_STORAGE_KEY);
    return raw === "fast" || raw === "accurate" ? raw : DEFAULT_WHISPER_MODEL;
  } catch {
    return DEFAULT_WHISPER_MODEL;
  }
}

export function saveWhisperModelChoice(
  choice: WhisperModelChoice,
  storage: StorageLike | undefined = defaultStorage(),
): void {
  try {
    storage?.setItem(MODEL_STORAGE_KEY, choice);
  } catch {
    // Private mode / quota: the choice just will not persist.
  }
}

export function hasWebGpu(
  nav: Navigator | undefined = typeof navigator !== "undefined"
    ? navigator
    : undefined,
): boolean {
  return Boolean(nav && "gpu" in nav);
}

/** Download size to quote for this browser and model choice. */
export function whisperDownloadMb(
  choice: WhisperModelChoice,
  webGpu: boolean = hasWebGpu(),
): number {
  const model = WHISPER_MODELS[choice];
  return webGpu ? model.webgpuMb : model.wasmMb;
}

/**
 * Whisper language codes we are willing to hint. A hint outside
 * this set is worse than none: unknown languages return undefined
 * and the model auto-detects instead.
 */
const WHISPER_LANGUAGES = new Set([
  "af",
  "am",
  "ar",
  "as",
  "az",
  "ba",
  "be",
  "bg",
  "bn",
  "bo",
  "br",
  "bs",
  "ca",
  "cs",
  "cy",
  "da",
  "de",
  "el",
  "en",
  "es",
  "et",
  "eu",
  "fa",
  "fi",
  "fo",
  "fr",
  "gl",
  "gu",
  "ha",
  "haw",
  "he",
  "hi",
  "hr",
  "ht",
  "hu",
  "hy",
  "id",
  "ig",
  "is",
  "it",
  "ja",
  "jw",
  "ka",
  "kk",
  "km",
  "kn",
  "ko",
  "la",
  "lb",
  "ln",
  "lo",
  "lt",
  "lv",
  "mg",
  "mi",
  "mk",
  "ml",
  "mn",
  "mr",
  "ms",
  "mt",
  "my",
  "ne",
  "nl",
  "nn",
  "no",
  "oc",
  "pa",
  "pl",
  "ps",
  "pt",
  "ro",
  "ru",
  "sa",
  "sd",
  "si",
  "sk",
  "sl",
  "sn",
  "so",
  "sq",
  "sr",
  "su",
  "sv",
  "sw",
  "ta",
  "te",
  "tg",
  "th",
  "tk",
  "tl",
  "tr",
  "tt",
  "uk",
  "ur",
  "uz",
  "vi",
  "yi",
  "yo",
  "zh",
]);

function primarySubtag(language: string | undefined): string | undefined {
  if (!language) return undefined;
  const primary = language.trim().toLowerCase().split(/[-_]/)[0];
  return primary && WHISPER_LANGUAGES.has(primary) ? primary : undefined;
}

/**
 * Language hint for transcription: the notebook language first,
 * then the UI language, then undefined (Whisper auto-detects).
 */
export function whisperLanguageHint(
  notebookLanguage: string | undefined,
  uiLanguage: string | undefined,
): string | undefined {
  return primarySubtag(notebookLanguage) ?? primarySubtag(uiLanguage);
}

/**
 * Microphone constraints for every recording path: echo
 * cancellation, noise suppression and auto-gain on, mono. No
 * forced sample rate, which some devices reject outright.
 */
export const MIC_CONSTRAINTS: MediaStreamConstraints = {
  audio: {
    echoCancellation: true,
    noiseSuppression: true,
    autoGainControl: true,
    channelCount: 1,
  },
};

const MIME_CANDIDATES = [
  "audio/webm;codecs=opus",
  "audio/webm",
  "audio/mp4",
  "audio/ogg;codecs=opus",
  "audio/ogg",
];

export function pickRecorderMimeType(): string | undefined {
  if (typeof MediaRecorder === "undefined") return undefined;
  return MIME_CANDIDATES.find((mime) => MediaRecorder.isTypeSupported(mime));
}

/** Below this peak (full scale = 1) a recording is treated as silence. */
const SILENCE_PEAK = 0.004;
/** A frame counts as speech above this share of the overall peak. */
const ACTIVE_SHARE = 0.05;
const FRAME_MS = 10;
const PAD_MS = 200;
const TARGET_PEAK = 0.95;
/** Cap the normalisation gain so room noise is not blown up. */
const MAX_GAIN = 24;

/**
 * Trim leading/trailing silence and peak-normalise 16 kHz mono
 * samples for Whisper. Returns an empty array when there is no
 * speech to transcribe; callers must treat that as "no speech
 * heard" and not run the model. (This module is the on-device
 * path only; the cloud and browser modes live in dictation.ts.)
 */
export function prepareSamplesForWhisper(
  samples: Float32Array,
  sampleRate = 16_000,
): Float32Array {
  if (samples.length === 0) return new Float32Array(0);
  let peak = 0;
  for (const sample of samples) {
    const magnitude = Math.abs(sample);
    if (magnitude > peak) peak = magnitude;
  }
  if (peak < SILENCE_PEAK) return new Float32Array(0);

  const frameSize = Math.max(1, Math.round((sampleRate * FRAME_MS) / 1000));
  const threshold = Math.max(SILENCE_PEAK, peak * ACTIVE_SHARE);
  let firstActive = -1;
  let lastActive = -1;
  for (let start = 0; start < samples.length; start += frameSize) {
    const end = Math.min(samples.length, start + frameSize);
    let framePeak = 0;
    for (let i = start; i < end; i++) {
      const magnitude = Math.abs(samples[i]);
      if (magnitude > framePeak) framePeak = magnitude;
    }
    if (framePeak > threshold) {
      if (firstActive < 0) firstActive = start;
      lastActive = end;
    }
  }
  if (firstActive < 0) return new Float32Array(0);

  const pad = Math.round((sampleRate * PAD_MS) / 1000);
  const from = Math.max(0, firstActive - pad);
  const to = Math.min(samples.length, lastActive + pad);
  const trimmed = samples.slice(from, to);

  let trimmedPeak = 0;
  for (const sample of trimmed) {
    const magnitude = Math.abs(sample);
    if (magnitude > trimmedPeak) trimmedPeak = magnitude;
  }
  if (trimmedPeak === 0 || trimmedPeak >= TARGET_PEAK) return trimmed;
  const gain = Math.min(MAX_GAIN, TARGET_PEAK / trimmedPeak);
  const normalised = new Float32Array(trimmed.length);
  for (let i = 0; i < trimmed.length; i++) {
    normalised[i] = Math.max(-1, Math.min(1, trimmed[i] * gain));
  }
  return normalised;
}
