// SPDX-License-Identifier: AGPL-3.0-only
import type { ProviderConnection } from "@/lib/api/connections";
import { useUiStore, type ModelPath } from "@/store/ui";

import type { BrowserEngine } from "./generate";

export interface ModelPaths {
  /** Chosen path that is actually usable right now, if any. */
  active?: ModelPath;
  /** Every usable path, for the picker. */
  available: ModelPath[];
  /** Browser engine when the active path runs in the browser. */
  browserEngine?: BrowserEngine;
  /** Label for the active model (composer meta line). */
  activeModelLabel?: string;
}

/**
 * Resolve which way PaGR thinks: the user's chosen path when usable,
 * else a connected provider, else on-device, else a local endpoint
 * (AI integration plan 2.1: most recent provider by default, changeable
 * in the picker; never a silent switch mid-request).
 */
export function useModelPaths(
  usable?: { connection: ProviderConnection; model: string },
  notebookId?: string,
): ModelPaths {
  const modelPath = useUiStore((s) =>
    notebookId
      ? (s.notebookModels[notebookId]?.path ?? s.modelPath)
      : s.modelPath,
  );
  const onDeviceModelId = useUiStore((s) => s.onDeviceModelId);
  const onDeviceDownloaded = useUiStore((s) => s.onDeviceDownloaded);
  const localEndpoint = useUiStore((s) => s.localEndpoint);

  const available: ModelPath[] = [];
  if (usable) available.push("connection");
  if (onDeviceDownloaded && onDeviceModelId) available.push("on-device");
  if (localEndpoint) available.push("local-endpoint");

  const active =
    modelPath && available.includes(modelPath) ? modelPath : available[0];

  const browserEngine: BrowserEngine | undefined =
    active === "on-device" && onDeviceModelId
      ? { kind: "on-device", modelId: onDeviceModelId }
      : active === "local-endpoint" && localEndpoint
        ? { kind: "local-endpoint", config: localEndpoint }
        : undefined;

  const activeModelLabel =
    active === "connection"
      ? usable?.model
      : active === "on-device"
        ? "This device"
        : localEndpoint?.model;

  return { active, available, browserEngine, activeModelLabel };
}
