// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import {
  ONDEVICE_MODELS,
  WASM_FALLBACK_MODEL,
  onDeviceModel,
} from "@/config/ondevice-models";

import { isWasmCacheUrl, routeForModel } from "./engine";

describe("on-device engine routing", () => {
  it("routes only the fallback id to WASM, WebGPU tiers stay WebGPU", () => {
    expect(routeForModel(WASM_FALLBACK_MODEL.id)).toBe("wasm");
    for (const model of ONDEVICE_MODELS) {
      expect(routeForModel(model.id)).toBe("webgpu");
    }
    // A previously downloaded WebGPU model is unaffected, and an
    // unknown id never lands in the WASM worker by accident.
    expect(routeForModel("Qwen3-0.6B-q4f16_1-MLC")).toBe("webgpu");
    expect(routeForModel("something-else")).toBe("webgpu");
  });

  it("resolves the fallback model by its stored id", () => {
    expect(onDeviceModel(WASM_FALLBACK_MODEL.id)).toBe(WASM_FALLBACK_MODEL);
    expect(WASM_FALLBACK_MODEL.repoId).toBe(
      "HuggingFaceTB/SmolLM2-360M-Instruct",
    );
    expect(onDeviceModel(ONDEVICE_MODELS[0]!.id).runtime).toBe("webgpu");
  });

  it("recognises fallback cache entries for honest remove", () => {
    expect(
      isWasmCacheUrl(
        "https://huggingface.co/HuggingFaceTB/SmolLM2-360M-Instruct/resolve/main/onnx/model_q4.onnx",
      ),
    ).toBe(true);
    expect(
      isWasmCacheUrl(
        "https://cdn.jsdelivr.net/npm/onnxruntime-web@1.31.1/dist/ort-wasm-simd-threaded.asyncify.wasm",
      ),
    ).toBe(true);
    expect(
      isWasmCacheUrl(
        "http://localhost:5173/assets/ort-wasm-simd-threaded-abc.wasm",
      ),
    ).toBe(true);
    expect(isWasmCacheUrl("https://example.com/other-model.onnx")).toBe(false);
  });
});
