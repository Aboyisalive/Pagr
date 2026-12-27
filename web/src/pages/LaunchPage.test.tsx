// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { LaunchPage } from "./LaunchPage";

afterEach(() => vi.unstubAllGlobals());

describe("launch choice (F8)", () => {
  it("offers both paths with the exact on-device copy and decide later", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        new Response(JSON.stringify({ items: [] }), {
          status: 200,
          headers: { "content-type": "application/json" },
        }),
      ),
    );
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/app/start"]}>
          <LaunchPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(
      await screen.findByRole("heading", { name: /How do you want PaGR to/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Runs on your phone or computer. No AI account needed. No cost. Answers are simpler.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Set up on this device/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /See your options/ }),
    ).toHaveAttribute("href", "/app/connect");
    expect(
      screen.getByRole("button", { name: "Decide later" }),
    ).toBeInTheDocument();
  });
});
