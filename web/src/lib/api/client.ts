// SPDX-License-Identifier: AGPL-3.0-only
import createClient, { type Middleware } from "openapi-fetch";

import type { components, paths } from "./schema";

export type User = components["schemas"]["User"];
export type Problem = components["schemas"]["Problem"];

/** Header the API requires on every mutating request (any value). */
export const CSRF_HEADER = "X-Pagr-CSRF";
export const CSRF_VALUE = "1";

const SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

export function isMutatingMethod(method: string): boolean {
  return !SAFE_METHODS.has(method.toUpperCase());
}

/**
 * Adds X-Pagr-CSRF to mutating requests. The browser sends Origin
 * itself; together with the session cookie (credentials: "include")
 * that is what the API's CSRF check expects.
 */
export const csrfMiddleware: Middleware = {
  onRequest({ request }) {
    if (isMutatingMethod(request.method)) {
      request.headers.set(CSRF_HEADER, CSRF_VALUE);
    }
    return request;
  },
};

/** An RFC 7807 problem-details error returned by the API. */
export class ApiProblemError extends Error {
  readonly status: number;
  readonly problem: Problem | undefined;

  constructor(status: number, problem: Problem | undefined) {
    super(problem?.detail ?? problem?.title ?? `Request failed (${status})`);
    this.name = "ApiProblemError";
    this.status = status;
    this.problem = problem;
  }
}

/**
 * Typed API client generated from api/openapi.yaml
 * (`npm run generate:api`). Same-origin by default: in dev, Vite
 * proxies /api to the backend; in production the API is same-origin.
 * Session cookie auth, so credentials are always included.
 */
export const api = createClient<paths>({
  // Same-origin absolute base (relative URLs are invalid for Request
  // outside a browser document, e.g. in tests).
  baseUrl: typeof window === "undefined" ? "" : window.location.origin,
  credentials: "include",
  // Resolve fetch at call time, not client-creation time, so tests can
  // stub global fetch after importing this module.
  fetch: (request: Request) => globalThis.fetch(request),
});
api.use(csrfMiddleware);

/** List pagination (Phase 12): the API defaults pages to 200 (max 500). */
export interface ListPageParams {
  limit?: number;
  offset?: number;
}

export const DEFAULT_LIST_LIMIT = 200;

export function listPageQuery(page?: ListPageParams): {
  limit: number;
  offset: number;
} {
  return {
    limit: page?.limit ?? DEFAULT_LIST_LIMIT,
    offset: page?.offset ?? 0,
  };
}

/** Unwrap an openapi-fetch result, throwing ApiProblemError on error. */
export function unwrap<T>(result: {
  data?: T;
  error?: Problem;
  response: Response;
}): T {
  if (result.error !== undefined || !result.response.ok) {
    throw new ApiProblemError(result.response.status, result.error);
  }
  return result.data as T;
}
