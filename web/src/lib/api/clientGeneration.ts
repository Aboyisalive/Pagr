// SPDX-License-Identifier: AGPL-3.0-only
import type { TextAnchor } from "@/lib/highlight/match";
import type { Citation } from "./chat";
import { api, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import type { NotebookOutput, OutputKind } from "./outputs";
import type { ClientStudyItem } from "./study";
import type { components } from "./schema";

/**
 * Saving on-device work (plan 6.1). Generation runs in the browser;
 * these endpoints persist finished results server-side. Failures
 * throw — there is no localStorage mock fallback (Phase 7).
 */
const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export type GenerationContext = components["schemas"]["GenerationContext"];
export type GenerationSection = components["schemas"]["GenerationSection"];
export type RetrieveResponse = components["schemas"]["RetrieveResponse"];

export async function retrieveForDevice(input: {
  notebookId: string;
  query: string;
  sourceIds?: string[];
  selection?: { text: string; source_id?: string; anchor?: TextAnchor };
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
  selection?: { text: string; source_id?: string; anchor?: TextAnchor };
}): Promise<{ mocked: boolean }> {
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
}

export async function saveClientOutput(input: {
  notebookId: string;
  kind: OutputKind;
  title: string;
  language?: string;
  focus?: string;
  body: string;
  citations: Citation[];
  sourceIds: string[];
  model: string;
}): Promise<{ output: NotebookOutput; mocked: boolean }> {
  const saved = unwrap(
    await api.POST("/api/v1/notebooks/{id}/outputs/client", {
      params: { ...csrf, path: { id: input.notebookId } },
      body: {
        kind: input.kind,
        title: input.title,
        ...(input.language ? { language: input.language } : {}),
        ...(input.focus ? { focus: input.focus } : {}),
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
      error: saved.error ?? undefined,
    },
  };
}

export async function saveClientSummary(input: {
  sourceId: string;
  summary: string;
  keyTopics: string[];
  model: string;
}): Promise<{ mocked: boolean }> {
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
}

/**
 * Save flashcards/quiz generated on-device (Stage 2A). The server
 * re-validates the items with the smaller on-device caps and
 * rebuilds citations from database chunks; citation_ns refer to
 * the payload citations sent alongside.
 */
export async function saveClientStudyOutput(input: {
  notebookId: string;
  kind: "flashcards" | "quiz";
  title: string;
  language?: string;
  focus?: string;
  citations: Citation[];
  studyItems: ClientStudyItem[];
  sourceIds: string[];
  model: string;
}): Promise<{ output: NotebookOutput; mocked: boolean }> {
  const saved = unwrap(
    await api.POST("/api/v1/notebooks/{id}/outputs/client", {
      params: { ...csrf, path: { id: input.notebookId } },
      body: {
        kind: input.kind,
        title: input.title,
        ...(input.language ? { language: input.language } : {}),
        ...(input.focus ? { focus: input.focus } : {}),
        payload: { body: "", citations: input.citations },
        study_items: input.studyItems,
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
      error: saved.error ?? undefined,
    },
  };
}
