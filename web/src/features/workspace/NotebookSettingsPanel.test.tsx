// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { NotebookSettingsPanel } from "./NotebookSettingsPanel";

afterEach(() => vi.unstubAllGlobals());

const notebook = {
  id: "00000000-0000-4000-8000-0000000000nb".replace("nb", "01"),
  owner_id: "00000000-0000-4000-8000-0000000000aa",
  title: "Bio",
  instructions: "",
  output_language: "en",
  access_mode: "invite_only",
  role: "owner",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
} as never;

describe("notebook settings (Phase 11)", () => {
  it("saves instructions and output language", async () => {
    const bodies: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        bodies.push(await request.text());
        return new Response(JSON.stringify(notebook), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }),
    );
    const actor = userEvent.setup();
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <NotebookSettingsPanel notebook={notebook} />
      </QueryClientProvider>,
    );
    const box = screen.getByLabelText("Notebook instructions");
    expect(box).toHaveAttribute("maxLength", "2000");
    await actor.type(box, "Explain like a tutor.");
    await actor.click(
      screen.getByRole("button", { name: /^Output language:/ }),
    );
    await actor.click(screen.getByRole("option", { name: "French" }));
    await actor.click(screen.getByRole("button", { name: "Save settings" }));
    expect(await screen.findByText("Settings saved.")).toBeInTheDocument();
    expect(JSON.parse(bodies[0] ?? "{}")).toMatchObject({
      instructions: "Explain like a tutor.",
      output_language: "fr",
    });
  });
});
