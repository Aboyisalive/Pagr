// SPDX-License-Identifier: AGPL-3.0-only
/**
 * On-device cache of PDFs the user uploaded from this browser.
 *
 * GAP (flagged): api/openapi.yaml has no endpoint to download a
 * source's original file (`GET /sources/{id}/file` does not exist),
 * so the PDF.js viewer cannot fetch the PDF from the server yet.
 * Until it can, uploads are kept in IndexedDB keyed by source id so
 * the viewer can render the real PDF for sources added here; other
 * sources fall back to the extracted-text reader
 * (`GET /sources/{id}/content`, which does exist). When the file
 * endpoint lands, fetch from it first and this becomes a cache.
 */

const DB_NAME = "pagr-pdf-cache";
const STORE = "pdfs";

function openDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1);
    request.onupgradeneeded = () => {
      request.result.createObjectStore(STORE);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

export async function cachePdf(sourceId: string, file: File): Promise<void> {
  try {
    const db = await openDb();
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(STORE, "readwrite");
      tx.objectStore(STORE).put(file, sourceId);
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    });
    db.close();
  } catch {
    // Best-effort cache; the text reader still works without it.
  }
}

export async function cachedPdf(sourceId: string): Promise<Blob | undefined> {
  try {
    const db = await openDb();
    const blob = await new Promise<Blob | undefined>((resolve, reject) => {
      const request = db
        .transaction(STORE, "readonly")
        .objectStore(STORE)
        .get(sourceId);
      request.onsuccess = () =>
        resolve(request.result as Blob | undefined);
      request.onerror = () => reject(request.error);
    });
    db.close();
    return blob;
  } catch {
    return undefined;
  }
}

export async function forgetPdf(sourceId: string): Promise<void> {
  try {
    const db = await openDb();
    await new Promise<void>((resolve) => {
      const tx = db.transaction(STORE, "readwrite");
      tx.objectStore(STORE).delete(sourceId);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    });
    db.close();
  } catch {
    // Ignore: stale cache entries are harmless.
  }
}
