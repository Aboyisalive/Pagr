// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { listOutputs } from "@/lib/api/outputs";
import { OutputsPanel } from "./OutputsPanel";

const connection = {
  id: "00000000-0000-4000-8000-000000000010",
  kind: "openrouter" as const,
  adapter: "openai_chat" as const,
  label: "OpenRouter",
  status: "active" as const,
  default_model: "free/model:free",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function renderPanel(language?: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <OutputsPanel
          notebookId="nb-1"
          enabledSourceIds={["s1"]}
          usable={{ connection, model: "free/model:free" }}
          language={language}
          onOpenCitation={() => {}}
          onSaveToNote={async () => {}}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

type SavedOutput = Record<string, unknown> & {
  id: string;
  status: string;
  payload: { body: string; citations: unknown[] };
};

/** Mock server: POST queues (202), GET shows the worker finished. */
function mockServer() {
  const calls: string[] = [];
  const bodies: Record<string, unknown>[] = [];
  const saved: SavedOutput[] = [];
  const makeOutput = (body: Record<string, unknown>, status: string) => {
    const n = saved.length + 1;
    return {
      id: `out-${n}`,
      notebook_id: "nb-1",
      kind: body.kind ?? "summary",
      title: body.title ?? "Summary",
      language: body.language ?? "en",
      focus: body.focus ?? "",
      error: null,
      payload: {
        body: status === "ready" ? `## Overview\nSummary body ${n} [1]` : "",
        citations:
          status === "ready"
            ? [
                {
                  n: 1,
                  chunk_id: "c1",
                  source_id: "s1",
                  source_title: "Bio",
                  page: 2,
                  quote: "Cells divide",
                },
              ]
            : [],
      },
      source_ids: body.source_ids ?? ["s1"],
      model: "free/model:free",
      version: n,
      status,
      created_at: `2026-12-29T00:00:0${n}Z`,
      updated_at: "2026-12-29T00:00:00Z",
    } as SavedOutput;
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof Request
            ? input.url
            : input.toString();
      const method =
        init?.method ?? (input instanceof Request ? input.method : "GET");
      calls.push(`${method} ${url}`);
      const readBody = async () =>
        JSON.parse(
          input instanceof Request ? await input.text() : String(init?.body),
        ) as Record<string, unknown>;
      if (url.split("?")[0].endsWith("/outputs") && method === "POST") {
        const body = await readBody();
        bodies.push(body);
        const queued = makeOutput(body, "queued");
        // The worker finishes before the next list poll.
        saved.unshift(makeOutput(body, "ready"));
        saved[0].id = queued.id;
        return json(queued, 202);
      }
      if (url.includes("/regenerate") && method === "POST") {
        const body = await readBody();
        bodies.push(body);
        const queued = makeOutput(
          { kind: "summary", title: "Summary", language: "yo" },
          "queued",
        );
        saved.unshift(makeOutput({ kind: "summary" }, "ready"));
        saved[0].id = queued.id;
        return json(queued, 202);
      }
      if (url.includes("/retry") && method === "POST") {
        const failed = saved.find((o) => o.status === "failed");
        if (failed) {
          failed.status = "ready";
          failed.error = null;
          failed.payload = {
            body: "## Overview\nRetried body [1]",
            citations: [
              {
                n: 1,
                chunk_id: "c1",
                source_id: "s1",
                source_title: "Bio",
                quote: "Cells divide",
              },
            ],
          };
          return json({ ...failed, status: "queued" }, 202);
        }
        return json({}, 409);
      }
      if (url.split("?")[0].endsWith("/outputs") && method === "GET") {
        return json({ items: saved });
      }
      if (method === "DELETE") return new Response(null, { status: 204 });
      return json({ items: [] });
    }),
  );
  return { calls, bodies, saved };
}

describe("outputs panel (Phase 10 queued generation)", () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => vi.unstubAllGlobals());

  it("queues in the notebook output language + focus, polls to ready, regenerates, copies", async () => {
    const { calls, bodies } = mockServer();
    const writeText = vi.fn(async () => {});
    Object.defineProperty(window.navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    renderPanel("yo");
    const user = userEvent.setup();
    // userEvent installs its own clipboard; override after setup.
    Object.defineProperty(window.navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });

    // No per-generation language selector: output language is set
    // only in notebook Settings, and generation uses that default.
    expect(screen.queryByLabelText("Language")).not.toBeInTheDocument();
    expect(
      screen.queryByLabelText("Output language"),
    ).not.toBeInTheDocument();
    await user.type(
      screen.getByLabelText("Focus (optional)"),
      "exam traps",
    );

    await user.click(
      screen.getByRole("button", { name: "Generate Summary" }),
    );
    expect(await screen.findByText(/Summary body 1/)).toBeInTheDocument();
    expect(bodies[0]).toMatchObject({
      kind: "summary",
      language: "yo",
      focus: "exam traps",
      source_ids: ["s1"],
    });

    await user.click(screen.getByRole("button", { name: "Copy Markdown" }));
    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        expect.stringContaining("Summary body 1"),
      ),
    );
    expect(await screen.findByText("Copied")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Regenerate" }));
    expect(await screen.findByText(/Summary body 2/)).toBeInTheDocument();

    await waitFor(async () => {
      const outputs = await listOutputs("nb-1");
      expect(outputs).toHaveLength(2);
      expect(outputs.map((o) => o.version).sort()).toEqual([1, 2]);
      expect(outputs[0].payload.citations).toHaveLength(1);
    });
    // Server-side generation: no temporary chats are created.
    expect(calls.some((c) => c.includes("/chats"))).toBe(false);
  });

  it("shows failed outputs with error and retries them", async () => {
    const { saved } = mockServer();
    saved.push({
      id: "out-failed",
      notebook_id: "nb-1",
      kind: "briefing",
      title: "Briefing — Dec 29",
      language: "en",
      focus: "",
      error: "provider exploded",
      payload: { body: "", citations: [] },
      source_ids: ["s1"],
      model: "free/model:free",
      version: 1,
      status: "failed",
      created_at: "2026-12-29T00:00:00Z",
      updated_at: "2026-12-29T00:00:00Z",
    } as SavedOutput);
    renderPanel();
    const user = userEvent.setup();

    await user.click(
      await screen.findByRole("button", {
        name: "Open Briefing — Dec 29",
      }),
    );
    expect(await screen.findByText(/Generation failed/)).toBeInTheDocument();
    expect(screen.getByText("provider exploded")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/Retried body/)).toBeInTheDocument();
  });

  it("renders output bodies as safe text: no raw HTML, scripts or javascript: links (Phase 12)", async () => {
    const { saved } = mockServer();
    saved.push({
      id: "out-evil",
      notebook_id: "nb-1",
      kind: "summary",
      title: "Evil output",
      language: "en",
      focus: "",
      error: null,
      payload: {
        body:
          "## Overview\n" +
          "<script>alert(1)</script> **bold** [1]\n" +
          '<img src=x onerror="alert(2)">\n' +
          "[click](javascript:alert(3))",
        citations: [
          {
            n: 1,
            chunk_id: "c1",
            source_id: "s1",
            source_title: "Bio",
            page: 2,
            quote: "Cells divide",
          },
        ],
      },
      source_ids: ["s1"],
      model: "free/model:free",
      version: 1,
      status: "ready",
      created_at: "2026-12-29T00:00:00Z",
      updated_at: "2026-12-29T00:00:00Z",
    } as SavedOutput);
    const { container } = renderPanel();
    const user = userEvent.setup();

    await user.click(
      await screen.findByRole("button", { name: "Open Evil output" }),
    );

    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    for (const a of container.querySelectorAll("a")) {
      expect(a.getAttribute("href") ?? "").not.toMatch(/^\s*javascript:/i);
    }
    // The markup survives only as literal text; markdown bold and
    // the citation chip still render.
    expect(container.textContent).toContain("<script>alert(1)</script>");
    expect(container.textContent).toContain("[click](javascript:alert(3))");
    expect(screen.getByText("bold")).toBeInTheDocument();
  });

  it("explains when no model is connected", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [] })),
    );
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter>
          <OutputsPanel
            notebookId="nb-1"
            enabledSourceIds={["s1"]}
            usable={undefined}
            onOpenCitation={() => {}}
            onSaveToNote={async () => {}}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(
      await screen.findByText(/Connect a model to generate/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Generate Summary" }),
    ).toBeDisabled();
  });
});
