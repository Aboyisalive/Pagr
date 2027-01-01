// SPDX-License-Identifier: AGPL-3.0-only
/**
 * On-device Whisper worker (Phase 1C, docs/VOICE.md).
 * `@huggingface/transformers` is imported dynamically inside the
 * worker so it stays out of the main bundle and the PWA precache
 * until the user actually transcribes, exactly like the on-device
 * chat fallback. Audio arrives as 16 kHz mono Float32 samples and
 * never leaves the device; the only network use is the one-time
 * model download from Hugging Face, cached by the library after.
 *
 * Protocol (transcribe.ts is the only caller):
 *   in:  { type: "transcribe", samples: Float32Array,
 *          modelId, language? }  (language omitted = auto-detect)
 *   out: { type: "progress", progress }   0..1 model download
 *        { type: "done", text }
 *        { type: "error", message }
 * Cancelling is done by the caller terminating this worker.
 */
import ortWasmAsyncifyMjs from "onnxruntime-web/ort-wasm-simd-threaded.asyncify.mjs?url";
import ortWasmAsyncify from "onnxruntime-web/ort-wasm-simd-threaded.asyncify.wasm?url";
import ortWasmMjs from "onnxruntime-web/ort-wasm-simd-threaded.mjs?url";
import ortWasm from "onnxruntime-web/ort-wasm-simd-threaded.wasm?url";

import { WHISPER_MODELS } from "./whisper";

/** Only the two models the UI offers may be requested. */
const ALLOWED_MODEL_IDS = new Set(
  Object.values(WHISPER_MODELS).map((model) => model.modelId),
);

export type WhisperWorkerRequest = {
  type: "transcribe";
  samples: Float32Array;
  modelId?: string;
  language?: string;
};

export type WhisperWorkerResponse =
  | { type: "progress"; progress: number }
  | { type: "done"; text: string }
  | { type: "error"; message: string };

type Transcriber = (
  samples: Float32Array,
  options: Record<string, unknown>,
) => Promise<{ text?: unknown } | { text?: unknown }[]>;

function post(message: WhisperWorkerResponse) {
  self.postMessage(message);
}

async function loadTranscriber(modelId: string): Promise<Transcriber> {
  const transformers = await import("@huggingface/transformers");
  // Weights come from the Hugging Face hub on first use and are
  // cached by the library afterwards; never probe a local /models
  // path on our own origin.
  transformers.env.allowLocalModels = false;
  // Self-host the ONNX Runtime WASM instead of the library's CDN
  // default: no third-party runtime code, works under our CSP.
  // Safari before 26 gets the non-asyncify build (same split as
  // the on-device chat worker).
  const isSafari =
    /Safari/.test(navigator.userAgent) &&
    !/Chrome|Chromium|Firefox/.test(navigator.userAgent);
  const onnx = transformers.env.backends.onnx as
    | { wasm?: { wasmPaths?: { mjs: string; wasm: string } } }
    | undefined;
  if (onnx?.wasm) {
    onnx.wasm.wasmPaths = isSafari
      ? { mjs: ortWasmMjs, wasm: ortWasm }
      : { mjs: ortWasmAsyncifyMjs, wasm: ortWasmAsyncify };
  }
  // WebGPU fp16 where an adapter really answers; WASM q8 elsewhere
  // (smaller download, the phone-safe default).
  let device: "webgpu" | "wasm" = "wasm";
  try {
    const gpu = (
      navigator as Navigator & {
        gpu?: { requestAdapter: () => Promise<unknown> };
      }
    ).gpu;
    if (gpu && (await gpu.requestAdapter())) device = "webgpu";
  } catch {
    device = "wasm";
  }
  const created = await transformers.pipeline(
    "automatic-speech-recognition",
    modelId,
    {
      dtype: device === "webgpu" ? "fp16" : "q8",
      device,
      progress_callback: (info) => {
        if (info.status === "progress_total") {
          post({
            type: "progress",
            progress: Math.min(1, Math.max(0, info.progress / 100)),
          });
        } else if (info.status === "ready") {
          post({ type: "progress", progress: 1 });
        }
      },
    },
  );
  return created as unknown as Transcriber;
}

self.onmessage = (event: MessageEvent<WhisperWorkerRequest>) => {
  if (event.data.type !== "transcribe") return;
  const { samples, language } = event.data;
  const modelId =
    event.data.modelId && ALLOWED_MODEL_IDS.has(event.data.modelId)
      ? event.data.modelId
      : WHISPER_MODELS.accurate.modelId;
  void (async () => {
    try {
      const transcriber = await loadTranscriber(modelId);
      const output = await transcriber(samples, {
        // Whisper windows are 30 s; chunk longer captures with a
        // stride so words at the seams survive.
        chunk_length_s: 30,
        stride_length_s: 5,
        task: "transcribe",
        // A known notebook/UI language is hinted; unknown stays
        // unset so the model auto-detects.
        ...(language ? { language } : {}),
      });
      const result = Array.isArray(output) ? output[0] : output;
      post({
        type: "done",
        text: typeof result?.text === "string" ? result.text.trim() : "",
      });
    } catch (error) {
      post({
        type: "error",
        message: error instanceof Error ? error.message : String(error),
      });
    }
  })();
};
