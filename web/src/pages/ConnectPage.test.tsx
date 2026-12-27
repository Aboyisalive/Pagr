// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { ConnectPage } from "./ConnectPage";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const base = {
  kind: "openrouter",
  adapter: "openai_chat",
  label: "OpenRouter",
  status: "active",
  credential_last4: "wxyz",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

afterEach(() => vi.unstubAllGlobals());

describe("connect a model (F3)", () => {
  it("pastes a key, tests it, and picks a model as the default", async () => {
    const calls: { method: string; url: string; body?: string }[] = [];
    let created = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        calls.push({
          method: request.method,
          url: request.url,
          body:
            request.method === "GET" || request.method === "DELETE"
              ? undefined
              : await request.text(),
        });
        if (request.method === "GET") return json({ items: [] });
        if (request.url.endsWith("/test")) {
          return json({
            ok: true,
            models: [
              {
                id: "free/model:free",
                name: "Free Model",
                free: true,
                context_length: 128000,
              },
            ],
          });
        }
        if (request.method === "DELETE") {
          return new Response(null, { status: 204 });
        }
        created += 1;
        return json(
          {
            ...base,
            id: `00000000-0000-4000-8000-00000000000${created}`,
            default_model: created > 1 ? "free/model:free" : null,
          },
          201,
        );
      }),
    );
    const actor = userEvent.setup();
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/app/connect"]}>
          <ConnectPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await actor.type(
      await screen.findByLabelText("OpenRouter API key"),
      "sk-or-test-key",
    );
    await actor.click(
      screen.getByRole("button", { name: "Test and connect" }),
    );

    await actor.click(
      await screen.findByRole("button", { name: "Use Free Model" }),
    );
    expect(
      await screen.findByText(/free\/model:free is ready/),
    ).toBeInTheDocument();

    const posts = calls.filter(
      (c) => c.method === "POST" && c.url.endsWith("/api/v1/connections"),
    );
    expect(posts).toHaveLength(2);
    expect(JSON.parse(posts[0]?.body ?? "{}")).toMatchObject({
      kind: "openrouter",
      api_key: "sk-or-test-key",
    });
    expect(JSON.parse(posts[1]?.body ?? "{}")).toMatchObject({
      default_model: "free/model:free",
    });
    expect(calls.some((c) => c.method === "DELETE")).toBe(true);
  });
});
