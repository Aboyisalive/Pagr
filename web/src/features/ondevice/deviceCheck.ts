// SPDX-License-Identifier: AGPL-3.0-only
import {
  ONDEVICE_MODELS,
  WASM_FALLBACK_MODEL,
  type OnDeviceModel,
} from "@/config/ondevice-models";

/**
 * Device check (AI integration plan 5.1.2). Ordinary users never see
 * the technical terms; the classification drives plain copy:
 * good / limited (may be slow) / unsupported.
 */
export type DeviceClass = "good" | "limited" | "unsupported";

export interface DeviceCapabilities {
  hasWebGpu: boolean;
  hasAdapter: boolean;
  /** navigator.deviceMemory in GB, when the browser reports it. */
  deviceMemoryGB?: number;
  /** Free storage estimate in MB, when available. */
  freeStorageMB?: number;
  isIOS: boolean;
}

export interface DeviceVerdict {
  classification: DeviceClass;
  /** Recommended tier; undefined when unsupported. */
  model?: OnDeviceModel;
  reason: "ok" | "wasm" | "storage" | "memory" | "ios" | "unknown";
}

const STORAGE_HEADROOM_MB = 500;
// The fallback gets a smaller headroom on purpose: Firefox's
// storage estimate can report a quota around 780 MB even with tens
// of GB free on disk (measured in Zen/Firefox 162 on Linux), and
// the fallback download plus runtime is about 420 MB. Requiring
// 500 MB on top would block exactly the browsers this path exists
// for, while 100 MB still leaves room for the runtime and cache
// padding.
const WASM_STORAGE_HEADROOM_MB = 100;

export function classifyDevice(caps: DeviceCapabilities): DeviceVerdict {
  const [small, medium, large] = ONDEVICE_MODELS as [
    OnDeviceModel,
    OnDeviceModel,
    OnDeviceModel,
  ];
  // No WebGPU (Firefox on Linux today: WebGPU is Windows and Apple
  // Silicon Mac only there) no longer means unsupported. WebLLM is
  // WebGPU-only, so those browsers get the WASM/CPU fallback model:
  // limited, slower, simpler — but it runs. Storage is still a hard
  // floor either way.
  if (!caps.hasWebGpu || !caps.hasAdapter) {
    if (
      caps.freeStorageMB !== undefined &&
      caps.freeStorageMB <
        WASM_FALLBACK_MODEL.approxDownloadMB + WASM_STORAGE_HEADROOM_MB
    ) {
      return { classification: "unsupported", reason: "storage" };
    }
    return {
      classification: "limited",
      model: WASM_FALLBACK_MODEL,
      reason: "wasm",
    };
  }
  if (
    caps.freeStorageMB !== undefined &&
    caps.freeStorageMB < small.approxDownloadMB + STORAGE_HEADROOM_MB
  ) {
    return { classification: "unsupported", reason: "storage" };
  }
  if (caps.isIOS) {
    // Per-tab memory limits can kill larger models on iOS.
    return { classification: "limited", model: small, reason: "ios" };
  }
  if (caps.deviceMemoryGB !== undefined && caps.deviceMemoryGB <= 4) {
    return { classification: "limited", model: small, reason: "memory" };
  }
  if (caps.deviceMemoryGB !== undefined && caps.deviceMemoryGB >= 8) {
    return { classification: "good", model: large, reason: "ok" };
  }
  return { classification: "good", model: medium, reason: "ok" };
}

interface GpuNavigator {
  gpu?: { requestAdapter: () => Promise<unknown> };
  deviceMemory?: number;
}

export async function probeDevice(): Promise<DeviceVerdict> {
  const nav = navigator as Navigator & GpuNavigator;
  const hasWebGpu = Boolean(nav.gpu);
  let hasAdapter = false;
  if (nav.gpu) {
    try {
      hasAdapter = Boolean(await nav.gpu.requestAdapter());
    } catch {
      hasAdapter = false;
    }
  }
  let freeStorageMB: number | undefined;
  try {
    const estimate = await navigator.storage?.estimate();
    if (estimate?.quota !== undefined) {
      freeStorageMB = Math.max(
        0,
        Math.round(((estimate.quota - (estimate.usage ?? 0)) / 1024 / 1024)),
      );
    }
  } catch {
    freeStorageMB = undefined;
  }
  const ua = navigator.userAgent;
  const isIOS =
    /iPhone|iPad|iPod/.test(ua) ||
    (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  return classifyDevice({
    hasWebGpu,
    hasAdapter,
    deviceMemoryGB: nav.deviceMemory,
    freeStorageMB,
    isIOS,
  });
}
