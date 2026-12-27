// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import { CSRF_HEADER, csrfMiddleware, isMutatingMethod } from "./client";

async function runMiddleware(request: Request): Promise<Request> {
  const result = await csrfMiddleware.onRequest?.({
    request,
    schemaPath: "/api/v1/auth/login",
    params: {},
    // Only `request` is read by the middleware under test.
    options: {} as never,
    id: "test",
  });
  return (result as Request | undefined) ?? request;
}

describe("csrfMiddleware", () => {
  it("adds X-Pagr-CSRF to mutating requests", async () => {
    const request = await runMiddleware(
      new Request("http://localhost/api/v1/auth/login", { method: "POST" }),
    );
    expect(request.headers.get(CSRF_HEADER)).toBeTruthy();
  });

  it("leaves safe requests alone", async () => {
    const request = await runMiddleware(
      new Request("http://localhost/api/v1/me", { method: "GET" }),
    );
    expect(request.headers.get(CSRF_HEADER)).toBeNull();
  });

  it("classifies methods", () => {
    expect(isMutatingMethod("POST")).toBe(true);
    expect(isMutatingMethod("patch")).toBe(true);
    expect(isMutatingMethod("DELETE")).toBe(true);
    expect(isMutatingMethod("GET")).toBe(false);
    expect(isMutatingMethod("HEAD")).toBe(false);
  });
});
