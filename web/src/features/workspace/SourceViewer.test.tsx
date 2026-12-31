// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { createHighlight } from "@/lib/api/highlights";
import type { Source } from "@/lib/api/sources";
import type { TextAnchor } from "@/lib/highlight/match";
import { SourceViewer, type ViewerSelection } from "./SourceViewer";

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

const PAGE_1 = "Spaced   revision\nworks better than cramming. Cells divide.";

interface ApiCall {
  method: string;
  path: string;
  body: Record<string, unknown>;
}

interface ApiState {
  highlights: Record<string, unknown>[];
  calls: ApiCall[];
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function seedHighlight(
  overrides: Record<string, unknown> = {},
): Record<string, unknown> {
  return {
    id: "hl-seed",
    source_id: source.id,
    source_title: source.title,
    color: "crimson",
    anchor: {
      quote: "Cells divide",
      prefix: "cramming. ",
      suffix: ".",
      page: 1,
    },
    note: null,
    shared: false,
    created_at: "2026-12-29T00:00:00Z",
    updated_at: "2026-12-29T00:00:00Z",
    ...overrides,
  };
}

/**
 * Fetch stub for the highlights endpoints (source list/create,
 * notebook list, PATCH, DELETE) plus the text content endpoint.
 * Mutations update the in-memory store so refetches see them.
 */
function installFetchStub(initial: Record<string, unknown>[] = []): ApiState {
  const state: ApiState = {
    highlights: initial.map((h) => ({ ...h })),
    calls: [],
  };
  let counter = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (request: Request) => {
      const url = new URL(request.url);
      const path = url.pathname;
      const method = request.method;
      const rawBody =
        method === "GET" || method === "DELETE" ? "" : await request.text();
      const body = rawBody
        ? (JSON.parse(rawBody) as Record<string, unknown>)
        : {};
      state.calls.push({ method, path, body });

      const patchMatch = /\/highlights\/([^/]+)$/.exec(path);
      if (patchMatch && method === "PATCH") {
        const id = decodeURIComponent(patchMatch[1]);
        const index = state.highlights.findIndex((h) => h.id === id);
        if (index === -1) return json({ title: "Not found" }, 404);
        state.highlights[index] = { ...state.highlights[index], ...body };
        return json(state.highlights[index]);
      }
      if (patchMatch && method === "DELETE") {
        const id = decodeURIComponent(patchMatch[1]);
        state.highlights = state.highlights.filter((h) => h.id !== id);
        return json({});
      }
      if (path.includes("/notebooks/") && path.endsWith("/highlights")) {
        return json({ items: state.highlights });
      }
      if (path.endsWith("/highlights")) {
        if (method === "GET") return json({ items: state.highlights });
        counter += 1;
        const hl = {
          id: `hl-created-${counter}`,
          source_id: source.id,
          user_id: "user-1",
          note: null,
          shared: false,
          created_at: "2026-12-29T00:00:00Z",
          updated_at: "2026-12-29T00:00:00Z",
          ...body,
        };
        state.highlights.push(hl);
        return json(hl, 201);
      }
      if (path.endsWith("/file")) {
        return new Response(null, { status: 409 });
      }
      return json({
        source_id: source.id,
        page_count: 2,
        pages: [
          { page: 1, text: PAGE_1 },
          { page: 2, text: "Entropy measures disorder." },
        ],
      });
    }),
  );
  return state;
}

function renderViewer(
  options: {
    citationQuote?: string;
    citationChars?: { start: number; end: number };
    onAsk?: (selection: ViewerSelection) => void;
    onSaveToNote?: (input: { content: string; title: string }) => Promise<void>;
    onClose?: () => void;
    focusHighlight?: { id: string; anchor: TextAnchor };
  } = {},
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <SourceViewer
        source={source}
        citation={
          options.citationQuote
            ? {
                n: 1,
                chunk_id: "c1",
                source_id: source.id,
                source_title: source.title,
                page: 1,
                quote: options.citationQuote,
                char_start: options.citationChars?.start,
                char_end: options.citationChars?.end,
              }
            : undefined
        }
        focusHighlight={options.focusHighlight}
        onClose={options.onClose ?? (() => {})}
        onAsk={options.onAsk ?? (() => {})}
        onSaveToNote={options.onSaveToNote ?? (async () => {})}
      />
    </QueryClientProvider>,
  );
}

/**
 * Simulate a finished text selection (jsdom has no real selection
 * gestures): stub getSelection to report "Cells divide" anchored in
 * the viewer text, then fire mouseup on the text element.
 */
async function showSelectionToolbar() {
  const el = await screen.findByText(/Cells divide/);
  const textNode = el.childNodes[0] ?? el;
  vi.stubGlobal(
    "getSelection",
    () =>
      ({
        toString: () => "Cells divide",
        isCollapsed: false,
        anchorNode: textNode,
        rangeCount: 1,
        removeAllRanges: vi.fn(),
      }) as unknown as Selection,
  );
  fireEvent.mouseUp(el);
  await screen.findByRole("radio", { name: /crimson/i });
  return el;
}

describe("source viewer (F6)", () => {
  let api: ApiState;

  beforeEach(() => {
    window.localStorage.clear();
    api = installFetchStub([]);
  });
  afterEach(() => vi.unstubAllGlobals());

  it("opens at the cited passage without auto-highlighting it", async () => {
    const { container } = renderViewer({
      citationQuote: "Spaced revision works better",
    });
    expect(
      await screen.findByText(/Opened at the cited passage/),
    ).toBeInTheDocument();
    // Scroll anchor exists, but no mark is painted for the citation:
    // only highlights the user made themselves are shown.
    expect(container.querySelector("[data-citation-anchor]")).not.toBeNull();
    expect(container.querySelectorAll("mark")).toHaveLength(0);
  });

  it("does not paint the full cited chunk either", async () => {
    const { container } = renderViewer({
      citationQuote: "Spaced revision works better than cramming. Cells div…",
      citationChars: { start: 0, end: PAGE_1.length },
    });
    await screen.findByText(/Opened at the cited passage/);
    expect(container.querySelector("[data-citation-anchor]")).not.toBeNull();
    expect(container.querySelectorAll("mark")).toHaveLength(0);
    expect(container.textContent).toContain("Cells divide.");
  });

  it("says when the cited passage could not be found", async () => {
    renderViewer({ citationQuote: "quantum tunnelling in enzymes everywhere" });
    expect(await screen.findByText(/could not be found/)).toBeInTheDocument();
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

  it("creates a highlight in the chosen colour and remembers it", async () => {
    renderViewer();
    await showSelectionToolbar();

    const amber = screen.getByRole("radio", { name: /amber/i });
    expect(amber).toHaveAttribute("aria-checked", "false");
    fireEvent.click(amber);
    expect(amber).toHaveAttribute("aria-checked", "true");
    expect(window.localStorage.getItem("pagr.highlightColor")).toBe("amber");

    fireEvent.click(screen.getByRole("button", { name: "Highlight" }));
    await waitFor(() => {
      const post = api.calls.find(
        (c) => c.method === "POST" && c.path.endsWith("/highlights"),
      );
      expect(post?.body.color).toBe("amber");
    });
  });

  it("Ask carries the selection anchor (quote, page, offsets)", async () => {
    const onAsk = vi.fn<(selection: ViewerSelection) => void>();
    renderViewer({ onAsk });
    await showSelectionToolbar();

    fireEvent.click(screen.getByRole("button", { name: "Ask" }));

    expect(onAsk).toHaveBeenCalledTimes(1);
    const selection = onAsk.mock.calls[0][0];
    expect(selection.text).toBe("Cells divide");
    expect(selection.anchor).toMatchObject({
      quote: "Cells divide",
      page: 1,
    });
    const { start, end } = selection.anchor;
    expect(typeof start).toBe("number");
    expect(typeof end).toBe("number");
    expect(PAGE_1.slice(start, end)).toBe("Cells divide");
  });

  it("Save to note keeps the viewer open with a saved notice", async () => {
    const onSaveToNote = vi.fn(async () => {});
    renderViewer({ onSaveToNote });
    await showSelectionToolbar();

    fireEvent.click(screen.getByRole("button", { name: "Save to note" }));

    await waitFor(() => expect(onSaveToNote).toHaveBeenCalled());
    expect(await screen.findByText("Saved to notes")).toBeInTheDocument();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("clicking a mark opens the card: recolour, note, ask, delete", async () => {
    api = installFetchStub([seedHighlight()]);
    const onAsk = vi.fn<(selection: ViewerSelection) => void>();
    const actor = userEvent.setup();
    renderViewer({ onAsk });

    const mark = await screen.findByRole("button", {
      name: /open highlight: cells divide/i,
    });
    expect(mark.tagName).toBe("MARK");
    expect(mark).toHaveAttribute("tabindex", "0");
    expect(mark).toHaveAttribute("data-color", "crimson");

    await actor.click(mark);

    const closeButton = await screen.findByRole("button", {
      name: "Close highlight",
    });
    expect(document.activeElement).toBe(closeButton);

    // Re-colour -> PATCH {color}
    fireEvent.click(screen.getByRole("radio", { name: /amber/i }));
    await waitFor(() => {
      const patch = api.calls.find((c) => c.method === "PATCH");
      expect(patch?.path).toContain("/highlights/hl-seed");
      expect(patch?.body.color).toBe("amber");
    });
    await waitFor(() =>
      expect(screen.getByRole("radio", { name: /amber/i })).toHaveAttribute(
        "aria-checked",
        "true",
      ),
    );

    // Note -> PATCH {note} with saved feedback
    fireEvent.change(screen.getByLabelText(/note on this highlight/i), {
      target: { value: "Key process" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save note" }));
    await waitFor(() => {
      const patch = api.calls.find(
        (c) => c.method === "PATCH" && c.body.note !== undefined,
      );
      expect(patch?.body.note).toBe("Key process");
    });
    expect(await screen.findByText("Note saved")).toBeInTheDocument();

    // Ask from the card carries that highlight's anchor
    fireEvent.click(screen.getByRole("button", { name: "Ask" }));
    expect(onAsk).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "Cells divide",
        anchor: expect.objectContaining({ quote: "Cells divide", page: 1 }),
      }),
    );

    // Delete -> DELETE and the card closes
    fireEvent.click(screen.getByRole("button", { name: "Delete highlight" }));
    await waitFor(() =>
      expect(
        api.calls.some(
          (c) =>
            c.method === "DELETE" && c.path.endsWith("/highlights/hl-seed"),
        ),
      ).toBe(true),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "Close highlight" }),
      ).not.toBeInTheDocument(),
    );
  });

  it("opens the card from the keyboard (Enter on a focused mark)", async () => {
    api = installFetchStub([seedHighlight()]);
    const actor = userEvent.setup();
    renderViewer();

    const mark = await screen.findByRole("button", {
      name: /open highlight: cells divide/i,
    });
    mark.focus();
    await actor.keyboard("{Enter}");

    expect(
      await screen.findByRole("button", { name: "Close highlight" }),
    ).toBeInTheDocument();
  });

  it("opens the focused highlight's card once highlights load", async () => {
    api = installFetchStub([seedHighlight()]);
    renderViewer({
      focusHighlight: {
        id: "hl-seed",
        anchor: {
          quote: "Cells divide",
          prefix: "cramming. ",
          suffix: ".",
          page: 1,
        },
      },
    });

    expect(
      await screen.findByRole("button", { name: "Close highlight" }),
    ).toBeInTheDocument();
    const mark = screen.getByRole("button", {
      name: /open highlight: cells divide/i,
    });
    expect(mark).toHaveAttribute("data-highlight-id", "hl-seed");
  });

  it("Escape closes the card first, then the viewer", async () => {
    api = installFetchStub([seedHighlight()]);
    const onClose = vi.fn();
    const actor = userEvent.setup();
    renderViewer({ onClose });

    await actor.click(
      await screen.findByRole("button", {
        name: /open highlight: cells divide/i,
      }),
    );
    expect(
      await screen.findByRole("button", { name: "Close highlight" }),
    ).toBeInTheDocument();

    await actor.keyboard("{Escape}");
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "Close highlight" }),
      ).not.toBeInTheDocument(),
    );
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    // The card's controls unmounted: focus lands on the viewer's
    // close button, not <body> behind the modal.
    expect(screen.getByRole("button", { name: "Close viewer" })).toHaveFocus();

    await actor.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("per-source list item shows the note preview and opens the card", async () => {
    api = installFetchStub([seedHighlight({ note: "Remember this passage" })]);
    renderViewer();

    await screen.findByText("Remember this passage");
    const buttons = await screen.findAllByRole("button", {
      name: /cells divide/i,
    });
    const listButton = buttons.find(
      (b) => b.getAttribute("aria-label") === null,
    );
    expect(listButton).toBeDefined();
    fireEvent.click(listButton as HTMLElement);

    expect(
      await screen.findByRole("button", { name: "Close highlight" }),
    ).toBeInTheDocument();
  });

  it("traps Tab, locks scroll, and does not steal focus on re-render", async () => {
    const actor = userEvent.setup();
    const { rerender } = renderViewer();
    const dialog = screen.getByRole("dialog");
    expect(screen.getByRole("button", { name: "Close viewer" })).toHaveFocus();
    expect(document.body.style.overflow).toBe("hidden");

    await showSelectionToolbar();
    const ask = screen.getByRole("button", { name: "Ask" });
    ask.focus();
    // Fresh inline callbacks from a parent re-render used to re-run
    // the focus effect and yank focus back to the close button.
    rerender(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <SourceViewer
          source={source}
          onClose={() => {}}
          onAsk={() => {}}
          onSaveToNote={async () => {}}
        />
      </QueryClientProvider>,
    );
    expect(ask).toHaveFocus();

    for (let i = 0; i < 12; i += 1) {
      await actor.tab();
      expect(dialog.contains(document.activeElement)).toBe(true);
    }
    document.body.style.overflow = "";
  });

  it("captures a long-press selection via selectionchange (debounced)", async () => {
    renderViewer();
    const el = await screen.findByText(/Cells divide/);
    const textNode = el.childNodes[0] ?? el;
    vi.stubGlobal(
      "getSelection",
      () =>
        ({
          toString: () => "Cells divide",
          isCollapsed: false,
          anchorNode: textNode,
          rangeCount: 1,
          removeAllRanges: vi.fn(),
        }) as unknown as Selection,
    );

    document.dispatchEvent(new Event("selectionchange"));

    expect(
      await screen.findByRole("radio", { name: /crimson/i }, { timeout: 3000 }),
    ).toBeInTheDocument();
  });
});
