// SPDX-License-Identifier: AGPL-3.0-only
import {
  isWasmModelId,
  WASM_FALLBACK_MODEL,
  type OnDeviceRuntime,
} from "@/config/ondevice-models";

import type { BrowserChatMessage } from "./prompt";
import type { WasmWorkerRequest, WasmWorkerResponse } from "./wasmWorker";

/**
 * On-device engine manager: one Web Worker, one loaded model.
 * Two runtimes share this surface:
 *  - WebGPU tiers via `@mlc-ai/web-llm` (worker.ts), preferred where
 *    the browser has WebGPU.
 *  - The WASM/CPU fallback via `@huggingface/transformers`
 *    (wasmWorker.ts) for browsers without WebGPU — Firefox on Linux
 *    today. Slower and simpler, but it runs there at all.
 * Both libraries are imported dynamically (inside their workers, or
 * here for cache checks) so neither lands in the main bundle or the
 * PWA precache until setup or chat. Routing is by stored model id:
 * the fallback id is distinct, so a downloaded WebGPU model is
 * never sent to the WASM worker or the other way round.
 */
export interface LoadProgress {
  /** 0..1 */
  progress: number;
  text: string;
}

export function routeForModel(modelId: string): OnDeviceRuntime {
  return isWasmModelId(modelId) ? "wasm" : "webgpu";
}

/** Cache API bucket Transformers.js stores weights in by default. */
export const TRANSFORMERS_CACHE = "transformers-cache";

/**
 * Whether a Cache API entry belongs to the WASM fallback download:
 * the model files from the hub, plus the ONNX Runtime WASM binary
 * fetched on first setup. Pure, so remove/cache checks are testable
 * without a browser cache.
 */
export function isWasmCacheUrl(url: string): boolean {
  return (
    url.includes(WASM_FALLBACK_MODEL.repoId ?? "") ||
    url.includes("onnxruntime-web") ||
    url.includes("ort-wasm-simd-threaded")
  );
}

type Engine = {
  chat: {
    completions: {
      create: (request: {
        messages: BrowserChatMessage[];
        stream: true;
        temperature: number;
        max_tokens: number;
      }) => Promise<
        AsyncIterable<{
          choices: { delta?: { content?: string } }[];
        }>
      >;
    };
  };
  interruptGenerate: () => Promise<void>;
  unload: () => Promise<void>;
};

let worker: Worker | undefined;
let engine: Engine | undefined;
let loadedModelId: string | undefined;
let loading: Promise<void> | undefined;

export function engineLoadedModel(): string | undefined {
  return loadedModelId;
}

async function loadWebGpuEngine(
  modelId: string,
  onProgress?: (progress: LoadProgress) => void,
): Promise<void> {
  const webllm = await import("@mlc-ai/web-llm");
  if (!worker) {
    worker = new Worker(new URL("./worker.ts", import.meta.url), {
      type: "module",
    });
  }
  engine = (await webllm.CreateWebWorkerMLCEngine(worker, modelId, {
    initProgressCallback: (report) => {
      onProgress?.({ progress: report.progress, text: report.text });
    },
  })) as unknown as Engine;
  loadedModelId = modelId;
}

/* ---------------- WASM fallback worker ---------------- */

interface WasmPending {
  onToken: (text: string) => void;
  resolve: (text: string) => void;
  reject: (error: Error) => void;
  answer: string;
}

let wasmWorker: Worker | undefined;
let wasmLoadWaiter:
  | { resolve: () => void; reject: (error: Error) => void }
  | undefined;
let wasmProgress: ((progress: LoadProgress) => void) | undefined;
const wasmPending = new Map<number, WasmPending>();
let wasmNextId = 1;

function ensureWasmWorker(): Worker {
  if (wasmWorker) return wasmWorker;
  const created = new Worker(new URL("./wasmWorker.ts", import.meta.url), {
    type: "module",
  });
  created.onmessage = (event: MessageEvent<WasmWorkerResponse>) => {
    const message = event.data;
    if (message.type === "progress") {
      wasmProgress?.({ progress: message.progress, text: message.text });
    } else if (message.type === "ready") {
      loadedModelId = WASM_FALLBACK_MODEL.id;
      wasmLoadWaiter?.resolve();
      wasmLoadWaiter = undefined;
    } else if (message.type === "token") {
      const pending = wasmPending.get(message.id);
      if (pending) {
        pending.answer += message.text;
        pending.onToken(message.text);
      }
    } else if (message.type === "done") {
      const pending = wasmPending.get(message.id);
      wasmPending.delete(message.id);
      pending?.resolve(message.text || pending.answer);
    } else if (message.type === "error") {
      const error = new Error(message.message);
      if (message.id !== undefined) {
        const pending = wasmPending.get(message.id);
        wasmPending.delete(message.id);
        pending?.reject(error);
      } else {
        wasmLoadWaiter?.reject(error);
        wasmLoadWaiter = undefined;
      }
    }
  };
  created.onerror = (event) => {
    const error = new Error(event.message || "On-device worker failed");
    wasmLoadWaiter?.reject(error);
    wasmLoadWaiter = undefined;
    for (const pending of wasmPending.values()) pending.reject(error);
    wasmPending.clear();
  };
  wasmWorker = created;
  return created;
}

function postWasm(request: WasmWorkerRequest) {
  ensureWasmWorker().postMessage(request);
}

async function loadWasmEngine(
  onProgress?: (progress: LoadProgress) => void,
): Promise<void> {
  if (loadedModelId === WASM_FALLBACK_MODEL.id && wasmWorker) return;
  wasmProgress = onProgress;
  const ready = new Promise<void>((resolve, reject) => {
    wasmLoadWaiter = { resolve, reject };
  });
  postWasm({ type: "load", repoId: WASM_FALLBACK_MODEL.repoId ?? "" });
  try {
    await ready;
  } finally {
    wasmProgress = undefined;
  }
}

/** Terminate the WASM worker; pending work settles, never hangs. */
function stopWasmWorker(reason: "cancelled" | "aborted" | "unloaded") {
  wasmWorker?.terminate();
  wasmWorker = undefined;
  if (loadedModelId === WASM_FALLBACK_MODEL.id) loadedModelId = undefined;
  wasmLoadWaiter?.reject(new Error(reason));
  wasmLoadWaiter = undefined;
  for (const pending of wasmPending.values()) {
    // An aborted answer keeps whatever already streamed, matching
    // the WebGPU path; a cancelled load has nothing to keep.
    if (reason === "aborted") pending.resolve(pending.answer);
    else pending.reject(new Error(reason));
  }
  wasmPending.clear();
}

/* ---------------- Shared surface ---------------- */

export async function loadEngine(
  modelId: string,
  onProgress?: (progress: LoadProgress) => void,
): Promise<void> {
  if (loadedModelId === modelId && (engine || wasmWorker)) return;
  if (loading) return loading;
  loading = (async () => {
    if (routeForModel(modelId) === "wasm") {
      if (engine) await unloadEngine();
      await loadWasmEngine(onProgress);
    } else {
      if (wasmWorker) stopWasmWorker("unloaded");
      await loadWebGpuEngine(modelId, onProgress);
    }
  })();
  try {
    await loading;
  } finally {
    loading = undefined;
  }
}

/** Cancel a download/load: terminate the worker outright. */
export function cancelEngineLoad(): void {
  worker?.terminate();
  worker = undefined;
  engine = undefined;
  if (loadedModelId !== WASM_FALLBACK_MODEL.id) loadedModelId = undefined;
  loading = undefined;
  stopWasmWorker("cancelled");
}

export async function unloadEngine(): Promise<void> {
  try {
    await engine?.unload();
  } catch {
    /* already gone */
  }
  cancelEngineLoad();
}

export async function hasModelCached(modelId: string): Promise<boolean> {
  if (routeForModel(modelId) === "wasm") {
    try {
      if (!("caches" in globalThis)) return false;
      const cache = await caches.open(TRANSFORMERS_CACHE);
      const keys = await cache.keys();
      // The q4 weights are the download; tokenizer/config alone do
      // not mean setup finished.
      return keys.some((request) => request.url.includes("model_q4.onnx"));
    } catch {
      return false;
    }
  }
  try {
    const webllm = await import("@mlc-ai/web-llm");
    return await webllm.hasModelInCache(modelId);
  } catch {
    return false;
  }
}

export async function deleteModelCached(modelId: string): Promise<void> {
  if (routeForModel(modelId) === "wasm") {
    if (loadedModelId === modelId || wasmWorker) {
      stopWasmWorker("unloaded");
    }
    if (!("caches" in globalThis)) return;
    const cache = await caches.open(TRANSFORMERS_CACHE);
    const keys = await cache.keys();
    await Promise.all(
      keys
        .filter((request) => isWasmCacheUrl(request.url))
        .map((request) => cache.delete(request)),
    );
    return;
  }
  if (loadedModelId === modelId) await unloadEngine();
  const webllm = await import("@mlc-ai/web-llm");
  await webllm.deleteModelAllInfoInCache(modelId);
}

/**
 * Stream a short completion from the on-device model. Abort via
 * `signal` interrupts generation: interruptGenerate on WebGPU,
 * terminating the worker on WASM (the model reloads from cache on
 * next use).
 */
export async function streamOnDevice(
  modelId: string,
  messages: BrowserChatMessage[],
  options: {
    maxTokens?: number;
    signal: AbortSignal;
    onToken: (text: string) => void;
    onLoadProgress?: (progress: LoadProgress) => void;
  },
): Promise<string> {
  await loadEngine(modelId, options.onLoadProgress);

  if (routeForModel(modelId) === "wasm") {
    const id = wasmNextId++;
    const done = new Promise<string>((resolve, reject) => {
      wasmPending.set(id, {
        onToken: options.onToken,
        resolve,
        reject,
        answer: "",
      });
    });
    const onAbort = () => stopWasmWorker("aborted");
    options.signal.addEventListener("abort", onAbort, { once: true });
    try {
      if (options.signal.aborted) {
        stopWasmWorker("aborted");
      } else {
        postWasm({
          type: "generate",
          id,
          messages,
          maxTokens: options.maxTokens ?? 512,
        });
      }
      return await done;
    } finally {
      options.signal.removeEventListener("abort", onAbort);
    }
  }

  const loaded = engine;
  if (!loaded) throw new Error("On-device engine did not load");
  const onAbort = () => {
    void loaded.interruptGenerate().catch(() => undefined);
  };
  options.signal.addEventListener("abort", onAbort, { once: true });
  try {
    const stream = await loaded.chat.completions.create({
      messages,
      stream: true,
      temperature: 0.3,
      max_tokens: options.maxTokens ?? 512,
    });
    let answer = "";
    for await (const chunk of stream) {
      if (options.signal.aborted) break;
      const text = chunk.choices[0]?.delta?.content ?? "";
      if (text) {
        answer += text;
        options.onToken(text);
      }
    }
    return answer;
  } finally {
    options.signal.removeEventListener("abort", onAbort);
  }
}
