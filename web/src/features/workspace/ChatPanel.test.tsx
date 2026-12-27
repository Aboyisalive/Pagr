// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { ChatPanel } from "./ChatPanel";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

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

function renderPanel(usable?: {
  connection: typeof connection;
  model: string;
}) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <ChatPanel
          notebookId="nb-1"
          enabledSourceIds={["s1"]}
          usable={usable}
          onShowSource={() => {}}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("chat panel (F4)", () => {
  it("disables the composer with Connect a model when unconnected", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [] })),
    );
    renderPanel(undefined);
    const composer = await screen.findByPlaceholderText("Connect a model");
    expect(composer).toBeDisabled();
    expect(
      screen.getByRole("link", { name: "Connect a model" }),
    ).toHaveAttribute("href", "/app/connect");
  });

  it("streams a cited answer and renders citation chips", async () => {
    let sent = false;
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
        if (url.endsWith("/chats") && method === "GET") {
          return json({
            items: [
              {
                id: "chat-1",
                notebook_id: "nb-1",
                title: "Chat",
                created_at: "2026-12-27T00:00:00Z",
                updated_at: "2026-12-27T00:00:00Z",
              },
            ],
          });
        }
        if (url.endsWith("/messages") && method === "POST") {
          sent = true;
          return new Response(
            'event: token\ndata: {"text":"Spread it out [1]."}\n\n' +
              'event: citations\ndata: {"items":[{"n":1,"chunk_id":"c1","source_id":"s1","source_title":"Week 6 notes","quote":"Spread revision out.","page":12}]}\n\n' +
              'event: done\ndata: {"message_id":"m2","user_message_id":"m1","grounded":true}\n\n',
            {
              status: 200,
              headers: { "content-type": "text/event-stream" },
            },
          );
        }
        if (url.endsWith("/messages")) {
          return json({
            items: sent
              ? [
                  {
                    id: "m1",
                    chat_id: "chat-1",
                    role: "user",
                    content: "How should I revise?",
                    citations: { items: [] },
                    tokens_in: 0,
                    tokens_out: 0,
                    created_at: "2026-12-27T00:00:00Z",
                  },
                  {
                    id: "m2",
                    chat_id: "chat-1",
                    role: "assistant",
                    content: "Spread it out [1].",
                    citations: {
                      items: [
                        {
                          n: 1,
                          chunk_id: "c1",
                          source_id: "s1",
                          source_title: "Week 6 notes",
                          quote: "Spread revision out.",
                          page: 12,
                        },
                      ],
                    },
                    tokens_in: 0,
                    tokens_out: 0,
                    created_at: "2026-12-27T00:00:00Z",
                  },
                ]
              : [],
          });
        }
        return json({ items: [] });
      }),
    );
    const actor = userEvent.setup();
    renderPanel({ connection, model: "free/model:free" });

    const composer = await screen.findByPlaceholderText(
      "Ask about your sources…",
    );
    await actor.type(composer, "How should I revise?");
    await actor.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/Spread it out/)).toBeInTheDocument();
    expect(
      await screen.findByRole("button", {
        name: "Citation 1: Week 6 notes",
      }),
    ).toBeInTheDocument();
    expect(screen.getByText("Spread revision out.")).toBeInTheDocument();
  });
});
