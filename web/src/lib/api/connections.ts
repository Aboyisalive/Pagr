// SPDX-License-Identifier: AGPL-3.0-only
import { api, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import type { components } from "./schema";

export type ProviderConnection = components["schemas"]["ProviderConnection"];
export type ProviderModel = components["schemas"]["ProviderModel"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const connectionsQueryKey = ["connections"] as const;

export async function listConnections(): Promise<ProviderConnection[]> {
  const data = unwrap(await api.GET("/api/v1/connections"));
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
): Promise<ProviderModel[]> {
  const data = unwrap(
    await api.GET("/api/v1/connections/{id}/models", {
      params: { path: { id } },
    }),
  );
  return data.items;
}

/**
 * A connection is usable for chat when it is active and a model is
 * known: its server-side default_model, or the model picked on this
 * device (the API has no PATCH to set default_model after creation,
 * so picking a model for an existing connection is stored locally
 * and sent explicitly with each chat message).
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
