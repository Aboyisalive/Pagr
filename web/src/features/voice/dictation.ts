// SPDX-License-Identifier: AGPL-3.0-only
import { ApiProblemError, CSRF_HEADER, CSRF_VALUE } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

/**
 * Cloud dictation (slice B): the three transcription modes and the
 * rules for picking between them.
 *
 * - "cloud": audio is forwarded by the Pagr server to the user's
 *   OWN connected provider (their encrypted credential, decrypted
 *   server-side for that one call). Pagr never pays and never
 *   stores the audio. Only connections that expose an
 *   /audio/transcriptions endpoint qualify (see cloudTargetFor,
 *   mirroring backend DictationTargetFor).
 * - "browser": the browser's SpeechRecognition. In most browsers
 *   the audio goes to the browser maker's cloud — free, but not
 *   private.
 * - "device": on-device Whisper. Private and offline, but needs a
 *   one-time model download (100 MB+) that must only ever happen
 *   after the user explicitly chooses this mode.
 *
 * The user's mode choice and a v2 consent are persisted together;
 * the old on-device-only consent ("pagr.voice.chatDictationConsent")
 * deliberately does not count, because it never covered cloud or
 * browser-maker transcription.
 */

export type DictationMode = "cloud" | "browser" | "device";

export const DICTATION_MODE_STORAGE_KEY = "pagr.voice.dictationMode";
export const DICTATION_CONSENT_STORAGE_KEY = "pagr.voice.dictationConsent";
export const DICTATION_CONSENT_VALUE = "v2";

type StorageLike = Pick<Storage, "getItem" | "setItem">;

function defaultStorage(): StorageLike | undefined {
  try {
    return typeof localStorage !== "undefined" ? localStorage : undefined;
  } catch {
    return undefined;
  }
}

/** Persisted mode choice; anything unknown means "ask again". */
export function loadDictationMode(
  storage: StorageLike | undefined = defaultStorage(),
): DictationMode | undefined {
  try {
    const raw = storage?.getItem(DICTATION_MODE_STORAGE_KEY);
    return raw === "cloud" || raw === "browser" || raw === "device"
      ? raw
      : undefined;
  } catch {
    return undefined;
  }
}

/** Whether the user has consented to the current (v2) mode choice. */
export function hasDictationConsent(
  storage: StorageLike | undefined = defaultStorage(),
): boolean {
  try {
    return (
      storage?.getItem(DICTATION_CONSENT_STORAGE_KEY) ===
      DICTATION_CONSENT_VALUE
    );
  } catch {
    return false;
  }
}

/** Persist mode + v2 consent together (the settings-sheet action). */
export function saveDictationChoice(
  mode: DictationMode,
  storage: StorageLike | undefined = defaultStorage(),
): void {
  try {
    storage?.setItem(DICTATION_CONSENT_STORAGE_KEY, DICTATION_CONSENT_VALUE);
    storage?.setItem(DICTATION_MODE_STORAGE_KEY, mode);
  } catch {
    // Private mode / quota: the choice will simply be asked again.
  }
}

/** The slice of a provider connection dictation needs. */
export interface DictationConnectionLike {
  id?: string;
  kind: string;
  adapter: string;
  base_url?: string | null;
  status?: string;
  last_used_at?: string | null;
  created_at?: string;
}

/** Which cost line the UI shows; all billed to the user's account. */
export type DictationCostKey = "openrouter" | "openai" | "groq" | "custom";

export interface CloudDictationTarget {
  label: string;
  model: string;
  costKey: DictationCostKey;
}

function dictationHost(baseURL: string | null | undefined): string {
  if (!baseURL) return "";
  try {
    return new URL(baseURL).hostname.toLowerCase();
  } catch {
    return "";
  }
}

/**
 * Mirror of backend DictationTargetFor: which provider/model a
 * connection would transcribe with, or undefined when it cannot.
 * OpenRouter ~$0.03/hour of audio, OpenAI $0.0045/min, Groq free
 * tier then ~$0.11/hour, custom = your endpoint's pricing — always
 * billed to the user's own provider account; Pagr pays nothing.
 */
export function cloudTargetFor(
  connection: DictationConnectionLike,
): CloudDictationTarget | undefined {
  const { kind, adapter } = connection;
  const host = dictationHost(connection.base_url);

  if (adapter === "anthropic") return undefined;
  if (kind === "meta" || kind === "chatgpt_plan" || kind === "local_endpoint") {
    return undefined;
  }
  if (
    host === "api.meta.ai" ||
    host === "generativelanguage.googleapis.com" ||
    host === "integrate.api.nvidia.com" ||
    host === "api.deepseek.com" ||
    host === "api.anthropic.com"
  ) {
    return undefined;
  }
  if (kind === "openrouter" || host === "openrouter.ai") {
    return {
      label: "OpenRouter",
      model: "openai/whisper-large-v3",
      costKey: "openrouter",
    };
  }
  if (host === "api.openai.com") {
    return { label: "OpenAI", model: "gpt-transcribe", costKey: "openai" };
  }
  if (host === "api.groq.com") {
    return { label: "Groq", model: "whisper-large-v3", costKey: "groq" };
  }
  if (adapter === "openai_chat" || adapter === "openai_responses") {
    return {
      label: "Custom endpoint",
      model: "whisper-1",
      costKey: "custom",
    };
  }
  return undefined;
}

export interface PickedCloudConnection<T extends DictationConnectionLike> {
  connection: T;
  target: CloudDictationTarget;
}

function timeValue(value: string | null | undefined): number {
  if (!value) return Number.NEGATIVE_INFINITY;
  const parsed = Date.parse(value);
  return Number.isNaN(parsed) ? Number.NEGATIVE_INFINITY : parsed;
}

/**
 * The best active dictation-capable connection: most recently used
 * first (never-used last), then most recently created — the same
 * ordering the server applies when no connection_id is sent.
 */
export function pickCloudConnection<T extends DictationConnectionLike>(
  connections: readonly T[] | undefined,
): PickedCloudConnection<T> | undefined {
  if (!connections) return undefined;
  const capable: PickedCloudConnection<T>[] = [];
  for (const connection of connections) {
    if (connection.status !== "active") continue;
    const target = cloudTargetFor(connection);
    if (target) capable.push({ connection, target });
  }
  capable.sort((a, b) => {
    const usedA = timeValue(a.connection.last_used_at);
    const usedB = timeValue(b.connection.last_used_at);
    if (usedA !== usedB) return usedB - usedA;
    const createdA = timeValue(a.connection.created_at);
    const createdB = timeValue(b.connection.created_at);
    if (createdA !== createdB) return createdB - createdA;
    return String(a.connection.id ?? "").localeCompare(
      String(b.connection.id ?? ""),
    );
  });
  return capable[0];
}

interface SpeechRecognitionGlobalLike {
  SpeechRecognition?: BrowserSpeechRecognitionCtor;
  webkitSpeechRecognition?: BrowserSpeechRecognitionCtor;
}

/** Whether this browser offers SpeechRecognition (e.g. not Firefox on Android). */
export function browserSpeechSupported(
  globalLike: SpeechRecognitionGlobalLike | undefined = typeof window !==
  "undefined"
    ? (window as unknown as SpeechRecognitionGlobalLike)
    : undefined,
): boolean {
  return Boolean(
    globalLike?.SpeechRecognition ?? globalLike?.webkitSpeechRecognition,
  );
}

export interface CloudTranscription {
  text: string;
  providerLabel: string;
  model: string;
}

const AUDIO_EXTENSIONS: Record<string, string> = {
  "audio/webm": "webm",
  "audio/ogg": "ogg",
  "audio/mp4": "m4a",
  "audio/x-m4a": "m4a",
  "audio/mpeg": "mp3",
  "audio/wav": "wav",
  "audio/x-wav": "wav",
};

type DictationTranscribeResponse =
  components["schemas"]["DictationTranscribeResponse"];

/**
 * Upload one recording to POST /api/v1/dictation/transcribe, where
 * the server forwards it to the user's own provider. The audio is
 * never stored by Pagr. On failure the thrown Error carries the
 * server's problem detail (ApiProblemError). An AbortSignal cancels
 * the upload; the resulting AbortError propagates unchanged.
 */
export async function transcribeViaCloud(
  blob: Blob,
  options: {
    durationMs: number;
    language?: string;
    signal?: AbortSignal;
    connectionId?: string;
  },
): Promise<CloudTranscription> {
  const mimeType = (blob.type || "audio/webm").split(";")[0];
  const ext = AUDIO_EXTENSIONS[mimeType] ?? "webm";
  const form = new FormData();
  form.set("file", blob, `dictation.${ext}`);
  form.set("duration_ms", String(Math.round(options.durationMs)));
  if (options.language) form.set("language", options.language);
  if (options.connectionId) {
    form.set("connection_id", options.connectionId);
  }
  // Never set Content-Type by hand: the browser (and the test
  // multipart parser) needs the generated boundary.
  const response = await fetch("/api/v1/dictation/transcribe", {
    method: "POST",
    credentials: "include",
    headers: { [CSRF_HEADER]: CSRF_VALUE },
    body: form,
    signal: options.signal,
  });
  if (!response.ok) {
    const problem = (await response.json().catch(() => undefined)) as
      | { detail?: string; title?: string }
      | undefined;
    throw new ApiProblemError(
      response.status,
      problem as ConstructorParameters<typeof ApiProblemError>[1],
    );
  }
  const data = (await response.json()) as DictationTranscribeResponse;
  return {
    text: data.text,
    providerLabel: data.provider_label,
    model: data.model,
  };
}

// --- Browser SpeechRecognition (minimal local typings, no any) ---

interface BrowserSpeechAlternative {
  transcript: string;
}

interface BrowserSpeechResultItem {
  isFinal: boolean;
  0: BrowserSpeechAlternative;
  length: number;
}

interface BrowserSpeechResultEvent {
  resultIndex: number;
  results: ArrayLike<BrowserSpeechResultItem>;
}

interface BrowserSpeechErrorEvent {
  error: string;
}

interface BrowserSpeechRecognitionInstance {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  onresult: ((event: BrowserSpeechResultEvent) => void) | null;
  onerror: ((event: BrowserSpeechErrorEvent) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
  abort: () => void;
}

type BrowserSpeechRecognitionCtor = new () => BrowserSpeechRecognitionInstance;

export interface BrowserDictationHandlers {
  language?: string;
  /** Latest combined text (settled finals plus the current interim). */
  onInterim: (text: string) => void;
  /** Final transcript, delivered once when recognition ends. */
  onFinal: (text: string) => void;
  onError: (error: Error) => void;
}

/**
 * Wrap SpeechRecognition as continuous dictation: interim results
 * stream to onInterim, and stop() ends recognition gracefully so
 * the settled final transcript arrives via onFinal. Returns the
 * stop function. When recognition is unsupported, onError fires
 * immediately (callers should also gate on browserSpeechSupported).
 */
export function startBrowserDictation(
  handlers: BrowserDictationHandlers,
): () => void {
  const globalLike = window as unknown as SpeechRecognitionGlobalLike;
  const Ctor =
    globalLike.SpeechRecognition ?? globalLike.webkitSpeechRecognition;
  if (!Ctor) {
    handlers.onError(new Error("SpeechRecognition is not available"));
    return () => undefined;
  }

  let recognition: BrowserSpeechRecognitionInstance;
  try {
    recognition = new Ctor();
  } catch {
    handlers.onError(new Error("SpeechRecognition could not start"));
    return () => undefined;
  }
  recognition.continuous = true;
  recognition.interimResults = true;
  if (handlers.language) recognition.lang = handlers.language;

  let finalText = "";
  let stopped = false;
  let errored = false;
  let finalSent = false;

  recognition.onresult = (event) => {
    let interim = "";
    for (let i = event.resultIndex; i < event.results.length; i++) {
      const result = event.results[i];
      const transcript = result?.[0]?.transcript ?? "";
      if (result?.isFinal) {
        finalText = `${finalText} ${transcript}`.trim();
      } else {
        interim = `${interim} ${transcript}`.trim();
      }
    }
    handlers.onInterim(`${finalText} ${interim}`.trim());
  };
  recognition.onerror = (event) => {
    if (stopped && event.error === "aborted") return;
    errored = true;
    handlers.onError(new Error(event.error || "speech recognition failed"));
  };
  recognition.onend = () => {
    if (finalSent || errored) return;
    finalSent = true;
    handlers.onFinal(finalText.trim());
  };

  try {
    recognition.start();
  } catch (startError) {
    handlers.onError(
      startError instanceof Error
        ? startError
        : new Error("recognition failed"),
    );
    return () => undefined;
  }

  return () => {
    if (stopped) return;
    stopped = true;
    try {
      recognition.stop();
    } catch {
      // Already ended; onend will not fire again, nothing to do.
    }
  };
}
