// SPDX-License-Identifier: AGPL-3.0-only
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { InstallPrompt } from "./InstallPrompt";

const DISMISSED_KEY = "pagr.installPrompt.dismissed";
const ORIGINAL_UA = navigator.userAgent;

function stubStandaloneMedia(matches: boolean) {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query.includes("display-mode: standalone") ? matches : false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(() => false),
    })),
  );
}

function stubUserAgent(ua: string) {
  Object.defineProperty(window.navigator, "userAgent", {
    value: ua,
    configurable: true,
  });
}

function fireBeforeInstallPrompt() {
  const prompt = vi.fn(async () => undefined);
  const userChoice = Promise.resolve({ outcome: "accepted" as const });
  const event = new Event("beforeinstallprompt");
  const preventDefault = vi.fn();
  Object.defineProperties(event, {
    prompt: { value: prompt },
    userChoice: { value: userChoice },
    preventDefault: { value: preventDefault },
  });
  fireEvent(window, event);
  return { prompt, preventDefault };
}

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  stubUserAgent(ORIGINAL_UA);
  Object.defineProperty(window.navigator, "standalone", {
    value: undefined,
    configurable: true,
  });
});

describe("InstallPrompt", () => {
  it("shows on beforeinstallprompt, prevents the default infobar, and Install calls prompt()", async () => {
    stubStandaloneMedia(false);
    const actor = userEvent.setup();
    render(<InstallPrompt />);
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();

    const { prompt, preventDefault } = fireBeforeInstallPrompt();
    expect(preventDefault).toHaveBeenCalledTimes(1);
    expect(
      screen.getByRole("region", { name: "Install PaGR" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Add PaGR to your home screen/),
    ).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: "Install" }));
    expect(prompt).toHaveBeenCalledTimes(1);
    // The native prompt consumes the event; the card clears.
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull(),
    );
  });

  it("persists dismissal so it does not nag on the next visit", async () => {
    stubStandaloneMedia(false);
    const actor = userEvent.setup();
    const first = render(<InstallPrompt />);
    fireBeforeInstallPrompt();
    await actor.click(
      screen.getByRole("button", { name: "Dismiss install prompt" }),
    );
    expect(localStorage.getItem(DISMISSED_KEY)).toBe("1");
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();
    first.unmount();

    render(<InstallPrompt />);
    fireBeforeInstallPrompt();
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();
  });

  it("hides after the appinstalled event", async () => {
    stubStandaloneMedia(false);
    render(<InstallPrompt />);
    fireBeforeInstallPrompt();
    expect(
      screen.getByRole("region", { name: "Install PaGR" }),
    ).toBeInTheDocument();
    fireEvent(window, new Event("appinstalled"));
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();
  });

  it("shows the Share hint on iOS Safari, with no Install button", () => {
    stubStandaloneMedia(false);
    stubUserAgent(
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) " +
        "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 " +
        "Mobile/15E148 Safari/604.1",
    );
    render(<InstallPrompt />);
    expect(
      screen.getByRole("region", { name: "Install PaGR" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Tap Share, then Add to Home Screen/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Install" })).toBeNull();
    expect(
      screen.getByRole("button", { name: "Dismiss install prompt" }),
    ).toBeInTheDocument();
  });

  it("never shows when already standalone (display-mode media query)", () => {
    stubStandaloneMedia(true);
    stubUserAgent(
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) " +
        "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 " +
        "Mobile/15E148 Safari/604.1",
    );
    render(<InstallPrompt />);
    fireBeforeInstallPrompt();
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();
  });

  it("never shows when already standalone (navigator.standalone, iOS)", () => {
    stubStandaloneMedia(false);
    Object.defineProperty(window.navigator, "standalone", {
      value: true,
      configurable: true,
    });
    stubUserAgent(
      "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) " +
        "AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 " +
        "Mobile/15E148 Safari/604.1",
    );
    render(<InstallPrompt />);
    expect(screen.queryByRole("region", { name: "Install PaGR" })).toBeNull();
  });
});
