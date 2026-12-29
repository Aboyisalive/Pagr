// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { useUiStore } from "@/store/ui";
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

afterEach(() => {
  vi.unstubAllGlobals();
  useUiStore.setState({ consentKinds: [] });
});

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
        if (request.url.endsWith("/api/v1/usage/today")) {
          return json({
            day: "2026-12-27",
            calls: 3,
            ok_calls: 2,
            error_calls: 1,
            tokens_in: 1200,
            tokens_out: 300,
          });
        }
        if (request.url.endsWith("/api/v1/config")) {
          return json({
            chatgpt_sign_in: "coming_soon",
            openrouter_sign_in: true,
            meta: "preview",
            on_device: true,
            advanced_endpoints: true,
          });
        }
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
        if (request.method === "PATCH") {
          return json({
            ...base,
            id: "00000000-0000-4000-8000-000000000001",
            default_model: "free/model:free",
          });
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
      screen.getAllByRole("button", {
        name: "Test and connect",
      })[0] as HTMLElement,
    );
    // One-time consent card naming the destination (Phase 11).
    expect(
      await screen.findByRole("dialog", {
        name: /Before you connect OpenRouter/,
      }),
    ).toBeInTheDocument();
    expect(screen.getByText(/sent to OpenRouter/)).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Continue" }));

    await actor.click(
      await screen.findByRole("button", { name: "Use Free Model" }),
    );
    expect(
      await screen.findByText(/free\/model:free is ready/),
    ).toBeInTheDocument();

    const posts = calls.filter(
      (c) => c.method === "POST" && c.url.endsWith("/api/v1/connections"),
    );
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0]?.body ?? "{}")).toMatchObject({
      kind: "openrouter",
      api_key: "sk-or-test-key",
    });
    const patches = calls.filter((c) => c.method === "PATCH");
    expect(patches).toHaveLength(1);
    expect(JSON.parse(patches[0]?.body ?? "{}")).toMatchObject({
      default_model: "free/model:free",
    });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
  });
});

function renderConnect(fetchImpl: (request: Request) => Promise<Response>) {
  vi.stubGlobal("fetch", vi.fn(fetchImpl));
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/app/connect"]}>
        <ConnectPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const configComingSoon = {
  chatgpt_sign_in: "coming_soon",
  openrouter_sign_in: true,
  meta: "preview",
  on_device: true,
  advanced_endpoints: true,
};
const usageZero = {
  day: "2026-12-27",
  calls: 0,
  ok_calls: 0,
  error_calls: 0,
  tokens_in: 0,
  tokens_out: 0,
};

describe("launch paths (F8)", () => {
  it("shows ChatGPT coming soon, OpenRouter sign-in, Meta preview, usage and the exact on-device copy", async () => {
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      return json({ items: [] });
    });

    const chatgpt = await screen.findByRole("button", {
      name: "Continue with ChatGPT",
    });
    expect(chatgpt).toBeDisabled();
    expect(screen.getByText("Coming soon")).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Sign in with OpenRouter" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "ChatGPT usage settings" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Preview")).toBeInTheDocument();
    expect(screen.getByLabelText("Meta API key")).toBeInTheDocument();
    expect(await screen.findByText("0 requests today")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Runs on your phone or computer. No AI account needed. No cost. Answers are simpler.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/local model/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/works offline/i)).not.toBeInTheDocument();
  });

  it("connects a Meta key through the same test-and-pick flow", async () => {
    const bodies: unknown[] = [];
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      if (request.method === "GET") return json({ items: [] });
      if (request.url.endsWith("/test")) {
        return json({
          ok: true,
          models: [
            {
              id: "muse-spark-1.1",
              name: "Muse Spark",
              free: false,
              context_length: 128000,
            },
          ],
        });
      }
      if (request.method === "DELETE")
        return new Response(null, { status: 204 });
      bodies.push(JSON.parse(await request.text()) as unknown);
      return json(
        {
          ...base,
          id: "00000000-0000-4000-8000-000000000009",
          kind: "meta",
          label: "Meta",
        },
        201,
      );
    });
    const actor = userEvent.setup();
    await actor.type(
      await screen.findByLabelText("Meta API key"),
      "meta-key-1",
    );
    const buttons = screen.getAllByRole("button", { name: "Test and connect" });
    await actor.click(buttons[1] as HTMLElement);
    expect(
      await screen.findByRole("dialog", { name: /Before you connect Meta/ }),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Continue" }));
    expect(
      await screen.findByRole("button", { name: "Use Muse Spark" }),
    ).toBeInTheDocument();
    expect(bodies[0]).toMatchObject({ kind: "meta", api_key: "meta-key-1" });
  });

  it("saves a local endpoint after testing it from the browser", async () => {
    const seen: string[] = [];
    renderConnect(async (request: Request) => {
      const url = typeof request === "string" ? request : request.url;
      seen.push(url);
      if (url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (url.endsWith("/api/v1/usage/today")) return json(usageZero);
      if (url.includes("localhost:11434")) {
        return json({ data: [{ id: "llama3.2" }] });
      }
      return json({ items: [] });
    });
    const actor = userEvent.setup();
    await actor.click(await screen.findByRole("button", { name: /Advanced/ }));
    await actor.type(
      screen.getByLabelText("Endpoint URL"),
      "http://localhost:11434",
    );
    await actor.type(screen.getByLabelText("Model"), "llama3.2");
    await actor.click(screen.getByRole("button", { name: "Test and save" }));
    expect(
      await screen.findByText(
        /llama3\.2 at http:\/\/localhost:11434\/v1 is ready/,
      ),
    ).toBeInTheDocument();
    expect(seen.some((u) => u === "http://localhost:11434/v1/models")).toBe(
      true,
    );
  });

  it("sets a connection as default and toggles auto-summarize (Phase 11)", async () => {
    const patches: { url: string; body: string }[] = [];
    let autoSummarize = false;
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      if (request.url.endsWith("/api/v1/me")) {
        if (request.method === "PATCH") {
          const body = await request.text();
          patches.push({ url: request.url, body });
          autoSummarize = JSON.parse(body).auto_summarize;
        }
        return json({
          id: "00000000-0000-4000-8000-0000000000aa",
          email: "a@example.com",
          display_name: "A",
          ui_language: "en",
          auto_summarize: autoSummarize,
          created_at: "2026-12-27T00:00:00Z",
          updated_at: "2026-12-27T00:00:00Z",
        });
      }
      return json({
        items: [
          {
            ...base,
            id: "00000000-0000-4000-8000-000000000001",
            default_model: "free/model:free",
          },
          {
            ...base,
            id: "00000000-0000-4000-8000-000000000002",
            label: "Second",
            default_model: "other/model",
          },
        ],
      });
    });
    const actor = userEvent.setup();
    const setDefaults = await screen.findAllByRole("button", {
      name: "Set as default",
    });
    await actor.click(setDefaults[0] as HTMLElement);
    expect(await screen.findByText("Default")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Reconnect" }).length).toBe(2);

    expect(
      await screen.findByText(/one request on your connection/),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Off" }));
    expect(
      await screen.findByRole("button", { name: "On" }),
    ).toBeInTheDocument();
    expect(patches).toHaveLength(1);
    expect(JSON.parse(patches[0]?.body ?? "{}")).toMatchObject({
      auto_summarize: true,
    });
  });
});
