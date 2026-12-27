// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("./engine", () => ({
  streamOnDevice: vi.fn(async (_model, _messages, options) => {
    options.onToken("Cells divide [1].");
    return "Cells divide [1].";
  }),
  loadEngine: vi.fn(),
  cancelEngineLoad: vi.fn(),
  deleteModelCached: vi.fn(),
  hasModelCached: vi.fn(async () => true),
  unloadEngine: vi.fn(),
  engineLoadedModel: vi.fn(),
}));

import { answerOnDevice, parseSummaryReply } from "./generate";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

afterEach(() => vi.unstubAllGlobals());

describe("on-device cited answer (F9)", () => {
  it("retrieves, answers on device, and saves through messages/client", async () => {
    const calls: { url: string; body?: string }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        calls.push({
          url: request.url,
          body: request.method === "GET" ? undefined : await request.text(),
        });
        if (request.url.endsWith("/retrieve")) {
          return json({
            query: "How do cells divide?",
            chunks: [
              {
                chunk_id: "c1",
                source_id: "s1",
                source_title: "Bio",
                text: "Cells divide by mitosis.",
                page: 2,
                char_start: 0,
                char_end: 24,
                score: 1,
              },
            ],
            context: "[1] Cells divide by mitosis.",
            citations: {
              items: [
                {
                  n: 1,
                  chunk_id: "c1",
                  source_id: "s1",
                  source_title: "Bio",
                  page: 2,
                  quote: "Cells divide by mitosis.",
                  char_start: 0,
                  char_end: 24,
                },
              ],
            },
          });
        }
        return json({
          user_message: { id: "u1" },
          assistant_message: { id: "a1" },
        });
      }),
    );

    const tokens: string[] = [];
    const result = await answerOnDevice({
      engine: { kind: "on-device", modelId: "Llama-3.2-1B-Instruct-q4f16_1-MLC" },
      notebookId: "nb-1",
      chatId: "chat-1",
      question: "How do cells divide?",
      sourceIds: ["s1"],
      history: [],
      signal: new AbortController().signal,
      onToken: (text) => tokens.push(text),
      onCitations: () => {},
    });

    expect(result.answer).toContain("[1]");
    expect(result.citations).toHaveLength(1);
    expect(result.mockedSave).toBe(false);
    const save = calls.find((c) => c.url.endsWith("/messages/client"));
    expect(save).toBeDefined();
    expect(JSON.parse(save?.body ?? "{}")).toMatchObject({
      user_content: "How do cells divide?",
      model: "Llama-3.2-1B-Instruct-q4f16_1-MLC",
      citations: [{ n: 1, chunk_id: "c1", source_id: "s1" }],
    });
    const retrieve = calls.find((c) => c.url.endsWith("/retrieve"));
    expect(JSON.parse(retrieve?.body ?? "{}")).toMatchObject({
      on_device: true,
      limit: 4,
    });
  });

  it("parses summary JSON and plain-text fallbacks", () => {
    expect(
      parseSummaryReply('{"summary":"Short.","key_topics":["cells"]}'),
    ).toEqual({ summary: "Short.", keyTopics: ["cells"] });
    expect(parseSummaryReply("Just text.")).toEqual({
      summary: "Just text.",
      keyTopics: [],
    });
  });
});
