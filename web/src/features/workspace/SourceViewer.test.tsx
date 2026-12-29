// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { createHighlight } from "@/lib/api/highlights";
import type { Source } from "@/lib/api/sources";
import { SourceViewer } from "./SourceViewer";

const source: Source = {
  id: "00000000-0000-4000-8000-000000000001",
  notebook_id: "nb-1",
  type: "text",
  title: "Biology notes",
  status: "ready",
  enabled: true,
  page_count: 2,
  char_count: 120,
  key_topics: [],
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { "content-type": "application/json" },
  });
}

function renderViewer(citationQuote?: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <SourceViewer
        source={source}
        citation={
          citationQuote
            ? {
                n: 1,
                chunk_id: "c1",
                source_id: source.id,
                source_title: source.title,
                page: 1,
                quote: citationQuote,
              }
            : undefined
        }
        onClose={() => {}}
        onAsk={() => {}}
        onSaveToNote={async () => {}}
      />
    </QueryClientProvider>,
  );
}

describe("source viewer (F6)", () => {
  beforeEach(() => {
    const highlights: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const url = new URL(request.url);
        if (url.pathname.endsWith("/highlights")) {
          if (request.method === "GET") return json({ items: highlights });
          const body = (await request.json()) as Record<string, unknown>;
          const hl = {
            id: "hl-1",
            source_id: source.id,
            user_id: "user-1",
            note: null,
            created_at: "2026-12-29T00:00:00Z",
            updated_at: "2026-12-29T00:00:00Z",
            ...body,
          };
          highlights.push(hl);
          return new Response(JSON.stringify(hl), {
            status: 201,
            headers: { "content-type": "application/json" },
          });
        }
        if (url.pathname.endsWith("/file")) {
          return new Response(null, { status: 409 });
        }
        return json({
          source_id: source.id,
          page_count: 2,
          pages: [
            {
              page: 1,
              text: "Spaced   revision\nworks better than cramming. Cells divide.",
            },
            { page: 2, text: "Entropy measures disorder." },
          ],
        });
      }),
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("marks the cited passage despite spacing differences", async () => {
    renderViewer("Spaced revision works better");
    const mark = await screen.findByText(/Spaced\s+revision/);
    expect(mark.tagName).toBe("MARK");
    expect(
      await screen.findByText(/Passage marked/),
    ).toBeInTheDocument();
  });

  it("says when the passage could not be marked (5.4 step 4)", async () => {
    renderViewer("quantum tunnelling in enzymes everywhere");
    expect(
      await screen.findByText(/could not be marked/),
    ).toBeInTheDocument();
  });

  it("highlights survive a reload (remount)", async () => {
    await createHighlight(source.id, {
      quote: "Cells divide",
      prefix: "cramming. ",
      suffix: ".",
      page: 1,
    });
    const first = renderViewer();
    expect(
      (await screen.findAllByText("Cells divide")).some(
        (el) => el.tagName === "MARK",
      ),
    ).toBe(true);
    expect(screen.getByText("Your highlights")).toBeInTheDocument();
    first.unmount();

    renderViewer();
    expect(
      (await screen.findAllByText("Cells divide")).some(
        (el) => el.tagName === "MARK",
      ),
    ).toBe(true);
  });
});
