// SPDX-License-Identifier: AGPL-3.0-only
import type { Citation } from "./chat";
import { api, CSRF_HEADER, CSRF_VALUE, unwrap } from "./client";
import type { ProviderConnection } from "./connections";
import type { components } from "./schema";

/**
 * Study generation API (Stage 2): structured flashcards/quiz items,
 * per-user review state and attempts. Generation itself goes
 * through the outputs endpoints (kind flashcards/quiz); these
 * endpoints study the result. Recipients can study but not
 * generate or edit — the server enforces the roles.
 */

export type StudyItem = components["schemas"]["StudyItem"] & {
  citations: Citation[];
};
export type StudyAttempt = components["schemas"]["StudyAttempt"];
export type ClientStudyItem = components["schemas"]["ClientStudyItem"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const studyItemsQueryKey = (outputId: string) =>
  ["outputs", outputId, "study-items"] as const;
export const studyAttemptsQueryKey = (outputId: string) =>
  ["outputs", outputId, "attempts"] as const;

export async function listStudyItems(outputId: string): Promise<StudyItem[]> {
  const data = unwrap(
    await api.GET("/api/v1/outputs/{id}/study-items", {
      params: { path: { id: outputId } },
    }),
  );
  return data.items as StudyItem[];
}

export async function reviewStudyItem(
  itemId: string,
  known: boolean,
): Promise<StudyItem> {
  return unwrap(
    await api.POST("/api/v1/study-items/{id}/review", {
      params: { ...csrf, path: { id: itemId } },
      body: { known },
    }),
  ) as StudyItem;
}

export async function updateStudyItem(
  itemId: string,
  patch: {
    prompt?: string;
    answer?: string;
    choices?: string[];
    correct_index?: number;
    explanation?: string;
  },
): Promise<StudyItem> {
  return unwrap(
    await api.PATCH("/api/v1/study-items/{id}", {
      params: { ...csrf, path: { id: itemId } },
      body: patch,
    }),
  ) as StudyItem;
}

export async function deleteStudyItem(itemId: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/study-items/{id}", {
      params: { ...csrf, path: { id: itemId } },
    }),
  );
}

export async function listStudyAttempts(
  outputId: string,
): Promise<StudyAttempt[]> {
  const data = unwrap(
    await api.GET("/api/v1/outputs/{id}/attempts", {
      params: { path: { id: outputId } },
    }),
  );
  return data.items;
}

export async function submitStudyAttempts(input: {
  outputId: string;
  answers: { item_id: string; answer_text?: string; choice_index?: number }[];
  usable?: { connection: ProviderConnection; model: string };
}): Promise<StudyAttempt[]> {
  const data = unwrap(
    await api.POST("/api/v1/outputs/{id}/attempts", {
      params: { ...csrf, path: { id: input.outputId } },
      body: {
        answers: input.answers,
        ...(input.usable
          ? {
              connection_id: input.usable.connection.id,
              model: input.usable.model,
            }
          : {}),
      },
    }),
  );
  return data.items;
}

export async function overrideStudyAttempt(
  attemptId: string,
  correct: boolean,
): Promise<StudyAttempt> {
  return unwrap(
    await api.PATCH("/api/v1/study-attempts/{id}", {
      params: { ...csrf, path: { id: attemptId } },
      body: { correct },
    }),
  );
}

/** Anki-friendly CSV: front, back, tags (quoted, CRLF). */
export function flashcardsToCsv(items: StudyItem[], title: string): string {
  const quote = (value: string) => `"${value.replaceAll('"', '""')}"`;
  const tag = title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  const rows = items
    .filter((item) => item.type === "flashcard")
    .map((item) =>
      [quote(item.prompt), quote(item.answer), quote(tag || "pagr")].join(","),
    );
  return rows.join("\r\n") + "\r\n";
}
