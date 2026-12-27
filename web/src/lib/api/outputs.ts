// SPDX-License-Identifier: AGPL-3.0-only
import {
  createChat,
  deleteChat,
  streamChatMessage,
  type Citation,
} from "./chat";
import type { ProviderConnection } from "./connections";
import { mockId, readMockList, writeMockList } from "./mockStore";

/**
 * Outputs API — MOCK persistence (see mockStore.ts). There is no
 * outputs endpoint in api/openapi.yaml yet; records mirror the
 * `outputs` table (migration 0005): id, notebook_id, kind, title,
 * language, payload, source_ids, model, version, status, timestamps.
 * Several versions coexist: generating never replaces an old output,
 * `version` counts up per kind.
 *
 * Generation itself is real: it runs through the cited chat endpoint
 * (POST /chats/{id}/messages) on the user's connected model, in a
 * temporary chat that is deleted afterwards, so answers are grounded
 * in the notebook's sources with citations. When a dedicated
 * generation endpoint lands, only `generateOutput` changes.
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
  return all()
    .filter((o) => o.notebook_id === notebookId)
    .sort((a, b) => b.created_at.localeCompare(a.created_at));
}

export async function deleteOutput(id: string): Promise<void> {
  writeMockList(
    KEY,
    all().filter((o) => o.id !== id),
  );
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

  const now = new Date().toISOString();
  const version =
    all().filter(
      (o) => o.notebook_id === input.notebookId && o.kind === input.kind,
    ).length + 1;
  const output: NotebookOutput = {
    id: mockId(),
    notebook_id: input.notebookId,
    kind: input.kind,
    title: input.title,
    language: input.language ?? "en",
    payload: { body: body.trim(), citations },
    source_ids: input.sourceIds,
    model: input.usable.model,
    version,
    status: "ready",
    created_at: now,
    updated_at: now,
  };
  writeMockList(KEY, [output, ...all()]);
  return output;
}
