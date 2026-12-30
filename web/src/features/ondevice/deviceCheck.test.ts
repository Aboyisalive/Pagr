// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import { WASM_FALLBACK_MODEL } from "@/config/ondevice-models";

import { classifyDevice } from "./deviceCheck";

const base = { hasWebGpu: true, hasAdapter: true, isIOS: false };

describe("device check (F9)", () => {
  it("limited with the processor fallback without WebGPU or an adapter", () => {
    // Firefox on Linux: no WebGPU by default, and WebLLM has no
    // non-WebGPU path, so this must offer the WASM model instead of
    // telling the user to switch browsers.
    for (const caps of [
      { ...base, hasWebGpu: false, hasAdapter: false },
      { ...base, hasAdapter: false },
    ]) {
      const verdict = classifyDevice(caps);
      expect(verdict.classification).toBe("limited");
      expect(verdict.reason).toBe("wasm");
      expect(verdict.model).toBe(WASM_FALLBACK_MODEL);
      expect(verdict.model?.runtime).toBe("wasm");
    }
  });

  it("unsupported when storage cannot hold the download, either runtime", () => {
    const webgpu = classifyDevice({ ...base, freeStorageMB: 400 });
    expect(webgpu.classification).toBe("unsupported");
    expect(webgpu.reason).toBe("storage");

    const wasm = classifyDevice({
      ...base,
      hasWebGpu: false,
      hasAdapter: false,
      freeStorageMB: WASM_FALLBACK_MODEL.approxDownloadMB + 99,
    });
    expect(wasm.classification).toBe("unsupported");
    expect(wasm.reason).toBe("storage");

    const wasmEnough = classifyDevice({
      ...base,
      hasWebGpu: false,
      hasAdapter: false,
      freeStorageMB: WASM_FALLBACK_MODEL.approxDownloadMB + 100,
    });
    expect(wasmEnough.classification).toBe("limited");
    expect(wasmEnough.reason).toBe("wasm");

    // Firefox/Zen on Linux reported a 781 MiB quota estimate with
    // tens of GB free; the fallback must still be offered there.
    const firefoxQuota = classifyDevice({
      ...base,
      hasWebGpu: false,
      hasAdapter: false,
      freeStorageMB: 781,
    });
    expect(firefoxQuota.classification).toBe("limited");
    expect(firefoxQuota.reason).toBe("wasm");
  });

  it("limited on low memory and iOS, with the small tier", () => {
    expect(classifyDevice({ ...base, deviceMemoryGB: 4 }).model?.tier).toBe(
      "S",
    );
    expect(classifyDevice({ ...base, isIOS: true }).classification).toBe(
      "limited",
    );
  });

  it("good devices get the balanced tier, roomy ones the larger", () => {
    expect(classifyDevice(base).model?.tier).toBe("M");
    expect(classifyDevice({ ...base, deviceMemoryGB: 8 }).model?.tier).toBe(
      "L",
    );
    expect(classifyDevice(base).model?.runtime).toBe("webgpu");
  });
});
