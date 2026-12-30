// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { WASM_FALLBACK_MODEL } from "@/config/ondevice-models";
import { useUiStore } from "@/store/ui";

import { probeDevice } from "./deviceCheck";
import {
  deleteModelCached,
  hasModelCached,
  loadEngine,
  streamOnDevice,
} from "./engine";
import { OnDevicePanel } from "./OnDevicePanel";

vi.mock("./deviceCheck", () => ({ probeDevice: vi.fn() }));
vi.mock("./engine", () => ({
  cancelEngineLoad: vi.fn(),
  deleteModelCached: vi.fn(async () => undefined),
  hasModelCached: vi.fn(async () => false),
  loadEngine: vi.fn(async () => undefined),
  streamOnDevice: vi.fn(async () => "Hello."),
}));

afterEach(() => {
  vi.clearAllMocks();
  useUiStore.setState({
    modelPath: undefined,
    onDeviceModelId: undefined,
    onDeviceDownloaded: false,
  });
});

describe("on-device panel without WebGPU (Firefox)", () => {
  it("offers the processor fallback, one model, size up front", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "limited",
      reason: "wasm",
      model: WASM_FALLBACK_MODEL,
    });
    render(<OnDevicePanel />);

    expect(
      await screen.findByText(
        /including Firefox: the model runs on the processor/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText(/slower and simpler/)).toBeInTheDocument();
    // Size is up front in the status copy, the model card and the button.
    expect(screen.getAllByText(/388 MB/).length).toBeGreaterThanOrEqual(2);
    // Only the fallback choice: no WebGPU tiers that cannot run here.
    expect(
      screen.getByRole("button", { name: /Processor mode/ }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Balanced/)).not.toBeInTheDocument();
    expect(screen.queryByText(/Larger/)).not.toBeInTheDocument();
    expect(
      screen.queryByText(/Chrome, Edge or Safari/),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/local model/i)).not.toBeInTheDocument();

    const actor = userEvent.setup();
    await actor.click(
      screen.getByRole("button", { name: /Download \(about 388 MB\)/ }),
    );
    expect(loadEngine).toHaveBeenCalledWith(
      WASM_FALLBACK_MODEL.id,
      expect.any(Function),
    );
    expect(streamOnDevice).toHaveBeenCalledWith(
      WASM_FALLBACK_MODEL.id,
      expect.anything(),
      expect.anything(),
    );
    expect(await screen.findByText(/Ready on this device/)).toBeInTheDocument();
    expect(useUiStore.getState().onDeviceModelId).toBe(WASM_FALLBACK_MODEL.id);
    expect(useUiStore.getState().onDeviceDownloaded).toBe(true);

    await actor.click(
      screen.getByRole("button", { name: /Remove downloaded model/ }),
    );
    expect(deleteModelCached).toHaveBeenCalledWith(WASM_FALLBACK_MODEL.id);
    expect(hasModelCached).toHaveBeenCalledWith(WASM_FALLBACK_MODEL.id);
  });

  it("storage-low is unsupported without browser-switch advice", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "unsupported",
      reason: "storage",
    });
    render(<OnDevicePanel />);
    expect(
      await screen.findByText("Not enough free storage for the download."),
    ).toBeInTheDocument();
    expect(screen.getByText(/Free up some storage/)).toBeInTheDocument();
    expect(
      screen.queryByText(/Chrome, Edge or Safari/),
    ).not.toBeInTheDocument();
  });
});
