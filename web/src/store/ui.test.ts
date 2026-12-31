// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, describe, expect, it, vi } from "vitest";

import { applyTheme, resolvedTheme, useUiStore } from "./ui";

type Listener = () => void;

function mockSystem(dark: boolean) {
  const listeners = new Set<Listener>();
  const query = {
    matches: dark,
    media: "(prefers-color-scheme: dark)",
    addEventListener: (_: string, fn: Listener) => listeners.add(fn),
    removeEventListener: (_: string, fn: Listener) => listeners.delete(fn),
  };
  vi.stubGlobal(
    "matchMedia",
    vi.fn(() => query),
  );
  return {
    setDark(next: boolean) {
      query.matches = next;
      listeners.forEach((fn) => fn());
    },
    listenerCount: () => listeners.size,
  };
}

afterEach(() => {
  applyTheme("dark");
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("theme preference (2026-12-31)", () => {
  it("resolves Follow device from the OS and reacts live to OS changes", () => {
    const system = mockSystem(true);
    expect(resolvedTheme("system")).toBe("dark");
    applyTheme("system");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(document.documentElement.dataset.themePreference).toBe("system");
    system.setDark(false);
    expect(document.documentElement.dataset.theme).toBe("light");
    // Explicit choice stops following the OS.
    applyTheme("dark");
    expect(system.listenerCount()).toBe(0);
    system.setDark(true);
    expect(document.documentElement.dataset.theme).toBe("dark");
  });

  it("persists system and cycles Dark -> Light -> Follow device", () => {
    mockSystem(false);
    useUiStore.setState({ theme: "dark" });
    useUiStore.getState().toggleTheme();
    expect(useUiStore.getState().theme).toBe("light");
    useUiStore.getState().toggleTheme();
    expect(useUiStore.getState().theme).toBe("system");
    expect(document.documentElement.dataset.theme).toBe("light");
    expect(localStorage.getItem("pagr-ui")).toContain('"theme":"system"');
    useUiStore.getState().toggleTheme();
    expect(useUiStore.getState().theme).toBe("dark");
  });
});
