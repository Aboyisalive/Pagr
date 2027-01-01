// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import type { TextAnchor } from "@/lib/highlight/match";

vi.mock("@/features/voice/ChatDictation", () => ({
  ChatDictation: ({
    onTranscript,
  }: {
    onTranscript: (text: string) => void;
  }) => (
    <button type="button" onClick={() => onTranscript("dictated words")}>
      Dictate into the message box
    </button>
  ),
}));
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

function renderPanel(
  usable?: {
    connection: typeof connection;
    model: string;
  },
  pendingSelection?: {
    text: string;
    sourceId: string;
    sourceTitle: string;
    anchor?: TextAnchor;
  },
  voiceCapture = false,
) {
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
          language="yo"
          voiceCapture={voiceCapture}
          onShowSource={() => {}}
          pendingSelection={pendingSelection}
          onClearSelection={() => {}}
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
    ).toHaveAttribute("href", "/app/start");
  });

  it("streams a cited answer and renders citation chips", async () => {
    let sent = false;
    let sentBody: Record<string, unknown> | undefined;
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
        if (url.split("?")[0].endsWith("/chats") && method === "GET") {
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
        if (url.split("?")[0].endsWith("/messages") && method === "POST") {
          sent = true;
          sentBody = JSON.parse(
            input instanceof Request ? await input.text() : String(init?.body),
          ) as Record<string, unknown>;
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
        if (url.split("?")[0].endsWith("/messages")) {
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

    // No answer-language selector in the composer; the notebook
    // output language (Settings) is what gets sent.
    expect(screen.queryByLabelText("Answer language")).not.toBeInTheDocument();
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
    expect(sentBody).toMatchObject({ language: "yo" });
  });

  it("labels web-checked and from-web answers with clickable web citations", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url =
          typeof input === "string"
            ? input
            : input instanceof Request
              ? input.url
              : input.toString();
        if (url.split("?")[0].endsWith("/chats")) {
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
        if (url.split("?")[0].endsWith("/messages")) {
          return json({
            items: [
              {
                id: "m1",
                chat_id: "chat-1",
                role: "assistant",
                content: "Mitochondria produce ATP [1], confirmed [W1].",
                citations: {
                  items: [
                    {
                      n: 1,
                      chunk_id: "c1",
                      source_id: "s1",
                      source_title: "Cells paper",
                      quote: "Mitochondria produce ATP.",
                      page: 4,
                    },
                  ],
                },
                web_citations: {
                  items: [
                    {
                      n: 1,
                      title: "Mitochondrion - Wikipedia",
                      url: "https://en.wikipedia.org/wiki/Mitochondrion",
                      snippet: "Produces most of the cell's ATP.",
                    },
                  ],
                },
                answer_basis: "sources_web_checked",
                tokens_in: 0,
                tokens_out: 0,
                created_at: "2026-12-27T00:00:00Z",
              },
              {
                id: "m2",
                chat_id: "chat-1",
                role: "assistant",
                content: "Zebras are striped equines [W1].",
                citations: { items: [] },
                web_citations: {
                  items: [
                    {
                      n: 1,
                      title: "Zebra - Wikipedia",
                      url: "https://en.wikipedia.org/wiki/Zebra",
                      snippet: "Zebras are striped.",
                    },
                  ],
                },
                answer_basis: "from_web",
                tokens_in: 0,
                tokens_out: 0,
                created_at: "2026-12-27T00:00:00Z",
              },
              {
                id: "m3",
                chat_id: "chat-1",
                role: "assistant",
                content: "Gravity pulls masses together.",
                citations: { items: [] },
                answer_basis: "general",
                web_unavailable: true,
                tokens_in: 0,
                tokens_out: 0,
                created_at: "2026-12-27T00:00:00Z",
              },
            ],
          });
        }
        return json({ items: [] });
      }),
    );
    renderPanel({ connection, model: "free/model:free" });

    expect(
      await screen.findByText(/Web-checked — answered from your sources/),
    ).toBeInTheDocument();
    expect(
      screen.getByText("From the web — your sources don't cover this."),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/general knowledge, unverified/),
    ).toBeInTheDocument();
    // [W1] chips and web-source entries link out.
    const webLinks = screen.getAllByRole("link", {
      name: "Web source W1: Mitochondrion - Wikipedia",
    });
    expect(webLinks.length).toBeGreaterThanOrEqual(2);
    for (const link of webLinks) {
      expect(link).toHaveAttribute(
        "href",
        "https://en.wikipedia.org/wiki/Mitochondrion",
      );
      expect(link).toHaveAttribute("target", "_blank");
    }
    expect(screen.getAllByText("Web sources")).toHaveLength(2);
  });

  it("never renders answer HTML or javascript: web links as executable content (Phase 12)", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url =
          typeof input === "string"
            ? input
            : input instanceof Request
              ? input.url
              : input.toString();
        if (url.split("?")[0].endsWith("/chats")) {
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
        if (url.split("?")[0].endsWith("/messages")) {
          return json({
            items: [
              {
                id: "m1",
                chat_id: "chat-1",
                role: "assistant",
                content:
                  '<script>alert(1)</script> <img src="x" onerror="alert(2)"> [W1] [W2]',
                citations: { items: [] },
                web_citations: {
                  items: [
                    {
                      n: 1,
                      title: "<b>evil</b> title",
                      url: "javascript:alert(3)",
                      snippet: "<svg onload=alert(4)>",
                    },
                    {
                      n: 2,
                      title: "OK title",
                      url: "https://example.com/ok",
                      snippet: "fine",
                    },
                  ],
                },
                answer_basis: "from_web",
                tokens_in: 0,
                tokens_out: 0,
                created_at: "2026-12-27T00:00:00Z",
              },
            ],
          });
        }
        return json({ items: [] });
      }),
    );
    const { container } = renderPanel({ connection, model: "free/model:free" });
    expect(await screen.findByText(/From the web/)).toBeInTheDocument();

    // Raw HTML in the answer, citation titles and snippets is text.
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    // Lucide renders legitimate icon <svg>s; the snippet's svg/onload
    // must not appear as an element or event-handler attribute.
    expect(container.querySelector("[onload]")).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    expect(container.querySelector("b")).toBeNull();
    expect(container.textContent).toContain("<script>alert(1)</script>");
    expect(container.textContent).toContain('onerror="alert(2)"');

    // The javascript: citation is not a link at all.
    expect(screen.queryByRole("link", { name: /evil/ })).toBeNull();
    for (const a of container.querySelectorAll("a")) {
      expect(a.getAttribute("href") ?? "").not.toMatch(/^\s*javascript:/i);
    }
    // The https citation still links out safely.
    const okLinks = screen.getAllByRole("link", { name: /OK title/ });
    expect(okLinks.length).toBeGreaterThanOrEqual(1);
    for (const link of okLinks) {
      expect(link).toHaveAttribute("href", "https://example.com/ok");
      expect(link).toHaveAttribute("target", "_blank");
      expect(link.getAttribute("rel") ?? "").toContain("noopener");
      expect(link.getAttribute("rel") ?? "").toContain("noreferrer");
    }
  });

  it("copies an answer and regenerates the last question (Phase 7)", async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    let posts = 0;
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
        if (url.split("?")[0].endsWith("/chats")) {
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
        if (url.split("?")[0].endsWith("/messages") && method === "POST") {
          posts += 1;
          expect(String(init?.body)).toContain("How should I revise?");
          return new Response(
            'event: token\ndata: {"text":"Again [1]."}\n\n' +
              'event: done\ndata: {"message_id":"m4","user_message_id":"m3"}\n\n',
            { status: 200, headers: { "content-type": "text/event-stream" } },
          );
        }
        if (url.split("?")[0].endsWith("/messages")) {
          return json({
            items: [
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
                citations: { items: [] },
                tokens_in: 0,
                tokens_out: 0,
                created_at: "2026-12-27T00:00:00Z",
              },
            ],
          });
        }
        return json({ items: [] });
      }),
    );
    const actor = userEvent.setup();
    // userEvent installs its own clipboard; override after setup.
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    renderPanel({ connection, model: "free/model:free" });
    await actor.click(await screen.findByRole("button", { name: "Copy" }));
    expect(writeText).toHaveBeenCalledWith("Spread it out [1].");
    expect(
      await screen.findByRole("button", { name: "Copied" }),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Regenerate" }));
    // Server copy is authoritative after streaming, so the mock
    // refetch replaces the local "Again" answer; the resend is the proof.
    await waitFor(() => expect(posts).toBe(1));
  });

  it("sends the pending selection anchor with the question (Phase 9)", async () => {
    let sentBody: Record<string, unknown> | undefined;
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
        if (url.split("?")[0].endsWith("/chats") && method === "GET") {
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
        if (url.split("?")[0].endsWith("/messages") && method === "POST") {
          sentBody = JSON.parse(String(init?.body ?? "{}")) as Record<
            string,
            unknown
          >;
          return new Response(
            'event: token\ndata: {"text":"About that passage [1]."}\n\n' +
              'event: done\ndata: {"message_id":"m2","user_message_id":"m1"}\n\n',
            { status: 200, headers: { "content-type": "text/event-stream" } },
          );
        }
        return json({ items: [] });
      }),
    );
    const actor = userEvent.setup();
    const anchor: TextAnchor = {
      quote: "Cells divide",
      prefix: "cramming. ",
      suffix: ".",
      page: 2,
      start: 10,
      end: 22,
    };
    renderPanel(
      { connection, model: "free/model:free" },
      {
        text: "Cells divide",
        sourceId: "s1",
        sourceTitle: "Biology notes",
        anchor,
      },
    );

    const composer = await screen.findByPlaceholderText(
      "Ask about your sources…",
    );
    // Chip shows source title + page.
    expect(screen.getByText(/Biology notes · p\. 2/)).toBeInTheDocument();

    await actor.type(composer, "What happens next?");
    await actor.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(sentBody).toBeDefined());
    const selection = sentBody?.selection as Record<string, unknown>;
    expect(selection.text).toBe("Cells divide");
    expect(selection.source_id).toBe("s1");
    expect(selection.anchor).toEqual(anchor);
  });

  it("hides the dictation mic while voice_capture is off", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [] })),
    );
    renderPanel({ connection, model: "free/model:free" });
    await screen.findByPlaceholderText("Ask about your sources…");
    expect(
      screen.queryByRole("button", { name: /dictate into the message box/i }),
    ).not.toBeInTheDocument();
  });

  it("dictation inserts an editable draft and never auto-sends", async () => {
    const fetchMock = vi.fn(async (...args: unknown[]) => {
      void args;
      return json({ items: [] });
    });
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderPanel({ connection, model: "free/model:free" }, undefined, true);
    const composer = await screen.findByPlaceholderText(
      "Ask about your sources…",
    );
    await actor.type(composer, "Explain");
    await actor.click(
      await screen.findByRole("button", {
        name: /dictate into the message box/i,
      }),
    );
    expect(composer).toHaveValue("Explain dictated words");
    // No message POST: the draft is editable until the user sends.
    const posts = fetchMock.mock.calls.filter(
      (call) => (call[1] as RequestInit | undefined)?.method === "POST",
    );
    expect(posts).toHaveLength(0);
    await actor.type(composer, " simply");
    expect(composer).toHaveValue("Explain dictated words simply");
  });
});
