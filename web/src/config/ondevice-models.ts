// SPDX-License-Identifier: AGPL-3.0-only
/**
 * On-device model tiers (AI integration plan 5.1.1). WebGPU ids are
 * verified against @mlc-ai/web-llm 0.2.89's prebuilt list; sizes are
 * the plan's approximate downloads. Context is capped at 4,096
 * tokens for every tier (plan 6.2 budgeting assumes it).
 *
 * Firefox on Linux (and any browser without WebGPU) cannot run the
 * WebLLM tiers at all — WebLLM is WebGPU-only. Those browsers get
 * the WASM/CPU fallback below via @huggingface/transformers: one
 * small model, slower, but it actually runs. Its stored id carries
 * a `wasm:` prefix so the engine can route it without guessing, and
 * so a previously downloaded WebGPU model is never mistaken for it.
 */
export type OnDeviceRuntime = "webgpu" | "wasm";

export interface OnDeviceModel {
  tier: "S" | "M" | "L";
  /** Id stored in the UI store; routes the engine. */
  id: string;
  /** Short name shown in Advanced-style detail, not marketing copy. */
  name: string;
  approxDownloadMB: number;
  minMemoryMB: number;
  ctx: number;
  runtime: OnDeviceRuntime;
  /** Hugging Face repo for the WASM runtime; undefined for WebLLM. */
  repoId?: string;
}

export const ONDEVICE_MODELS: OnDeviceModel[] = [
  {
    tier: "S",
    id: "Qwen3-0.6B-q4f16_1-MLC",
    name: "Qwen3 0.6B",
    approxDownloadMB: 335,
    minMemoryMB: 1400,
    ctx: 4096,
    runtime: "webgpu",
  },
  {
    tier: "M",
    id: "Llama-3.2-1B-Instruct-q4f16_1-MLC",
    name: "Llama 3.2 1B",
    approxDownloadMB: 695,
    minMemoryMB: 900,
    ctx: 4096,
    runtime: "webgpu",
  },
  {
    tier: "L",
    id: "Qwen3-1.7B-q4f16_1-MLC",
    name: "Qwen3 1.7B",
    approxDownloadMB: 1060,
    minMemoryMB: 2200,
    ctx: 4096,
    runtime: "webgpu",
  },
];

/**
 * CPU fallback for browsers without WebGPU (Firefox on Linux today).
 * SmolLM2 360M Instruct, q4 ONNX weights, about 388 MB download.
 * Deliberately the only choice on that path: offering the WebGPU
 * tiers there would offer models that cannot run.
 */
export const WASM_FALLBACK_MODEL: OnDeviceModel = {
  tier: "S",
  id: "wasm:HuggingFaceTB/SmolLM2-360M-Instruct-q4",
  name: "SmolLM2 360M",
  approxDownloadMB: 388,
  minMemoryMB: 900,
  ctx: 4096,
  runtime: "wasm",
  repoId: "HuggingFaceTB/SmolLM2-360M-Instruct",
};

export function isWasmModelId(id: string | undefined): boolean {
  return id === WASM_FALLBACK_MODEL.id;
}

export function onDeviceModel(id: string | undefined): OnDeviceModel {
  if (isWasmModelId(id)) return WASM_FALLBACK_MODEL;
  return ONDEVICE_MODELS.find((m) => m.id === id) ?? ONDEVICE_MODELS[1]!;
}
