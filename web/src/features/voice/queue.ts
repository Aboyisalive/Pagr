// SPDX-License-Identifier: AGPL-3.0-only
import {
  createVoiceNote,
  createVoiceSource,
  isNetworkFailure,
  type VoiceCaptureInput,
} from "@/lib/api/voice";

/**
 * Offline queue for voice captures (Phase 1C). A capture whose save
 * never reached the server is kept in IndexedDB on this device —
 * audio included — and uploaded on reconnect / next workspace
 * visit. Server rejections are never queued (they would fail
 * forever); the UI shows those instead. The store is injectable so
 * the queue logic is unit-testable without IndexedDB.
 */

export const MAX_QUEUED_CAPTURES = 5;

export interface QueuedCapture {
  id: string;
  notebookId: string;
  target: "note" | "source";
  title: string;
  transcript: string;
  durationMs: number;
  mimeType: string;
  audio: Blob;
  createdAt: number;
}

export interface QueueStore {
  list: () => Promise<QueuedCapture[]>;
  put: (item: QueuedCapture) => Promise<void>;
  remove: (id: string) => Promise<void>;
}

const DB_NAME = "pagr-voice-queue";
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

export async function enqueueCapture(
  store: QueueStore,
  item: Omit<QueuedCapture, "id" | "createdAt">,
): Promise<EnqueueResult> {
  const existing = await store.list();
  if (existing.length >= MAX_QUEUED_CAPTURES) return "full";
  await store.put({
    ...item,
    id:
      typeof crypto !== "undefined" && "randomUUID" in crypto
        ? crypto.randomUUID()
        : `voice-${Date.now()}-${Math.random().toString(36).slice(2)}`,
    createdAt: Date.now(),
  });
  return "queued";
}

export type CaptureSender = (
  item: QueuedCapture,
) => Promise<unknown>;

export const defaultSender: CaptureSender = (item) => {
  const input: VoiceCaptureInput = {
    audio: item.audio,
    mimeType: item.mimeType,
    durationMs: item.durationMs,
    title: item.title,
    transcript: item.transcript,
  };
  return item.target === "source"
    ? createVoiceSource(item.notebookId, input)
    : createVoiceNote(item.notebookId, input);
};

export interface FlushResult {
  uploaded: number;
  /** Items still queued (network failure or server rejection). */
  remaining: QueuedCapture[];
  /** First server rejection, if any — those items stay queued for
   * the user to retry or delete; they are never silently dropped. */
  rejected?: unknown;
}

/**
 * Upload queued captures oldest-first. An item is removed only
 * after the server accepts it. A network failure stops the flush
 * (still offline); a server rejection keeps that item and moves on.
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
