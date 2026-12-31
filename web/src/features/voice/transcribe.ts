// SPDX-License-Identifier: AGPL-3.0-only
import {
  WHISPER_SIZE_MB,
  type WhisperWorkerResponse,
} from "./whisperWorker";

/**
 * Main-thread side of on-device transcription: decode the recording
 * to 16 kHz mono samples, hand them to the Whisper worker, report
 * model-download progress. The audio never leaves the device.
 */

/** Download size to quote in the consent copy for this browser. */
export function whisperDownloadMb(): number {
  const hasWebGpu =
    typeof navigator !== "undefined" && "gpu" in navigator;
  return hasWebGpu ? WHISPER_SIZE_MB.webgpu : WHISPER_SIZE_MB.wasm;
}

async function decodeTo16kMono(blob: Blob): Promise<Float32Array> {
  const bytes = await blob.arrayBuffer();
  const context = new AudioContext();
  try {
    const decoded = await context.decodeAudioData(bytes);
    const frames = Math.ceil(decoded.duration * 16_000);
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
): Transcription {
  let worker: Worker | undefined;
  let cancelled = false;
  const promise = (async () => {
    const samples = await decodeTo16kMono(blob);
    if (cancelled) throw new Error("cancelled");
    return new Promise<string>((resolve, reject) => {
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
      worker.postMessage({ type: "transcribe", samples }, [samples.buffer]);
    });
  })();
  return {
    promise,
    cancel: () => {
      cancelled = true;
      worker?.terminate();
    },
  };
}
