// SPDX-License-Identifier: AGPL-3.0-only
import {
  createChat,
  deleteChat,
  streamChatMessage,
  type Citation,
} from "./chat";
import { api, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import { saveClientOutput } from "./clientGeneration";
import type { ProviderConnection } from "./connections";
import { readMockList, writeMockList } from "./mockStore";

/**
 * Outputs API. Saved outputs live on the server now (plan 6.1:
 * POST outputs/client, GET outputs, DELETE outputs/{id}); several
 * versions coexist and `version` counts up per kind. Outputs saved
 * by the earlier F7 mock (localStorage, see mockStore.ts) are merged
 * into the list so nothing a user made disappears; against an older
 * server without the endpoints, saves fall back to that mock and are
 * flagged `mocked`.
 *
 * Connected-model generation runs through the cited chat endpoint in
 * a temporary chat that is deleted afterwards, then saves through
 * outputs/client like on-device generation does.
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

const KEY = "pagr-mock-outputs-v1";

export const outputsQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "outputs"] as const;

function all(): NotebookOutput[] {
  return readMockList<NotebookOutput>(KEY);
}

export async function listOutputs(
  notebookId: string,
): Promise<NotebookOutput[]> {
  const mock = all().filter((o) => o.notebook_id === notebookId);
  let server: NotebookOutput[] = [];
  try {
    const data = unwrap(
      await api.GET("/api/v1/notebooks/{id}/outputs", {
        params: { path: { id: notebookId } },
      }),
    );
    server = data.items.map((o) => ({
      ...o,
      payload: { body: o.payload.body, citations: o.payload.citations ?? [] },
      model: o.model ?? undefined,
    }));
  } catch {
    // Older server without the endpoint: mock list only.
    server = [];
  }
  const serverIds = new Set(server.map((o) => o.id));
  return [...server, ...mock.filter((o) => !serverIds.has(o.id))].sort(
    (a, b) => b.created_at.localeCompare(a.created_at),
  );
}

export async function deleteOutput(id: string): Promise<void> {
  writeMockList(
    KEY,
    all().filter((o) => o.id !== id),
  );
  try {
    unwrap(
      await api.DELETE("/api/v1/outputs/{id}", {
        params: {
          header: { [CSRF_HEADER]: CSRF_VALUE },
          path: { id },
        },
      }),
    );
  } catch {
    // Mock-only output (or older server): local removal already done.
  }
}

const PROMPTS: Record<OutputKind, string> = {
  summary:
    "Write a clear summary of the sources in this notebook. Cover the main ideas in a logical order, keep it tight, and cite the sources with [n] markers.",
  study_guide:
    "Write a study guide from the sources in this notebook: the key concepts with short definitions, how they connect, common traps, and a few practice questions with answers. Cite the sources with [n] markers.",
  faq: "Write a FAQ from the sources in this notebook: the questions a student is most likely to ask, each with a short, direct answer. Cite the sources with [n] markers.",
  briefing:
    "Write a briefing document from the sources in this notebook: what matters most, why it matters, the key evidence, and what to watch or do next. Cite the sources with [n] markers.",
};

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
  const chat = await createChat(input.notebookId);
  let body = "";
  let citations: Citation[] = [];
  try {
    await streamChatMessage(
      chat.id,
      {
        content: PROMPTS[input.kind],
        sourceIds: input.sourceIds,
        connectionId: input.usable.connection.id,
        model: input.usable.model,
      },
      {
        onToken: (text) => {
          body += text;
          input.onToken?.(body);
        },
        onCitations: (items) => {
          citations = items;
        },
        onDone: () => {},
      },
      input.signal,
    );
  } finally {
    // The temporary generation chat is not part of the user's chat
    // history; remove it whether generation succeeded or not.
    await deleteChat(chat.id).catch(() => {});
  }
  if (!body.trim()) throw new Error("Empty generation");

  const { output } = await saveClientOutput({
    notebookId: input.notebookId,
    kind: input.kind,
    title: input.title,
    language: input.language,
    body: body.trim(),
    citations,
    sourceIds: input.sourceIds,
    model: input.usable.model,
  });
  return output;
}
