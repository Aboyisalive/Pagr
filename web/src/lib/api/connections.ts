// SPDX-License-Identifier: AGPL-3.0-only
import {
  api,
  CSRF_HEADER,
  CSRF_VALUE,
  listPageQuery,
  unwrap,
  type ListPageParams,
} from "./client";
import type { components } from "./schema";

export type ProviderConnection = components["schemas"]["ProviderConnection"];
export type ProviderModel = components["schemas"]["ProviderModel"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const connectionsQueryKey = ["connections"] as const;

export async function listConnections(
  page?: ListPageParams,
): Promise<ProviderConnection[]> {
  const data = unwrap(
    await api.GET("/api/v1/connections", {
      params: { query: listPageQuery(page) },
    }),
  );
  return data.items;
}

export async function createOpenRouterConnection(input: {
  apiKey: string;
  defaultModel?: string;
  label?: string;
}): Promise<ProviderConnection> {
  return unwrap(
    await api.POST("/api/v1/connections", {
      params: csrf,
      body: {
        kind: "openrouter",
        api_key: input.apiKey,
        ...(input.defaultModel ? { default_model: input.defaultModel } : {}),
        ...(input.label ? { label: input.label } : {}),
      },
    }),
  );
}

/** Set (or clear, with "") a connection's server-side default model. */
export async function updateConnectionDefaultModel(
  id: string,
  defaultModel: string,
): Promise<ProviderConnection> {
  return unwrap(
    await api.PATCH("/api/v1/connections/{id}", {
      params: { ...csrf, path: { id } },
      body: { default_model: defaultModel },
    }),
  );
}

export async function deleteConnection(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/connections/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}

export async function testConnection(
  id: string,
): Promise<{ ok: boolean; models: ProviderModel[] }> {
  return unwrap(
    await api.POST("/api/v1/connections/{id}/test", {
      params: { ...csrf, path: { id } },
    }),
  );
}

export async function listConnectionModels(
  id: string,
  page?: ListPageParams,
): Promise<ProviderModel[]> {
  const data = unwrap(
    await api.GET("/api/v1/connections/{id}/models", {
      params: { path: { id }, query: listPageQuery(page) },
    }),
  );
  return data.items;
}

/**
 * A connection is usable for chat when it is active and a model is
 * known: its server-side default_model, or the model picked on this
 * device (sent explicitly with each chat message; picking also
 * PATCHes default_model so other devices agree).
 */
export function usableConnection(
  connections: ProviderConnection[] | undefined,
  selected: { connectionId?: string; model?: string },
): { connection: ProviderConnection; model: string } | undefined {
  if (!connections) return undefined;
  const active = connections.filter((c) => c.status === "active");
  const preferred = active.find((c) => c.id === selected.connectionId);
  if (preferred) {
    const model = selected.model || preferred.default_model || undefined;
    if (model) return { connection: preferred, model };
  }
  for (const connection of active) {
    if (connection.default_model) {
      return { connection, model: connection.default_model };
    }
  }
  return undefined;
}

export type ConnectionKind = ProviderConnection["kind"];
export type KeyConnectionKind = "openrouter" | "meta" | "api_key";

/**
 * API-key provider dropdown (Phase 11 provider selector). The client
 * sends only the preset id; the server pins the base URL for named
 * providers, so no host is ever chosen here. Adding a provider later
 * is one entry here plus one server preset. "custom" is the advanced
 * OpenAI-compatible endpoint with a client-supplied base URL.
 */
export const providerPresets = [
  { id: "nvidia", label: "NVIDIA", kind: "api_key" },
  { id: "google", label: "Google", kind: "api_key" },
  { id: "meta", label: "Meta", kind: "meta" },
  { id: "openai", label: "OpenAI", kind: "api_key" },
  { id: "openrouter", label: "OpenRouter", kind: "openrouter" },
  { id: "anthropic", label: "Anthropic", kind: "api_key" },
  { id: "deepseek", label: "DeepSeek", kind: "api_key" },
  { id: "groq", label: "Groq", kind: "api_key" },
  { id: "custom", label: "Custom", kind: "api_key" },
] as const;

export type ProviderPresetId = (typeof providerPresets)[number]["id"];

export function providerPreset(id: ProviderPresetId) {
  return (
    providerPresets.find((preset) => preset.id === id) ?? providerPresets[0]
  );
}
export type ConnectionAdapter = ProviderConnection["adapter"];
export type UsageToday = components["schemas"]["UsageTodayResponse"];

export const usageQueryKey = ["usage", "today"] as const;

/**
 * Create a pasted-key connection (OpenRouter, Meta, or an Advanced
 * personal key). The key is stored encrypted server-side and never
 * returned. Local endpoints are browser-side and never come here.
 */
export async function createKeyConnection(input: {
  kind: KeyConnectionKind;
  provider?: ProviderPresetId;
  apiKey: string;
  adapter?: ConnectionAdapter;
  baseUrl?: string;
  defaultModel?: string;
  label?: string;
}): Promise<ProviderConnection> {
  return unwrap(
    await api.POST("/api/v1/connections", {
      params: csrf,
      body: {
        kind: input.kind,
        ...(input.provider ? { provider: input.provider } : {}),
        api_key: input.apiKey,
        ...(input.adapter ? { adapter: input.adapter } : {}),
        ...(input.baseUrl ? { base_url: input.baseUrl } : {}),
        ...(input.defaultModel ? { default_model: input.defaultModel } : {}),
        ...(input.label ? { label: input.label } : {}),
      },
    }),
  );
}

export async function fetchUsageToday(): Promise<UsageToday> {
  return unwrap(await api.GET("/api/v1/usage/today"));
}

/**
 * Sign-in flows are top-level browser navigations: the start endpoint
 * 302s to the provider, which redirects back to the app shim route
 * (/settings/connections/<provider>) or the server callback, which
 * then redirects to the same shim with ?connected / ?connection_error.
 * A fetch cannot follow that cross-origin consent redirect.
 */
export function openRouterSignInUrl(): string {
  return "/api/v1/connections/openrouter/start";
}

export function chatGptSignInUrl(connectionId?: string): string {
  return connectionId
    ? `/api/v1/connections/chatgpt/start?connection_id=${encodeURIComponent(connectionId)}`
    : "/api/v1/connections/chatgpt/start";
}

export type OAuthProvider = "openrouter" | "chatgpt";

/**
 * Forward provider callback params (code + state, …) from the app
 * shim route to the server callback in JSON mode. The verifier never
 * leaves the server; the code transits this URL by design of the
 * frontend-callback deployment.
 */
export async function completeOAuthCallback(
  provider: OAuthProvider,
  params: URLSearchParams,
): Promise<ProviderConnection> {
  const response = await fetch(
    `/api/v1/connections/${provider}/callback?${params.toString()}`,
    {
      credentials: "include",
      headers: { accept: "application/json" },
    },
  );
  const body: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    throw new Error(
      body && typeof body === "object" && "detail" in body
        ? String((body as { detail: unknown }).detail)
        : `Sign-in failed (${response.status})`,
    );
  }
  return body as ProviderConnection;
}
