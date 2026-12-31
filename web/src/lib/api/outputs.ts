// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "./chat";
import {
  api,
  CSRF_HEADER,
  CSRF_VALUE,
  listPageQuery,
  unwrap,
  type ListPageParams,
} from "./client";
import type { ProviderConnection } from "./connections";

/**
 * Outputs API (Phase 10). Connected-model generation is a server
 * job: POST /notebooks/{id}/outputs validates and queues a
 * GenerateOutput job on the caller's connection and returns the
 * queued output (202); the panel polls the list for
 * queued/running/ready/failed. Regenerate queues a new version
 * linked by title+kind; retry re-queues a failed row. On-device
 * generation still saves through outputs/client (clientGeneration).
 */

export type OutputKind =
  | "summary"
  | "study_guide"
  | "faq"
  | "briefing"
  | "flashcards"
  | "quiz";

/** Markdown kinds; flashcards/quiz are structured study items. */
export type MarkdownOutputKind = Exclude<OutputKind, "flashcards" | "quiz">;

export interface NotebookOutput {
  id: string;
  notebook_id: string;
  kind: OutputKind;
  title: string;
  language: string;
  focus: string;
  item_count: number;
  difficulty: string;
  error?: string;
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
  focus: string;
  item_count?: number;
  difficulty?: string;
  error?: string | null;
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
    item_count: row.item_count ?? 0,
    difficulty: row.difficulty ?? "",
    payload: { body: row.payload.body, citations: row.payload.citations ?? [] },
    model: row.model ?? undefined,
    error: row.error ?? undefined,
  };
}

export async function listOutputs(
  notebookId: string,
  page?: ListPageParams,
): Promise<NotebookOutput[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/outputs", {
      params: { path: { id: notebookId }, query: listPageQuery(page) },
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
 * Queue server-side generation. Returns the queued output; the
 * worker flips it running -> ready/failed and the panel polls.
 * Language omitted means the notebook default.
 */
export async function generateOutput(input: {
  notebookId: string;
  kind: OutputKind;
  title: string;
  language?: string;
  focus?: string;
  sourceIds: string[];
  usable: { connection: ProviderConnection; model: string };
  /** Flashcards/quiz only (Stage 2). */
  itemCount?: number;
  difficulty?: "easy" | "medium" | "hard";
}): Promise<NotebookOutput> {
  const saved = unwrap(
    await api.POST("/api/v1/notebooks/{id}/outputs", {
      params: { ...csrf, path: { id: input.notebookId } },
      body: {
        kind: input.kind,
        title: input.title,
        ...(input.language ? { language: input.language } : {}),
        ...(input.focus ? { focus: input.focus } : {}),
        source_ids: input.sourceIds,
        ...(input.itemCount ? { item_count: input.itemCount } : {}),
        ...(input.difficulty ? { difficulty: input.difficulty } : {}),
        connection_id: input.usable.connection.id,
        model: input.usable.model,
      },
    }),
  );
  return toNotebookOutput(saved);
}

/** Regenerate as a new queued version (original kept). */
export async function regenerateOutput(
  id: string,
  usable?: { connection: ProviderConnection; model: string },
  overrides?: { language?: string; focus?: string },
): Promise<NotebookOutput> {
  const saved = unwrap(
    await api.POST("/api/v1/outputs/{id}/regenerate", {
      params: { ...csrf, path: { id } },
      body: {
        ...(usable
          ? { connection_id: usable.connection.id, model: usable.model }
          : {}),
        ...(overrides?.language ? { language: overrides.language } : {}),
        ...(overrides?.focus !== undefined ? { focus: overrides.focus } : {}),
      },
    }),
  );
  return toNotebookOutput(saved);
}

/** Retry a failed output: same row back to queued. */
export async function retryOutput(
  id: string,
  usable?: { connection: ProviderConnection; model: string },
): Promise<NotebookOutput> {
  const saved = unwrap(
    await api.POST("/api/v1/outputs/{id}/retry", {
      params: { ...csrf, path: { id } },
      body: usable
        ? { connection_id: usable.connection.id, model: usable.model }
        : {},
    }),
  );
  return toNotebookOutput(saved);
}
