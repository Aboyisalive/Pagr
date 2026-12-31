// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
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

const user = {
  id: "00000000-0000-4000-8000-000000000001",
  email: "ada@example.com",
  display_name: "Ada",
  ui_language: "en",
  auto_summarize: false,
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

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
  useUiStore.setState({
    consentKinds: [],
    onDeviceDownloaded: false,
    onDeviceModelId: undefined,
    localEndpoint: undefined,
    modelPath: undefined,
  });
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
            voice_capture: false,
            camera_capture: false,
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
          <Routes>
            <Route path="/app/connect" element={<ConnectPage user={user} />} />
            <Route path="/app" element={<p>Notebooks home</p>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Clean floating header (2026-12-31): logo/name + settings and
    // account menus, no old glass pill top bar.
    expect(screen.getByRole("link", { name: "Notebooks" })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Settings" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Account" })).toBeInTheDocument();
    expect(document.querySelector(".pill-nav")).toBeNull();
    await actor.click(screen.getByRole("button", { name: "Settings" }));
    expect(
      screen.queryByRole("menuitem", { name: "Connect a model" }),
    ).not.toBeInTheDocument();
    await actor.click(screen.getByRole("menuitem", { name: /Theme/ }));
    expect(
      screen.getByRole("menuitemradio", { name: /Follow device/ }),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Settings" }));
    // First choice is bring-your-own, then API key, then provider.
    expect(
      screen.getByRole("button", { name: /On this device/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /Bring your own AI/ }),
    ).toHaveAttribute("aria-pressed", "true");
    await actor.click(
      await screen.findByRole("button", { name: /^Provider:/ }),
    );
    await actor.click(screen.getByRole("option", { name: "OpenRouter" }));
    await actor.type(
      screen.getByLabelText("OpenRouter API key"),
      "sk-or-test-key",
    );
    await actor.click(screen.getByRole("button", { name: "Test and connect" }));
    // One-time consent card naming the destination (Phase 11).
    expect(
      await screen.findByRole("dialog", {
        name: /Before you connect OpenRouter/,
      }),
    ).toBeInTheDocument();
    expect(screen.getByText(/sent to OpenRouter/)).toBeInTheDocument();
    const submit = screen.getByRole("button", { name: "Test and connect" });
    await actor.click(screen.getByRole("button", { name: "Continue" }));
    // Continuing hands off to the connect flow: focus is not
    // returned to the submit button behind the dialog.
    expect(submit).not.toHaveFocus();

    const modelDropdown = await screen.findByRole("button", {
      name: /^Model:/,
    });
    expect(modelDropdown).toHaveTextContent(/Free/);
    await actor.click(screen.getByRole("button", { name: "Use this model" }));
    // First connection: straight to notebooks, no banner stop.
    expect(await screen.findByText("Notebooks home")).toBeInTheDocument();

    const posts = calls.filter(
      (c) => c.method === "POST" && c.url.endsWith("/api/v1/connections"),
    );
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0]?.body ?? "{}")).toMatchObject({
      kind: "openrouter",
      provider: "openrouter",
      api_key: "sk-or-test-key",
    });
    const patches = calls.filter((c) => c.method === "PATCH");
    expect(patches).toHaveLength(1);
    expect(JSON.parse(patches[0]?.body ?? "{}")).toMatchObject({
      default_model: "free/model:free",
    });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    // Multi-step userEvent flow; needs headroom under parallel load.
  }, 15000);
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
        <Routes>
          <Route path="/app/connect" element={<ConnectPage user={user} />} />
          <Route path="/app" element={<p>Notebooks home</p>} />
        </Routes>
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
  voice_capture: false,
  camera_capture: false,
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
  it("steps through on-device vs BYO, then sign-in vs API key providers", async () => {
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      return json({ items: [] });
    });
    const actor = userEvent.setup();

    // Provider dropdown lists the supported providers + custom.
    const provider = await screen.findByRole("button", {
      name: "Provider: NVIDIA",
    });
    await actor.click(provider);
    for (const name of [
      "NVIDIA",
      "Google",
      "Meta",
      "OpenAI",
      "OpenRouter",
      "Anthropic",
      "DeepSeek",
      "Custom (OpenAI-compatible endpoint)",
    ]) {
      expect(screen.getByRole("option", { name })).toBeInTheDocument();
    }
    // Regression: browsers ignore autoComplete="off" on password
    // inputs and offered the saved Pagr account password in the
    // API-key field on prod. The key field must opt out properly:
    // "new-password", password-manager ignore attributes, and
    // read-only until focused so nothing fills in on page load.
    const keyField = screen.getByLabelText("NVIDIA API key");
    expect(keyField).toHaveAttribute("autocomplete", "new-password");
    expect(keyField).toHaveAttribute("name", "pagr-provider-api-key");
    expect(keyField).toHaveAttribute("data-1p-ignore", "true");
    expect(keyField).toHaveAttribute("data-lpignore", "true");
    expect(keyField).toHaveAttribute("data-bwignore", "true");
    expect(keyField).toHaveAttribute("readonly");
    await actor.click(keyField);
    expect(keyField).not.toHaveAttribute("readonly");
    expect(await screen.findByText("0 requests today")).toBeInTheDocument();

    // Sign-in is the limited second choice.
    await actor.click(screen.getByRole("button", { name: /Sign in/ }));
    const chatgpt = await screen.findByRole("button", {
      name: "Continue with ChatGPT",
    });
    expect(chatgpt).toBeDisabled();
    expect(screen.getByText("Coming soon")).toBeInTheDocument();
    // Clicking OpenRouter must visibly ask for consent as a modal.
    // Regression: the consent card used to render inline at the top
    // of the page, off-screen from this button, so the click looked
    // like it did nothing on prod.
    await actor.click(
      screen.getByRole("button", { name: "Sign in with OpenRouter" }),
    );
    const consent = await screen.findByRole("dialog", {
      name: /Before you connect OpenRouter/,
    });
    expect(consent).toHaveAttribute("aria-modal", "true");
    expect(screen.getByRole("button", { name: "Continue" })).toHaveFocus();
    expect(document.body.style.overflow).toBe("hidden");
    // Tab is trapped between Continue and Not now.
    await actor.tab();
    expect(screen.getByRole("button", { name: "Not now" })).toHaveFocus();
    await actor.tab();
    expect(screen.getByRole("button", { name: "Continue" })).toHaveFocus();
    await actor.click(screen.getByRole("button", { name: "Not now" }));
    expect(
      screen.queryByRole("dialog", {
        name: /Before you connect OpenRouter/,
      }),
    ).not.toBeInTheDocument();
    // Cancelling returns focus to the sign-in button that asked.
    expect(
      screen.getByRole("button", { name: "Sign in with OpenRouter" }),
    ).toHaveFocus();
    expect(document.body.style.overflow).toBe("");
    expect(
      screen.getByRole("link", { name: "ChatGPT usage settings" }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/only works with a few providers/),
    ).toBeInTheDocument();

    // On-device is the other first choice.
    await actor.click(screen.getByRole("button", { name: /On this device/ }));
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
    await actor.click(
      await screen.findByRole("button", { name: /^Provider:/ }),
    );
    await actor.click(screen.getByRole("option", { name: "Meta" }));
    expect(screen.getByText("Preview")).toBeInTheDocument();
    await actor.type(screen.getByLabelText("Meta API key"), "meta-key-1");
    await actor.click(screen.getByRole("button", { name: "Test and connect" }));
    expect(
      await screen.findByRole("dialog", { name: /Before you connect Meta/ }),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Continue" }));
    expect(
      await screen.findByRole("button", { name: /^Model:/ }),
    ).toHaveTextContent("Muse Spark");
    expect(bodies[0]).toMatchObject({
      kind: "meta",
      provider: "meta",
      api_key: "meta-key-1",
    });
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
    await actor.click(
      await screen.findByText("Advanced — endpoint on your own machine"),
    );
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

  it("connects an NVIDIA key and falls back to a typed model id", async () => {
    const bodies: unknown[] = [];
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      if (request.method === "GET") return json({ items: [] });
      if (request.url.endsWith("/test")) return json({ ok: true, models: [] });
      if (request.method === "PATCH") {
        bodies.push(JSON.parse(await request.text()) as unknown);
        return json({
          ...base,
          id: "00000000-0000-4000-8000-0000000000aa",
          kind: "api_key",
          label: "NVIDIA",
          default_model: "meta/llama-3.3-70b-instruct",
        });
      }
      bodies.push(JSON.parse(await request.text()) as unknown);
      return json(
        {
          ...base,
          id: "00000000-0000-4000-8000-0000000000aa",
          kind: "api_key",
          label: "NVIDIA",
        },
        201,
      );
    });
    const actor = userEvent.setup();
    await actor.type(
      await screen.findByLabelText("NVIDIA API key"),
      "nvapi-test",
    );
    await actor.click(screen.getByRole("button", { name: "Test and connect" }));
    expect(
      await screen.findByRole("dialog", { name: /Before you connect NVIDIA/ }),
    ).toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: "Continue" }));
    expect(
      await screen.findByText(/didn't list any models/),
    ).toBeInTheDocument();
    await actor.type(
      screen.getByLabelText("Or type a model id"),
      "meta/llama-3.3-70b-instruct",
    );
    await actor.click(screen.getByRole("button", { name: "Use typed model" }));
    expect(await screen.findByText("Notebooks home")).toBeInTheDocument();
    expect(bodies[0]).toMatchObject({
      kind: "api_key",
      provider: "nvidia",
      api_key: "nvapi-test",
    });
    expect(bodies[1]).toMatchObject({
      default_model: "meta/llama-3.3-70b-instruct",
    });
  });

  it.each([
    {
      provider: "anthropic",
      label: "Anthropic",
      key: "sk-ant-test",
      model: "claude-test-model",
    },
    {
      provider: "deepseek",
      label: "DeepSeek",
      key: "sk-deepseek-test",
      model: "deepseek-test-model",
    },
  ])(
    "connects a $label key through consent and the model dropdown",
    async ({ provider, label, key, model }) => {
      const bodies: unknown[] = [];
      renderConnect(async (request: Request) => {
        if (request.url.endsWith("/api/v1/config"))
          return json(configComingSoon);
        if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
        if (request.method === "GET") return json({ items: [] });
        if (request.url.endsWith("/test"))
          return json({
            ok: true,
            models: [{ id: model, name: model, free: false }],
          });
        if (request.method === "PATCH") {
          bodies.push(JSON.parse(await request.text()) as unknown);
          return json({
            ...base,
            id: "00000000-0000-4000-8000-0000000000bb",
            kind: "api_key",
            label,
            default_model: model,
          });
        }
        bodies.push(JSON.parse(await request.text()) as unknown);
        return json(
          {
            ...base,
            id: "00000000-0000-4000-8000-0000000000bb",
            kind: "api_key",
            label,
          },
          201,
        );
      });
      const actor = userEvent.setup();
      await actor.click(
        await screen.findByRole("button", { name: /^Provider:/ }),
      );
      await actor.click(screen.getByRole("option", { name: label }));
      await actor.type(screen.getByLabelText(`${label} API key`), key);
      await actor.click(
        screen.getByRole("button", { name: "Test and connect" }),
      );
      expect(
        await screen.findByRole("dialog", {
          name: new RegExp(`Before you connect ${label}`),
        }),
      ).toBeInTheDocument();
      expect(
        screen.getByText(new RegExp(`sent to ${label}`)),
      ).toBeInTheDocument();
      await actor.click(screen.getByRole("button", { name: "Continue" }));
      expect(
        await screen.findByRole("button", { name: /^Model:/ }),
      ).toHaveTextContent(model);
      await actor.click(screen.getByRole("button", { name: "Use this model" }));
      expect(await screen.findByText("Notebooks home")).toBeInTheDocument();
      expect(bodies[0]).toMatchObject({
        kind: "api_key",
        provider,
        api_key: key,
      });
      // No client-chosen host or adapter for a named preset.
      expect(bodies[0]).not.toHaveProperty("base_url");
      expect(bodies[0]).not.toHaveProperty("adapter");
      expect(bodies[1]).toMatchObject({ default_model: model });
    },
    15000,
  );
  it("stays on connect when reconnecting from settings", async () => {
    // A connection already exists, so this is a settings
    // reconnect/add: after picking a model the user stays here
    // with the ready banner instead of being sent to notebooks.
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      if (request.method === "GET")
        return json({
          items: [
            {
              ...base,
              id: "00000000-0000-4000-8000-000000000001",
              default_model: "free/model:free",
            },
          ],
        });
      if (request.url.endsWith("/test"))
        return json({
          ok: true,
          models: [{ id: "nv-model", name: "nv-model", free: false }],
        });
      if (request.method === "PATCH")
        return json({
          ...base,
          id: "00000000-0000-4000-8000-0000000000cc",
          kind: "api_key",
          label: "NVIDIA",
          default_model: "nv-model",
        });
      return json(
        {
          ...base,
          id: "00000000-0000-4000-8000-0000000000cc",
          kind: "api_key",
          label: "NVIDIA",
        },
        201,
      );
    });
    const actor = userEvent.setup();
    await actor.type(
      await screen.findByLabelText("NVIDIA API key"),
      "nvapi-reconnect",
    );
    await actor.click(screen.getByRole("button", { name: "Test and connect" }));
    await actor.click(await screen.findByRole("button", { name: "Continue" }));
    expect(
      await screen.findByRole("button", { name: /^Model:/ }),
    ).toHaveTextContent("nv-model");
    await actor.click(screen.getByRole("button", { name: "Use this model" }));
    expect(await screen.findByText(/nv-model is ready/)).toBeInTheDocument();
    expect(screen.queryByText("Notebooks home")).not.toBeInTheDocument();
  }, 15000);

  it("does not claim no model is connected when on-device is ready", async () => {
    // The panel trusts the cache over the flag, so give it the
    // downloaded fallback weights a real ready device would have.
    vi.stubGlobal("caches", {
      open: async () => ({
        keys: async () => [
          new Request(
            "https://huggingface.co/HuggingFaceTB/SmolLM2-360M-Instruct/resolve/main/onnx/model_q4.onnx",
          ),
        ],
      }),
    });
    useUiStore.setState({
      onDeviceDownloaded: true,
      onDeviceModelId: "wasm:HuggingFaceTB/SmolLM2-360M-Instruct-q4",
      modelPath: "on-device",
    });
    renderConnect(async (request: Request) => {
      if (request.url.endsWith("/api/v1/config")) return json(configComingSoon);
      if (request.url.endsWith("/api/v1/usage/today")) return json(usageZero);
      return json({ items: [] });
    });
    expect(await screen.findByText("0 requests today")).toBeInTheDocument();
    expect(
      screen.queryByText("No model connected yet"),
    ).not.toBeInTheDocument();
  });
});
