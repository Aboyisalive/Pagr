// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { SourcesPanel } from "./SourcesPanel";

// Shrink the page size so the test renders 3 rows, not 200; the
// notebooks-home test covers the real 200-item page.
vi.mock("@/lib/api/client", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("@/lib/api/client")>();
  return { ...actual, DEFAULT_LIST_LIMIT: 2 };
});

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("sources panel pagination (Phase 12)", () => {
  it("pages with limit/offset and a Load more button", async () => {
    const all = Array.from({ length: 3 }, (_, i) => ({
      id: `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`,
      notebook_id: "nb-1",
      type: "text",
      title: `Source ${i + 1}`,
      original_ref: null,
      status: "ready",
      error: null,
      summary: null,
      key_topics: [],
      enabled: true,
      page_count: 1,
      char_count: 10,
      embedding_model: null,
      created_at: "2026-12-27T00:00:00Z",
      updated_at: "2026-12-27T00:00:00Z",
    }));
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        urls.push(request.url);
        const url = new URL(request.url);
        const limit = Number(url.searchParams.get("limit") ?? "200");
        const offset = Number(url.searchParams.get("offset") ?? "0");
        return json({ items: all.slice(offset, offset + limit) });
      }),
    );
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <SourcesPanel notebookId="nb-1" />
      </QueryClientProvider>,
    );

    expect(await screen.findByText("Source 1")).toBeInTheDocument();
    expect(screen.getByText("Source 2")).toBeInTheDocument();
    expect(screen.queryByText("Source 3")).not.toBeInTheDocument();
    expect(urls[0]).toContain("limit=2");
    expect(urls[0]).toContain("offset=0");

    const actor = userEvent.setup();
    await actor.click(
      screen.getByRole("button", { name: "Load more sources" }),
    );
    expect(await screen.findByText("Source 3")).toBeInTheDocument();
    expect(
      urls.some((u) => u.includes("limit=2") && u.includes("offset=2")),
    ).toBe(true);
    expect(
      screen.queryByRole("button", { name: "Load more sources" }),
    ).not.toBeInTheDocument();
  });
});
