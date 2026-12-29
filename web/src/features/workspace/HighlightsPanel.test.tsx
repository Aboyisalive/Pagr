// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { HighlightsPanel } from "./HighlightsPanel";

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function highlight(overrides: Record<string, unknown>) {
  return {
    id: "hl-1",
    source_id: "s1",
    source_title: "Biology notes",
    color: "amber",
    anchor: { quote: "Cells divide", prefix: "", suffix: "", page: 3 },
    note: null,
    shared: false,
    created_at: "2026-12-29T00:00:00Z",
    updated_at: "2026-12-29T00:00:00Z",
    ...overrides,
  };
}

function renderPanel(
  items: Record<string, unknown>[],
  onOpenHighlight = vi.fn(),
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (request: Request) => {
      const url = new URL(request.url);
      if (url.pathname.includes("/notebooks/") && url.pathname.endsWith("/highlights")) {
        return json({ items });
      }
      return json({ items: [] });
    }),
  );
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const view = render(
    <QueryClientProvider client={queryClient}>
      <HighlightsPanel notebookId="nb-1" onOpenHighlight={onOpenHighlight} />
    </QueryClientProvider>,
  );
  return { ...view, onOpenHighlight };
}

afterEach(() => vi.unstubAllGlobals());

describe("highlights panel (Phase 9)", () => {
  it("lists newest first and reports clicks", async () => {
    const older = highlight({
      id: "hl-old",
      created_at: "2026-12-28T00:00:00Z",
      anchor: { quote: "Older passage about entropy", prefix: "", suffix: "", page: 9 },
    });
    const newer = highlight({
      id: "hl-new",
      color: "violet",
      note: "Exam favourite",
      created_at: "2026-12-29T12:00:00Z",
      anchor: { quote: "Newer passage about cells", prefix: "", suffix: "", page: 3 },
    });
    // Server order is oldest-first here; the panel must sort.
    const { container, onOpenHighlight } = renderPanel([older, newer]);

    const newerButton = await screen.findByRole("button", {
      name: /newer passage about cells/i,
    });
    const olderButton = screen.getByRole("button", {
      name: /older passage about entropy/i,
    });
    const text = container.textContent ?? "";
    expect(text.indexOf("Newer passage")).toBeLessThan(
      text.indexOf("Older passage"),
    );
    expect(newerButton).toHaveTextContent("Biology notes");
    expect(newerButton).toHaveTextContent("p. 3");
    expect(newerButton).toHaveTextContent("Exam favourite");
    expect(olderButton).toBeInTheDocument();

    fireEvent.click(newerButton);
    expect(onOpenHighlight).toHaveBeenCalledWith(
      expect.objectContaining({ id: "hl-new" }),
    );
  });

  it("shows how to highlight when the notebook has none yet", async () => {
    renderPanel([]);
    expect(await screen.findByText("No highlights yet")).toBeInTheDocument();
    expect(screen.getByText(/choose Highlight/i)).toBeInTheDocument();
  });
});
