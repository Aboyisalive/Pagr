// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "./chat";
import { api, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import type { ProviderConnection } from "./connections";

/**
 * Outputs API (Phase 7). Connected-model generation is server-side
 * now: POST /notebooks/{id}/outputs builds cited context, calls the
 * caller's connection, and persists a new version;
 * POST /outputs/{id}/regenerate makes the next version. On-device
 * generation still saves through outputs/client (clientGeneration).
 * No localStorage mock remains.
 */

export type OutputKind = "summary" | "study_guide" | "faq" | "briefing";

export interface NotebookOutput {
  id: string;
  notebook_id: string;
  kind: OutputKind;
  title: string;
  language: string;
  payload: { body: string; citations: Citation[] };
  source_ids: string[];
  model?: string;
  version: number;
  status: "queued" | "running" | "ready" | "failed";
  created_at: string;
  updated_at: string;
}

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const outputsQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "outputs"] as const;

type ServerOutput = {
  id: string;
  notebook_id: string;
  kind: OutputKind;
  title: string;
  language: string;
  payload: { body: string; citations?: Citation[] };
  source_ids: string[];
  model?: string | null;
  version: number;
  status: NotebookOutput["status"];
  created_at: string;
  updated_at: string;
};

export function toNotebookOutput(row: ServerOutput): NotebookOutput {
  return {
    ...row,
    payload: { body: row.payload.body, citations: row.payload.citations ?? [] },
    model: row.model ?? undefined,
  };
}

export async function listOutputs(
  notebookId: string,
): Promise<NotebookOutput[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/outputs", {
      params: { path: { id: notebookId } },
    }),
  );
  return data.items.map(toNotebookOutput);
}

export async function deleteOutput(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/outputs/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}

/**
 * Server-side generation. There is no token stream on this path
 * (one provider Complete call), so onToken fires once with the
 * finished body; the panel's generating state covers the wait.
 * `signal` aborts the fetch; the server request context cancels
 * with it.
 */
export async function generateOutput(input: {
  notebookId: string;
  kind: OutputKind;
  title: string;
  language?: string;
  sourceIds: string[];
  usable: { connection: ProviderConnection; model: string };
  onToken?: (text: string) => void;
  signal: AbortSignal;
}): Promise<NotebookOutput> {
  const saved = unwrap(
    await api.POST("/api/v1/notebooks/{id}/outputs", {
      params: { ...csrf, path: { id: input.notebookId } },
      body: {
        kind: input.kind,
        title: input.title,
        language: input.language ?? "en",
        source_ids: input.sourceIds,
        connection_id: input.usable.connection.id,
        model: input.usable.model,
      },
      signal: input.signal,
    }),
  );
  const output = toNotebookOutput(saved);
  input.onToken?.(output.payload.body);
  return output;
}

/** Regenerate as a new version (original kept), server-side. */
export async function regenerateOutput(
  id: string,
  usable?: { connection: ProviderConnection; model: string },
): Promise<NotebookOutput> {
  const saved = unwrap(
    await api.POST("/api/v1/outputs/{id}/regenerate", {
      params: { ...csrf, path: { id } },
      body: usable
        ? { connection_id: usable.connection.id, model: usable.model }
        : {},
    }),
  );
  return toNotebookOutput(saved);
}
