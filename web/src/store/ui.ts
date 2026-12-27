// SPDX-License-Identifier: AGPL-3.0-only
import { create } from "zustand";
import { persist } from "zustand/middleware";

export type Theme = "dark" | "light";

interface UiState {
  theme: Theme;
  /** Model picked on this device (see lib/api/connections). */
  selectedConnectionId?: string;
  selectedModel?: string;
  setSelectedModel: (connectionId: string, model: string) => void;
  clearSelectedModel: () => void;
  setTheme: (theme: Theme) => void;
  toggleTheme: () => void;
}

export function applyTheme(theme: Theme): void {
  document.documentElement.dataset.theme = theme;
}

/* UI state only (server state lives in TanStack Query). Dark by default. */
export const useUiStore = create<UiState>()(
  persist(
    (set, get) => ({
      theme: "dark",
      setSelectedModel: (connectionId, model) =>
        set({ selectedConnectionId: connectionId, selectedModel: model }),
      clearSelectedModel: () =>
        set({ selectedConnectionId: undefined, selectedModel: undefined }),
      setTheme: (theme) => {
        applyTheme(theme);
        set({ theme });
      },
      toggleTheme: () => {
        const next: Theme = get().theme === "dark" ? "light" : "dark";
        applyTheme(next);
        set({ theme: next });
      },
    }),
    {
      name: "pagr-ui",
      onRehydrateStorage: () => (state) => {
        applyTheme(state?.theme ?? "dark");
      },
    },
  ),
);
