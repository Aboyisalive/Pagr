// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import { classifyDevice } from "./deviceCheck";

const base = { hasWebGpu: true, hasAdapter: true, isIOS: false };

describe("device check (F9)", () => {
  it("unsupported without WebGPU or an adapter", () => {
    expect(classifyDevice({ ...base, hasWebGpu: false }).classification).toBe(
      "unsupported",
    );
    expect(classifyDevice({ ...base, hasAdapter: false }).reason).toBe(
      "no-adapter",
    );
  });

  it("unsupported when storage cannot hold the smallest download", () => {
    const verdict = classifyDevice({ ...base, freeStorageMB: 400 });
    expect(verdict.classification).toBe("unsupported");
    expect(verdict.reason).toBe("storage");
  });

  it("limited on low memory and iOS, with the small tier", () => {
    expect(classifyDevice({ ...base, deviceMemoryGB: 4 }).model?.tier).toBe("S");
    expect(classifyDevice({ ...base, isIOS: true }).classification).toBe(
      "limited",
    );
  });

  it("good devices get the balanced tier, roomy ones the larger", () => {
    expect(classifyDevice(base).model?.tier).toBe("M");
    expect(classifyDevice({ ...base, deviceMemoryGB: 8 }).model?.tier).toBe("L");
  });
});
