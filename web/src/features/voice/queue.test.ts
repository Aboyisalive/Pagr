// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it, vi } from "vitest";

import { ApiProblemError } from "@/lib/api/client";

import {
  enqueueCapture,
  flushQueue,
  MAX_QUEUED_CAPTURES,
  type QueueStore,
  type QueuedCapture,
} from "./queue";

function memoryStore(): QueueStore & { items: QueuedCapture[] } {
  const items: QueuedCapture[] = [];
  return {
    items,
    list: async () => [...items].sort((a, b) => a.createdAt - b.createdAt),
    put: async (item) => {
      items.push(item);
    },
    remove: async (id) => {
      const index = items.findIndex((item) => item.id === id);
      if (index >= 0) items.splice(index, 1);
    },
  };
}

function capture(title: string) {
  return {
    notebookId: "nb-1",
    target: "note" as const,
    title,
    transcript: "hello",
    durationMs: 5000,
    mimeType: "audio/webm",
    audio: new Blob(["x"], { type: "audio/webm" }),
  };
}

describe("voice offline queue", () => {
  it("enqueues up to the cap, then reports full", async () => {
    const store = memoryStore();
    for (let i = 0; i < MAX_QUEUED_CAPTURES; i++) {
      expect(await enqueueCapture(store, capture(`n${i}`))).toBe("queued");
    }
    expect(await enqueueCapture(store, capture("one more"))).toBe("full");
    expect(store.items).toHaveLength(MAX_QUEUED_CAPTURES);
  });

  it("flush removes only server-accepted items", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("a"));
    await enqueueCapture(store, capture("b"));
    const send = vi.fn(async () => ({}));
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(2);
    expect(result.remaining).toHaveLength(0);
    expect(store.items).toHaveLength(0);
  });

  it("keeps items and stops on network failure", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("a"));
    await enqueueCapture(store, capture("b"));
    const send = vi.fn(async () => {
      throw new TypeError("Failed to fetch");
    });
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(0);
    expect(result.remaining).toHaveLength(2);
    expect(send).toHaveBeenCalledOnce();
  });

  it("keeps a server-rejected item, uploads the rest, reports it", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("bad"));
    await enqueueCapture(store, capture("good"));
    const send = vi.fn(async (item: QueuedCapture) => {
      if (item.title === "bad") {
        throw new ApiProblemError(400, {
          type: "about:blank",
          title: "Bad Request",
          status: 400,
          detail: "transcript required",
        });
      }
      return {};
    });
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(1);
    expect(result.remaining.map((i) => i.title)).toEqual(["bad"]);
    expect(result.rejected).toBeInstanceOf(ApiProblemError);
  });

  it("only flushes the requested notebook", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("mine"));
    await enqueueCapture(store, { ...capture("theirs"), notebookId: "nb-2" });
    const send = vi.fn(async () => ({}));
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(1);
    expect(store.items.map((i) => i.title)).toEqual(["theirs"]);
  });
});
