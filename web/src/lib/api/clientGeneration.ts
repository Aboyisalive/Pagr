// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "./chat";
import { api, ApiProblemError, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import { mockId, readMockList, writeMockList } from "./mockStore";
import type { NotebookOutput, OutputKind } from "./outputs";
import type { components } from "./schema";

/**
 * Saving on-device work (plan 6.1). The endpoints exist in this
 * repo's backend; against an older server (404) each save falls back
 * to a clearly-flagged on-device mock (`mocked: true`) so the work
 * is never silently lost, and the UI can show its "On this device"
 * pill. No provider is called by any of these.
 */
const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export type GenerationContext = components["schemas"]["GenerationContext"];
export type GenerationSection = components["schemas"]["GenerationSection"];
export type RetrieveResponse = components["schemas"]["RetrieveResponse"];

function isMissingEndpoint(err: unknown): boolean {
  return err instanceof ApiProblemError && err.status === 404;
}

export async function retrieveForDevice(input: {
  notebookId: string;
  query: string;
  sourceIds?: string[];
  selection?: { text: string; source_id?: string };
}): Promise<RetrieveResponse> {
  return unwrap(
    await api.POST("/api/v1/notebooks/{id}/retrieve", {
      params: { ...csrf, path: { id: input.notebookId } },
      body: {
        query: input.query.slice(0, 2000),
        on_device: true,
        limit: 4,
        ...(input.sourceIds && input.sourceIds.length > 0
          ? { source_ids: input.sourceIds }
          : {}),
        ...(input.selection ? { selection: input.selection } : {}),
      },
    }),
  );
}

export async function fetchGenerationContext(input: {
  notebookId: string;
  sourceIds?: string[];
  maxTokens?: number;
}): Promise<GenerationContext> {
  return unwrap(
    await api.GET("/api/v1/notebooks/{id}/generation-context", {
      params: {
        path: { id: input.notebookId },
        query: {
          ...(input.sourceIds && input.sourceIds.length > 0
            ? { source_ids: input.sourceIds.join(",") }
            : {}),
          ...(input.maxTokens ? { max_tokens: input.maxTokens } : {}),
        },
      },
    }),
  );
}

export async function saveClientMessage(input: {
  chatId: string;
  userContent: string;
  assistantContent: string;
  citations: Citation[];
  model: string;
  selection?: { text: string; source_id?: string };
}): Promise<{ mocked: boolean }> {
  try {
    unwrap(
      await api.POST("/api/v1/chats/{id}/messages/client", {
        params: { ...csrf, path: { id: input.chatId } },
        body: {
          user_content: input.userContent,
          assistant_content: input.assistantContent,
          citations: input.citations.map((c) => ({
            n: c.n,
            chunk_id: c.chunk_id,
            source_id: c.source_id,
          })),
          model: input.model,
          ...(input.selection ? { selection: input.selection } : {}),
        },
      }),
    );
    return { mocked: false };
  } catch (err) {
    if (isMissingEndpoint(err)) return { mocked: true };
    throw err;
  }
}

const MOCK_OUTPUTS_KEY = "pagr-mock-outputs-v1";

export async function saveClientOutput(input: {
  notebookId: string;
  kind: OutputKind;
  title: string;
  language?: string;
  body: string;
  citations: Citation[];
  sourceIds: string[];
  model: string;
}): Promise<{ output: NotebookOutput; mocked: boolean }> {
  try {
    const saved = unwrap(
      await api.POST("/api/v1/notebooks/{id}/outputs/client", {
        params: { ...csrf, path: { id: input.notebookId } },
        body: {
          kind: input.kind,
          title: input.title,
          language: input.language ?? "en",
          payload: { body: input.body, citations: input.citations },
          source_ids: input.sourceIds,
          model: input.model,
        },
      }),
    );
    return {
      mocked: false,
      output: {
        ...saved,
        payload: {
          body: saved.payload.body,
          citations: saved.payload.citations ?? [],
        },
        model: saved.model ?? undefined,
      },
    };
  } catch (err) {
    if (!isMissingEndpoint(err)) throw err;
    // MOCK fallback: same store the F7 outputs mock uses.
    const existing = readMockList<NotebookOutput>(MOCK_OUTPUTS_KEY);
    const now = new Date().toISOString();
    const output: NotebookOutput = {
      id: mockId(),
      notebook_id: input.notebookId,
      kind: input.kind,
      title: input.title,
      language: input.language ?? "en",
      payload: { body: input.body, citations: input.citations },
      source_ids: input.sourceIds,
      model: input.model,
      version:
        existing.filter(
          (o) => o.notebook_id === input.notebookId && o.kind === input.kind,
        ).length + 1,
      status: "ready",
      created_at: now,
      updated_at: now,
    };
    writeMockList(MOCK_OUTPUTS_KEY, [output, ...existing]);
    return { output, mocked: true };
  }
}

export interface MockSummary {
  source_id: string;
  summary: string;
  key_topics: string[];
  model: string;
}

const MOCK_SUMMARIES_KEY = "pagr-mock-summaries-v1";

export function mockSummaryFor(sourceId: string): MockSummary | undefined {
  return readMockList<MockSummary>(MOCK_SUMMARIES_KEY).find(
    (s) => s.source_id === sourceId,
  );
}

export async function saveClientSummary(input: {
  sourceId: string;
  summary: string;
  keyTopics: string[];
  model: string;
}): Promise<{ mocked: boolean }> {
  try {
    unwrap(
      await api.POST("/api/v1/sources/{id}/summary/client", {
        params: { ...csrf, path: { id: input.sourceId } },
        body: {
          summary: input.summary,
          key_topics: input.keyTopics,
          model: input.model,
        },
      }),
    );
    return { mocked: false };
  } catch (err) {
    if (!isMissingEndpoint(err)) throw err;
    const existing = readMockList<MockSummary>(MOCK_SUMMARIES_KEY).filter(
      (s) => s.source_id !== input.sourceId,
    );
    writeMockList(MOCK_SUMMARIES_KEY, [
      {
        source_id: input.sourceId,
        summary: input.summary,
        key_topics: input.keyTopics,
        model: input.model,
      },
      ...existing,
    ]);
    return { mocked: true };
  }
}
