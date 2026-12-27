// SPDX-License-Identifier: AGPL-3.0-only
/**
 * On-device model tiers (AI integration plan 5.1.1). Ids verified
 * against @mlc-ai/web-llm 0.2.89's prebuilt list; sizes are the
 * plan's approximate downloads. Context is capped at 4,096 tokens
 * for every tier (plan 6.2 budgeting assumes it).
 */
export interface OnDeviceModel {
  tier: "S" | "M" | "L";
  id: string;
  /** Short name shown in Advanced-style detail, not marketing copy. */
  name: string;
  approxDownloadMB: number;
  minMemoryMB: number;
  ctx: number;
}

export const ONDEVICE_MODELS: OnDeviceModel[] = [
  {
    tier: "S",
    id: "Qwen3-0.6B-q4f16_1-MLC",
    name: "Qwen3 0.6B",
    approxDownloadMB: 335,
    minMemoryMB: 1400,
    ctx: 4096,
  },
  {
    tier: "M",
    id: "Llama-3.2-1B-Instruct-q4f16_1-MLC",
    name: "Llama 3.2 1B",
    approxDownloadMB: 695,
    minMemoryMB: 900,
    ctx: 4096,
  },
  {
    tier: "L",
    id: "Qwen3-1.7B-q4f16_1-MLC",
    name: "Qwen3 1.7B",
    approxDownloadMB: 1060,
    minMemoryMB: 2200,
    ctx: 4096,
  },
];

export function onDeviceModel(id: string | undefined): OnDeviceModel {
  return ONDEVICE_MODELS.find((m) => m.id === id) ?? ONDEVICE_MODELS[1]!;
}
