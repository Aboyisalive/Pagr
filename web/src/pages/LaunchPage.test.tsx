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
  it("shows device result and the two first choices, decide later", async () => {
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
    expect(
      screen.getByText(/Sign in, or paste an API key/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /Bring your own AI/ }),
    ).toHaveAttribute("href", "/app/connect#byo");
    // Provider choices live on Connect, not on the launch screen.
    expect(
      screen.queryByRole("button", { name: "Continue with ChatGPT" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Decide later" }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/local model/i)).not.toBeInTheDocument();
  });

  it("disables on-device setup when the device is unsupported", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "unsupported",
      reason: "storage",
    });
    renderLaunch();
    expect(
      await screen.findByText(
        "On-device setup isn't available here right now. Bring your own AI instead.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Set up on this device/ }),
    ).toBeDisabled();
  });
  it("enables setup in a browser without WebGPU via the processor fallback", async () => {
    vi.mocked(probeDevice).mockResolvedValue({
      classification: "limited",
      reason: "wasm",
    });
    renderLaunch();
    expect(
      await screen.findByText(
        "This browser can run it on the processor, including Firefox. Answers will be slower and simpler.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Set up \(may be slow\)/ }),
    ).toBeEnabled();
  });
});
