// SPDX-License-Identifier: AGPL-3.0-only
import { create } from "zustand";
import { persist } from "zustand/middleware";

/** Stored preference; "system" follows the device/OS live. */
export type Theme = "dark" | "light" | "system";
export type ResolvedTheme = "dark" | "light";

/**
 * Which way PaGR thinks (plan F8/F9): a connected provider account,
 * the model on this device, or a local endpoint the browser calls
 * directly. Both/all can be configured; this is the chosen default.
 */
export type ModelPath = "connection" | "on-device" | "local-endpoint";

export interface LocalEndpointConfig {
  /** OpenAI-compatible base URL, e.g. http://localhost:11434/v1 */
  baseUrl: string;
  model: string;
  /** Optional; stored only in this browser, never sent to PaGR. */
  apiKey?: string;
}

export interface NotebookModelChoice {
  connectionId?: string;
  model?: string;
  path: ModelPath;
}

interface UiState {
  /** Per-notebook model choice (Phase 11 picker), remembered on this device. */
  notebookModels: Record<string, NotebookModelChoice>;
  setNotebookModel: (notebookId: string, choice: NotebookModelChoice) => void;
  /** Provider kinds whose one-time consent card was accepted (Phase 11). */
  consentKinds: string[];
  acceptConsent: (kind: string) => void;
  theme: Theme;
  /** Model picked on this device (see lib/api/connections). */
  selectedConnectionId?: string;
  selectedModel?: string;
  setSelectedModel: (connectionId: string, model: string) => void;
  clearSelectedModel: () => void;
  setTheme: (theme: Theme) => void;
  toggleTheme: () => void;
  /** Launch choice has been shown at least once (first launch). */
  launchSeen: boolean;
  setLaunchSeen: () => void;
  /** Chosen default path; undefined means "most recent connection". */
  modelPath?: ModelPath;
  setModelPath: (path: ModelPath) => void;
  /** On-device model chosen + downloaded on this device (F9). */
  onDeviceModelId?: string;
  onDeviceDownloaded: boolean;
  setOnDevice: (modelId: string, downloaded: boolean) => void;
  clearOnDevice: () => void;
  /** Advanced local endpoint, browser-side only (F8). */
  localEndpoint?: LocalEndpointConfig;
  setLocalEndpoint: (config: LocalEndpointConfig | undefined) => void;
}

const systemDarkQuery = "(prefers-color-scheme: dark)";

export function resolvedTheme(theme: Theme): ResolvedTheme {
  if (theme !== "system") return theme;
  try {
    return window.matchMedia(systemDarkQuery).matches ? "dark" : "light";
  } catch {
    return "dark";
  }
}

let preference: Theme = "dark";
let listening = false;

function onSystemThemeChange(): void {
  // Live OS switch while "Follow device" is chosen (2026-12-31).
  if (preference === "system") applyTheme("system");
}

export function applyTheme(theme: Theme): void {
  preference = theme;
  document.documentElement.dataset.theme = resolvedTheme(theme);
  document.documentElement.dataset.themePreference = theme;
  try {
    const query = window.matchMedia(systemDarkQuery);
    if (theme === "system" && !listening) {
      query.addEventListener("change", onSystemThemeChange);
      listening = true;
    } else if (theme !== "system" && listening) {
      query.removeEventListener("change", onSystemThemeChange);
      listening = false;
    }
  } catch {
    /* no matchMedia (tests/old browser): resolved value already set */
  }
}

/* UI state only (server state lives in TanStack Query). Dark by default. */
export const useUiStore = create<UiState>()(
  persist(
    (set, get) => ({
      theme: "dark",
      notebookModels: {},
      setNotebookModel: (notebookId, choice) =>
        set((s) => ({
          notebookModels: { ...s.notebookModels, [notebookId]: choice },
        })),
      consentKinds: [],
      acceptConsent: (kind) =>
        set((s) => ({
          consentKinds: s.consentKinds.includes(kind)
            ? s.consentKinds
            : [...s.consentKinds, kind],
        })),
      launchSeen: false,
      onDeviceDownloaded: false,
      setSelectedModel: (connectionId, model) =>
        set({ selectedConnectionId: connectionId, selectedModel: model }),
      clearSelectedModel: () =>
        set({ selectedConnectionId: undefined, selectedModel: undefined }),
      setTheme: (theme) => {
        applyTheme(theme);
        set({ theme });
      },
      toggleTheme: () => {
        // Cycle Dark -> Light -> Follow device -> Dark.
        const current = get().theme;
        const next: Theme =
          current === "dark"
            ? "light"
            : current === "light"
              ? "system"
              : "dark";
        applyTheme(next);
        set({ theme: next });
      },
      setLaunchSeen: () => set({ launchSeen: true }),
      setModelPath: (path) => set({ modelPath: path }),
      setOnDevice: (modelId, downloaded) =>
        set({ onDeviceModelId: modelId, onDeviceDownloaded: downloaded }),
      clearOnDevice: () =>
        set({ onDeviceModelId: undefined, onDeviceDownloaded: false }),
      setLocalEndpoint: (config) => set({ localEndpoint: config }),
    }),
    {
      name: "pagr-ui",
      onRehydrateStorage: () => (state) => {
        applyTheme(state?.theme ?? "dark");
      },
    },
  ),
);

/** "Decide later" on the launch choice: dismissed for this session. */
const LAUNCH_DISMISSED_KEY = "pagr-launch-dismissed";

export function launchDismissed(): boolean {
  try {
    return sessionStorage.getItem(LAUNCH_DISMISSED_KEY) === "1";
  } catch {
    return false;
  }
}

export function dismissLaunch(): void {
  try {
    sessionStorage.setItem(LAUNCH_DISMISSED_KEY, "1");
  } catch {
    /* private mode: the choice may reappear, which is safe */
  }
}
