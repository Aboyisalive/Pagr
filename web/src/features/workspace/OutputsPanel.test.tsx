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

describe("outputs panel (F7)", () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => vi.unstubAllGlobals());

  it("generates versions that coexist, via a temporary chat", async () => {
    const calls: string[] = [];
    let generation = 0;
    const saved: unknown[] = [];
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
          init?.method ??
          (input instanceof Request ? input.method : "GET");
        calls.push(`${method} ${url}`);
        if (url.endsWith("/chats") && method === "POST") {
          return json({
            id: "chat-temp",
            notebook_id: "nb-1",
            title: "",
            created_at: "2026-12-27T00:00:00Z",
            updated_at: "2026-12-27T00:00:00Z",
          });
        }
        if (url.includes("/messages") && method === "POST") {
          generation += 1;
          const sse =
            `event: token\ndata: {"text":"Summary body ${generation} [1]"}\n\n` +
            `event: citations\ndata: {"items":[{"n":1,"chunk_id":"c1","source_id":"s1","source_title":"Bio","page":2,"quote":"Cells divide"}]}\n\n` +
            `event: done\ndata: {"message_id":"m1","user_message_id":"u1"}\n\n`;
          return new Response(sse, {
            status: 200,
            headers: { "content-type": "text/event-stream" },
          });
        }
        if (url.endsWith("/outputs/client") && method === "POST") {
          const body = JSON.parse(
            input instanceof Request ? await input.text() : String(init?.body),
          ) as Record<string, unknown>;
          const output = {
            id: `out-${saved.length + 1}`,
            notebook_id: "nb-1",
            kind: body.kind,
            title: body.title,
            language: body.language ?? "en",
            payload: body.payload,
            source_ids: body.source_ids ?? [],
            model: body.model ?? null,
            version: saved.length + 1,
            status: "ready",
            created_at: `2026-12-27T00:00:0${saved.length}Z`,
            updated_at: "2026-12-27T00:00:00Z",
          };
          saved.unshift(output);
          return json(output, 201);
        }
        if (url.endsWith("/outputs") && method === "GET") {
          return json({ items: saved });
        }
        if (method === "DELETE") return new Response(null, { status: 204 });
        return json({ items: [] });
      }),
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
            usable={{ connection, model: "free/model:free" }}
            onOpenCitation={() => {}}
            onSaveToNote={async () => {}}
          />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Generate Summary" }),
    );
    expect(await screen.findByText(/Summary body 1/)).toBeInTheDocument();

    await user.click(
      screen.getByRole("button", { name: "Back to outputs" }),
    );
    await user.click(
      screen.getByRole("button", { name: "Generate Summary" }),
    );
    expect(await screen.findByText(/Summary body 2/)).toBeInTheDocument();

    await waitFor(async () => {
      const outputs = await listOutputs("nb-1");
      expect(outputs).toHaveLength(2);
      expect(outputs.map((o) => o.version).sort()).toEqual([1, 2]);
      expect(outputs[0].payload.citations).toHaveLength(1);
    });
    // Temporary generation chats are cleaned up.
    expect(calls.filter((c) => c.startsWith("DELETE"))).toHaveLength(2);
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
