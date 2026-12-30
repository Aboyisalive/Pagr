// SPDX-License-Identifier: AGPL-3.0-only
/**
 * Dedicated Web Worker for the WASM/CPU fallback (browsers without
 * WebGPU, e.g. Firefox on Linux). `@huggingface/transformers` is
 * imported dynamically inside the worker so it stays out of the main
 * bundle and the PWA precache until setup or chat, exactly like the
 * WebLLM worker. Generation here never freezes the UI; cancelling
 * is done by the engine terminating this worker outright.
 *
 * Protocol (engine.ts is the only caller):
 *   in:  { type: "load", repoId }
 *        { type: "generate", id, messages, maxTokens }
 *   out: { type: "progress", progress, text }
 *        { type: "ready" }
 *        { type: "token", id, text }
 *        { type: "done", id, text }
 *        { type: "error", id?, message }
 */
import ortWasmAsyncifyMjs from "onnxruntime-web/ort-wasm-simd-threaded.asyncify.mjs?url";
import ortWasmAsyncify from "onnxruntime-web/ort-wasm-simd-threaded.asyncify.wasm?url";
import ortWasmMjs from "onnxruntime-web/ort-wasm-simd-threaded.mjs?url";
import ortWasm from "onnxruntime-web/ort-wasm-simd-threaded.wasm?url";

import type { BrowserChatMessage } from "./prompt";

export type WasmWorkerRequest =
  | { type: "load"; repoId: string }
  | {
      type: "generate";
      id: number;
      messages: BrowserChatMessage[];
      maxTokens: number;
    };

export type WasmWorkerResponse =
  | { type: "progress"; progress: number; text: string }
  | { type: "ready" }
  | { type: "token"; id: number; text: string }
  | { type: "done"; id: number; text: string }
  | { type: "error"; id?: number; message: string };

type Generator = {
  (
    messages: BrowserChatMessage[],
    options: Record<string, unknown>,
  ): Promise<unknown>;
  tokenizer: unknown;
};

let generator: Generator | undefined;
let loading: Promise<Generator> | undefined;

function post(message: WasmWorkerResponse) {
  self.postMessage(message);
}

async function load(repoId: string): Promise<Generator> {
  if (generator) return generator;
  if (loading) return loading;
  loading = (async () => {
    const transformers = await import("@huggingface/transformers");
    // Weights come from the Hugging Face hub on first setup and are
    // cached by the library in the Cache API afterwards; never probe
    // a local /models path on our own origin.
    transformers.env.allowLocalModels = false;
    // Self-host the ONNX Runtime WASM instead of the library's CDN
    // default: no third-party runtime code, and it works under our
    // CSP. Safari before 26 cannot use the asyncify build (the same
    // split the library makes by default), so it gets the plain one;
    // only the chosen pair is ever fetched, then cached.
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
    const created = await transformers.pipeline("text-generation", repoId, {
      dtype: "q4",
      device: "wasm",
      progress_callback: (info) => {
        if (info.status === "progress_total") {
          post({
            type: "progress",
            progress: Math.min(1, Math.max(0, info.progress / 100)),
            text: "Downloading",
          });
        } else if (info.status === "ready") {
          post({ type: "progress", progress: 1, text: "Ready" });
        }
      },
    });
    generator = created as unknown as Generator;
    return generator;
  })();
  try {
    return await loading;
  } catch (error) {
    loading = undefined;
    throw error;
  }
}

async function generate(
  request: Extract<WasmWorkerRequest, { type: "generate" }>,
  repoId: string,
) {
  const transformers = await import("@huggingface/transformers");
  const pipe = await load(repoId);
  let answer = "";
  const streamer = new transformers.TextStreamer(
    pipe.tokenizer as never,
    {
      skip_prompt: true,
      skip_special_tokens: true,
      callback_function: (text: string) => {
        if (!text) return;
        answer += text;
        post({ type: "token", id: request.id, text });
      },
    },
  );
  const output = (await pipe(request.messages, {
    max_new_tokens: request.maxTokens,
    do_sample: true,
    temperature: 0.3,
    return_full_text: false,
    streamer,
  })) as { generated_text?: unknown }[] | undefined;
  // Chat output is the full message list; the last assistant turn is
  // the answer. Prefer it over the streamed pieces when present so
  // the saved text is complete even if a piece was held back.
  const generated = output?.[0]?.generated_text;
  if (Array.isArray(generated)) {
    const last = generated[generated.length - 1] as
      | { content?: unknown }
      | undefined;
    if (typeof last?.content === "string" && last.content) {
      answer = last.content;
    }
  } else if (typeof generated === "string" && generated) {
    answer = generated;
  }
  post({ type: "done", id: request.id, text: answer });
}

let repoId = "";

self.onmessage = (event: MessageEvent<WasmWorkerRequest>) => {
  const request = event.data;
  if (request.type === "load") {
    repoId = request.repoId;
    load(repoId)
      .then(() => post({ type: "ready" }))
      .catch((error: unknown) =>
        post({
          type: "error",
          message: error instanceof Error ? error.message : String(error),
        }),
      );
    return;
  }
  generate(request, repoId).catch((error: unknown) =>
    post({
      type: "error",
      id: request.id,
      message: error instanceof Error ? error.message : String(error),
    }),
  );
};
