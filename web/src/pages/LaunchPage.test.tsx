// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { probeDevice } from "@/features/ondevice/deviceCheck";
import { LaunchPage } from "./LaunchPage";

vi.mock("@/features/ondevice/deviceCheck", () => ({
  probeDevice: vi.fn(),
}));

afterEach(() => vi.unstubAllGlobals());

function renderLaunch() {
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async (request: Request) =>
        new Response(
          JSON.stringify(
            request.url.endsWith("/api/v1/config")
              ? { chatgpt_sign_in: "coming_soon" }
              : { items: [] },
          ),
          { status: 200, headers: { "content-type": "application/json" } },
        ),
    ),
  );
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/app/start"]}>
        <LaunchPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("launch choice (Phase 11)", () => {
  it("shows device result, three BYO buttons, badges, more options, decide later", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "good",
      reason: "ok",
    });
    renderLaunch();
    expect(
      await screen.findByRole("heading", { name: /How do you want PaGR to/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Runs on your phone or computer. No account, no cost, works offline after setup. Answers are simpler.",
      ),
    ).toBeInTheDocument();
    expect(
      await screen.findByText("Good news: this device should handle it well."),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Set up on this device/ }),
    ).toBeEnabled();
    const chatgpt = screen.getByRole("button", {
      name: "Continue with ChatGPT",
    });
    expect(chatgpt).toBeDisabled();
    expect(screen.getByText("Coming soon")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Sign in with OpenRouter" }),
    ).toHaveAttribute("href", "/api/v1/connections/openrouter/start");
    expect(
      screen.getByRole("link", { name: "Use Meta (Muse Spark)" }),
    ).toHaveAttribute("href", "/app/connect#meta");
    expect(screen.getByText("Preview")).toBeInTheDocument();
    expect(screen.getAllByText("More options").length).toBeGreaterThan(0);
    expect(
      screen.getByRole("button", { name: "Decide later" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/local model/i)).not.toBeInTheDocument();
  });

  it("disables on-device setup when the device is unsupported", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "unsupported",
      reason: "no-webgpu",
    });
    renderLaunch();
    expect(
      await screen.findByText(
        "This device can't run it. Bring your own AI instead.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Set up on this device/ }),
    ).toBeDisabled();
  });
});
