// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { WorkspacePage } from "./WorkspacePage";

const user = {
  id: "00000000-0000-4000-8000-000000000001",
  email: "ada@example.com",
  display_name: "Ada",
  ui_language: "en",
  auto_summarize: false,
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

const notebook = {
  id: "00000000-0000-4000-8000-000000000002",
  owner_id: user.id,
  title: "Biology, week 6",
  instructions: "",
  output_language: "en",
  access_mode: "invite_only",
  role: "owner",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[`/app/notebooks/${notebook.id}`]}>
        <Routes>
          <Route
            path="/app/notebooks/:id"
            element={<WorkspacePage user={user} />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("workspace top bar", () => {
  it("uses the clean floating header, not the old pill bar", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const { pathname } = new URL(request.url);
        if (pathname === `/api/v1/notebooks/${notebook.id}`) {
          return json(notebook);
        }
        if (pathname === "/api/v1/config") {
          return json({
            chatgpt_sign_in: "coming_soon",
            openrouter_sign_in: true,
            meta: "preview",
            on_device: true,
            advanced_endpoints: true,
            voice_capture: false,
            camera_capture: false,
            study_generation: false,
          });
        }
        return json({ items: [] });
      }),
    );
    const actor = userEvent.setup();
    renderPage();

    // Notebook title + back link in the floating header.
    expect(
      await screen.findByRole("heading", { name: "Biology, week 6" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Back to notebooks" }),
    ).toHaveAttribute("href", "/app");
    // Same settings/account affordances as notebooks home.
    expect(
      screen.getByRole("button", { name: "Settings" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Account" })).toBeInTheDocument();
    // The old AppShell pill bar is gone: no visible Connect link or
    // sign-out button (both live in the header menus now).
    const header = document.querySelector("header");
    expect(header).not.toBeNull();
    expect(
      within(header as HTMLElement).queryByRole("link", {
        name: "Connect a model",
      }),
    ).not.toBeInTheDocument();
    expect(
      within(header as HTMLElement).queryByRole("button", {
        name: "Sign out",
      }),
    ).not.toBeInTheDocument();

    // Mobile Sources/Chat/Studio segmented control still switches.
    const views = screen.getByRole("tablist", { name: "Notebook views" });
    const tabs = Array.from(views.querySelectorAll('[role="tab"]'));
    expect(tabs.map((tab) => tab.textContent)).toEqual([
      "Sources",
      "Chat",
      "Studio",
    ]);
    expect(tabs[1]).toHaveAttribute("aria-selected", "true");
    await actor.click(tabs[0] as HTMLElement);
    expect(tabs[0]).toHaveAttribute("aria-selected", "true");
    await actor.click(tabs[2] as HTMLElement);
    expect(tabs[2]).toHaveAttribute("aria-selected", "true");
  });
});
