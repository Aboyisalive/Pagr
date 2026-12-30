// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { useUiStore } from "@/store/ui";
import { ModelPicker } from "./ModelPicker";

afterEach(() => {
  vi.unstubAllGlobals();
  useUiStore.setState({
    notebookModels: {},
    onDeviceDownloaded: false,
    onDeviceModelId: undefined,
    localEndpoint: undefined,
    modelPath: undefined,
  });
});

const usable = {
  connection: {
    id: "00000000-0000-4000-8000-000000000001",
    kind: "openrouter",
    adapter: "openai_chat",
    label: "OpenRouter",
    status: "active",
    default_model: "free/model:free",
    credential_last4: "wxyz",
    created_at: "2026-12-27T00:00:00Z",
    updated_at: "2026-12-27T00:00:00Z",
  },
  model: "free/model:free",
} as never;

describe("model picker (Phase 11)", () => {
  it("searches models, shows free badge and This device, remembers per notebook", async () => {
    useUiStore.setState({
      onDeviceDownloaded: true,
      onDeviceModelId: "small-model",
    });
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const body = request.url.split("?")[0].endsWith("/models")
          ? {
              items: [
                {
                  id: "free/model:free",
                  name: "Free Model",
                  free: true,
                  context_length: 1,
                },
                {
                  id: "paid/model",
                  name: "Paid Model",
                  free: false,
                  context_length: 1,
                },
              ],
            }
          : { items: [] };
        return new Response(JSON.stringify(body), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }),
    );
    const actor = userEvent.setup();
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <ModelPicker notebookId="nb-1" usable={usable} />
      </QueryClientProvider>,
    );
    await actor.click(
      screen.getByRole("button", { name: "Choose how PaGR answers" }),
    );
    expect(
      await screen.findByRole("button", { name: /This device/ }),
    ).toBeInTheDocument();
    expect(await screen.findByText("Free")).toBeInTheDocument();
    await actor.type(screen.getByLabelText("Search models"), "paid");
    expect(screen.queryByText("Free Model")).not.toBeInTheDocument();
    await actor.click(screen.getByRole("button", { name: /Paid Model/ }));
    expect(useUiStore.getState().notebookModels["nb-1"]).toMatchObject({
      model: "paid/model",
      path: "connection",
    });
  });
});
