// SPDX-License-Identifier: AGPL-3.0-only
import type { BrowserChatMessage } from "./prompt";

/**
 * On-device engine manager: one Web Worker, one loaded model.
 * `@mlc-ai/web-llm` is imported dynamically so it stays out of the
 * main bundle (and out of the PWA precache) until setup or chat.
 */
export interface LoadProgress {
  /** 0..1 */
  progress: number;
  text: string;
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
let loading: Promise<Engine> | undefined;

export function engineLoadedModel(): string | undefined {
  return loadedModelId;
}

export async function loadEngine(
  modelId: string,
  onProgress?: (progress: LoadProgress) => void,
): Promise<Engine> {
  if (engine && loadedModelId === modelId) return engine;
  if (loading) return loading;
  loading = (async () => {
    const webllm = await import("@mlc-ai/web-llm");
    if (!worker) {
      worker = new Worker(new URL("./worker.ts", import.meta.url), {
        type: "module",
      });
    }
    const created = (await webllm.CreateWebWorkerMLCEngine(worker, modelId, {
      initProgressCallback: (report) => {
        onProgress?.({ progress: report.progress, text: report.text });
      },
    })) as unknown as Engine;
    engine = created;
    loadedModelId = modelId;
    return created;
  })();
  try {
    return await loading;
  } finally {
    loading = undefined;
  }
}

/** Cancel a download/load: terminate the worker outright. */
export function cancelEngineLoad(): void {
  worker?.terminate();
  worker = undefined;
  engine = undefined;
  loadedModelId = undefined;
  loading = undefined;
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
  try {
    const webllm = await import("@mlc-ai/web-llm");
    return await webllm.hasModelInCache(modelId);
  } catch {
    return false;
  }
}

export async function deleteModelCached(modelId: string): Promise<void> {
  if (loadedModelId === modelId) await unloadEngine();
  const webllm = await import("@mlc-ai/web-llm");
  await webllm.deleteModelAllInfoInCache(modelId);
}

/**
 * Stream a short completion from the on-device model. Abort via
 * `signal` interrupts generation in the worker.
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
  const loaded = await loadEngine(modelId, options.onLoadProgress);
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
