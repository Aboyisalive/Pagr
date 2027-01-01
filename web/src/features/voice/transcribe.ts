// SPDX-License-Identifier: AGPL-3.0-only
import {
  DEFAULT_WHISPER_MODEL,
  WHISPER_MODELS,
  prepareSamplesForWhisper,
  type WhisperModelChoice,
} from "./whisper";
import type { WhisperWorkerResponse } from "./whisperWorker";

/**
 * Main-thread side of on-device transcription: decode the recording
 * to 16 kHz mono samples, trim silence and peak-normalise, then
 * hand the samples to the Whisper worker and report model-download
 * progress. The audio never leaves the device. A recording with
 * no speech resolves to "" without loading the model at all, so
 * silence cannot be hallucinated into words.
 */

export interface TranscribeOptions {
  model?: WhisperModelChoice;
  /** Whisper language hint; undefined means auto-detect. */
  language?: string;
}

async function decodeTo16kMono(blob: Blob): Promise<Float32Array> {
  const bytes = await blob.arrayBuffer();
  const context = new AudioContext();
  try {
    const decoded = await context.decodeAudioData(bytes);
    const frames = Math.max(1, Math.ceil(decoded.duration * 16_000));
    const offline = new OfflineAudioContext(1, frames, 16_000);
    const source = offline.createBufferSource();
    source.buffer = decoded;
    source.connect(offline.destination);
    source.start();
    const rendered = await offline.startRendering();
    return rendered.getChannelData(0).slice();
  } finally {
    void context.close().catch(() => undefined);
  }
}

export interface Transcription {
  promise: Promise<string>;
  cancel: () => void;
}

export function transcribeOnDevice(
  blob: Blob,
  onProgress: (progress: number) => void,
  options: TranscribeOptions = {},
): Transcription {
  let worker: Worker | undefined;
  let cancelled = false;
  let rejectPending: ((error: Error) => void) | undefined;
  const promise = (async () => {
    const decoded = await decodeTo16kMono(blob);
    if (cancelled) throw new Error("cancelled");
    const samples = prepareSamplesForWhisper(decoded, 16_000);
    if (samples.length === 0) return "";
    const model = WHISPER_MODELS[options.model ?? DEFAULT_WHISPER_MODEL];
    return new Promise<string>((resolve, reject) => {
      rejectPending = reject;
      worker = new Worker(new URL("./whisperWorker.ts", import.meta.url), {
        type: "module",
      });
      worker.onmessage = (event: MessageEvent<WhisperWorkerResponse>) => {
        const message = event.data;
        if (message.type === "progress") {
          onProgress(message.progress);
        } else if (message.type === "done") {
          worker?.terminate();
          resolve(message.text);
        } else {
          worker?.terminate();
          reject(new Error(message.message));
        }
      };
      worker.onerror = (event) => {
        worker?.terminate();
        reject(new Error(event.message || "transcription worker failed"));
      };
      worker.postMessage(
        {
          type: "transcribe",
          samples,
          modelId: model.modelId,
          language: options.language,
        },
        [samples.buffer],
      );
    });
  })();
  return {
    promise,
    cancel: () => {
      cancelled = true;
      worker?.terminate();
      rejectPending?.(new Error("cancelled"));
    },
  };
}
