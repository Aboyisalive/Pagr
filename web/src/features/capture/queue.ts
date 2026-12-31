// SPDX-License-Identifier: AGPL-3.0-only
import {
  createCapture,
  type CaptureInput,
  type CapturePageInput,
} from "@/lib/api/capture";
import { isNetworkFailure } from "@/lib/api/voice";

/**
 * Offline queue for camera captures (Phase 1B). A capture whose
 * save never reached the server is kept in IndexedDB on this
 * device — page images, edited text and the idempotency client_id
 * included — and replayed verbatim on reconnect / next workspace
 * visit, so the server dedupes instead of duplicating. Server
 * rejections are never queued. Store is injectable for tests.
 */

export const MAX_QUEUED_CAPTURES = 5;

export interface QueuedCapture {
  id: string;
  notebookId: string;
  clientId: string;
  saveAs: "note" | "source";
  title: string;
  pages: CapturePageInput[];
  createdAt: number;
}

export interface QueueStore {
  list: () => Promise<QueuedCapture[]>;
  put: (item: QueuedCapture) => Promise<void>;
  remove: (id: string) => Promise<void>;
}

const DB_NAME = "pagr-capture-queue";
const STORE = "captures";

function openDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1);
    request.onupgradeneeded = () => {
      request.result.createObjectStore(STORE, { keyPath: "id" });
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

function tx<T>(
  mode: IDBTransactionMode,
  run: (store: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  return openDb().then(
    (db) =>
      new Promise<T>((resolve, reject) => {
        const request = run(db.transaction(STORE, mode).objectStore(STORE));
        request.onsuccess = () => {
          db.close();
          resolve(request.result);
        };
        request.onerror = () => {
          db.close();
          reject(request.error);
        };
      }),
  );
}

export const indexedDbQueueStore: QueueStore = {
  list: async () => {
    const items = await tx<QueuedCapture[]>("readonly", (store) =>
      store.getAll(),
    );
    return items.sort((a, b) => a.createdAt - b.createdAt);
  },
  put: async (item) => {
    await tx("readwrite", (store) => store.put(item));
  },
  remove: async (id) => {
    await tx("readwrite", (store) => store.delete(id));
  },
};

export type EnqueueResult = "queued" | "full";

export function newClientId(): string {
  return typeof crypto !== "undefined" && "randomUUID" in crypto
    ? crypto.randomUUID()
    : `capture-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

export async function enqueueCapture(
  store: QueueStore,
  item: Omit<QueuedCapture, "id" | "createdAt">,
): Promise<EnqueueResult> {
  const existing = await store.list();
  if (existing.length >= MAX_QUEUED_CAPTURES) return "full";
  await store.put({ ...item, id: newClientId(), createdAt: Date.now() });
  return "queued";
}

export type CaptureSender = (item: QueuedCapture) => Promise<unknown>;

export const defaultSender: CaptureSender = (item) => {
  const input: CaptureInput = {
    clientId: item.clientId,
    saveAs: item.saveAs,
    title: item.title,
    pages: item.pages,
  };
  return createCapture(item.notebookId, input);
};

export interface FlushResult {
  uploaded: number;
  remaining: QueuedCapture[];
  rejected?: unknown;
}

/**
 * Upload queued captures oldest-first. Removed only after the
 * server accepts; a network failure stops the flush (still
 * offline); a server rejection keeps that item and moves on.
 */
export async function flushQueue(
  store: QueueStore,
  send: CaptureSender = defaultSender,
  notebookId?: string,
): Promise<FlushResult> {
  const items = (await store.list()).filter(
    (item) => !notebookId || item.notebookId === notebookId,
  );
  let uploaded = 0;
  let rejected: unknown;
  for (const item of items) {
    try {
      await send(item);
      await store.remove(item.id);
      uploaded += 1;
    } catch (error) {
      if (isNetworkFailure(error)) break;
      rejected ??= error;
    }
  }
  const remaining = (await store.list()).filter(
    (item) => !notebookId || item.notebookId === notebookId,
  );
  return { uploaded, remaining, rejected };
}
