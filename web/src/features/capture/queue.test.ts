// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it, vi } from "vitest";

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
    list: async () => [...items],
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
    clientId: `client-${title}`,
    saveAs: "source" as const,
    title,
    pages: [
      {
        image: new Blob(["jpeg"], { type: "image/jpeg" }),
        mimeType: "image/jpeg",
        text: "page text",
        confidence: 91,
      },
    ],
  };
}

describe("capture offline queue", () => {
  it("queues up to the cap then reports full", async () => {
    const store = memoryStore();
    for (let i = 0; i < MAX_QUEUED_CAPTURES; i++) {
      expect(await enqueueCapture(store, capture(`c${i}`))).toBe("queued");
    }
    expect(await enqueueCapture(store, capture("one more"))).toBe("full");
    expect(store.items).toHaveLength(MAX_QUEUED_CAPTURES);
  });

  it("flush uploads oldest-first, keeps client_id, removes on success", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("a"));
    await enqueueCapture(store, capture("b"));
    const send = vi.fn(async (item: QueuedCapture) => {
      void item;
    });
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(2);
    expect(result.remaining).toHaveLength(0);
    expect(send.mock.calls.map(([item]) => item.clientId)).toEqual([
      "client-a",
      "client-b",
    ]);
  });

  it("network failure stops flush and keeps items queued", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("a"));
    await enqueueCapture(store, capture("b"));
    const send = vi.fn(async () => {
      throw new TypeError("offline");
    });
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(0);
    expect(result.remaining).toHaveLength(2);
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("server rejection keeps that item and moves on; other notebooks untouched", async () => {
    const store = memoryStore();
    await enqueueCapture(store, capture("bad"));
    await enqueueCapture(store, capture("good"));
    await enqueueCapture(store, { ...capture("theirs"), notebookId: "nb-2" });
    const send = vi.fn(async (item: QueuedCapture) => {
      if (item.title === "bad") throw new Error("413 quota");
    });
    const result = await flushQueue(store, send, "nb-1");
    expect(result.uploaded).toBe(1);
    expect(result.remaining.map((item) => item.title)).toEqual(["bad"]);
    expect(store.items.map((item) => item.title).sort()).toEqual([
      "bad",
      "theirs",
    ]);
  });
});
