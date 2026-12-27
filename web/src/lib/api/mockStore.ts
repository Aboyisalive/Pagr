// SPDX-License-Identifier: AGPL-3.0-only
/**
 * MOCK persistence for endpoints that do not exist yet.
 *
 * As of the F5–F7 build, `api/openapi.yaml` has no notes, outputs or
 * highlights endpoints (the Postgres tables exist — migrations 0004 /
 * 0005 — but nothing serves them over HTTP). Per docs/FRONTEND_PLAN.md
 * section 4 ("Where a backend endpoint is not ready, mock it"), those
 * three resources are stored in localStorage on this device, shaped
 * exactly like their tables so swapping in real `fetch` calls later
 * only changes the module that owns each resource.
 *
 * Consequences the UI must not hide: this data does not sync, is not
 * shared, and is lost if site data is cleared. Panels show an
 * "On this device" pill while the mock is in place. Never cache API
 * responses here — this store holds only mock-resource records the
 * user created in this browser.
 */

export function mockId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) {
    return crypto.randomUUID();
  }
  return `mock-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

export function readMockList<T>(key: string): T[] {
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed) ? (parsed as T[]) : [];
  } catch {
    return [];
  }
}

export function writeMockList<T>(key: string, items: T[]): void {
  localStorage.setItem(key, JSON.stringify(items));
}
