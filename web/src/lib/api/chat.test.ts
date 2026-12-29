// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, describe, expect, it, vi } from "vitest";

import { parseSseChunk, streamChatMessage } from "./chat";

afterEach(() => vi.unstubAllGlobals());

describe("parseSseChunk", () => {
  it("parses events split across chunks", () => {
    const first = parseSseChunk("", 'event: token\ndata: {"text":"Hel');
    expect(first.events).toEqual([]);
    const second = parseSseChunk(
      first.rest,
      'lo"}\n\nevent: done\ndata: {"message_id":"m1"}\n\n',
    );
    expect(second.events).toEqual([
      { event: "token", data: '{"text":"Hello"}' },
      { event: "done", data: '{"message_id":"m1"}' },
    ]);
    expect(second.rest).toBe("");
  });

  it("handles CRLF framing", () => {
    const parsed = parseSseChunk(
      "",
      'event: token\r\ndata: {"text":"x"}\r\n\r\n',
    );
    expect(parsed.events).toEqual([{ event: "token", data: '{"text":"x"}' }]);
  });
});

describe("streamChatMessage", () => {
  it("streams token, citations and done with CSRF + cookie", async () => {
    const body =
      'event: token\ndata: {"text":"Spread it out [1]."}\n\n' +
      'event: citations\ndata: {"items":[{"n":1,"chunk_id":"c1","source_id":"s1","source_title":"Notes","quote":"Spread revision out.","page":12}],"web_items":[{"n":1,"title":"Spacing effect","url":"https://example.com/spacing","snippet":"Spaced practice works."}]}\n\n' +
      'event: done\ndata: {"message_id":"m1","user_message_id":"m0","grounded":true,"answer_basis":"sources_web_checked","web_checked":true}\n\n';
    let seen: { url: string; init?: RequestInit } | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        seen = { url, init };
        return new Response(body, {
          status: 200,
          headers: { "content-type": "text/event-stream" },
        });
      }),
    );

    const tokens: string[] = [];
    const citations: unknown[] = [];
    const webCitations: unknown[] = [];
    const dones: { answer_basis?: string }[] = [];
    await streamChatMessage(
      "chat-1",
      { content: "How?", sourceIds: ["s1"], model: "free/model" },
      {
        onToken: (text) => tokens.push(text),
        onCitations: (items, webItems) => {
          citations.push(items);
          webCitations.push(webItems);
        },
        onDone: (done) => dones.push(done),
      },
      new AbortController().signal,
    );

    expect(tokens).toEqual(["Spread it out [1]."]);
    expect(citations).toHaveLength(1);
    expect(webCitations).toEqual([
      [
        {
          n: 1,
          title: "Spacing effect",
          url: "https://example.com/spacing",
          snippet: "Spaced practice works.",
        },
      ],
    ]);
    expect(dones).toHaveLength(1);
    expect(dones[0].answer_basis).toBe("sources_web_checked");
    expect(seen?.url).toBe("/api/v1/chats/chat-1/messages");
    expect(seen?.init?.credentials).toBe("include");
    expect((seen?.init?.headers as Record<string, string>)["X-Pagr-CSRF"]).toBe(
      "1",
    );
    expect(JSON.parse(seen?.init?.body as string)).toEqual({
      content: "How?",
      source_ids: ["s1"],
      model: "free/model",
    });
  });

  it("surfaces an error event as ChatStreamError", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            'event: error\ndata: {"code":"no_credits","message":"Out of credits."}\n\n',
            { status: 200, headers: { "content-type": "text/event-stream" } },
          ),
      ),
    );
    await expect(
      streamChatMessage(
        "chat-1",
        { content: "How?" },
        { onToken: () => {}, onCitations: () => {}, onDone: () => {} },
        new AbortController().signal,
      ),
    ).rejects.toMatchObject({ code: "no_credits" });
  });
});
