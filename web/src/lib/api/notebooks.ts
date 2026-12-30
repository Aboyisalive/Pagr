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

export type Notebook = components["schemas"]["Notebook"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const notebooksQueryKey = ["notebooks"] as const;
export const notebookQueryKey = (id: string) => ["notebooks", id] as const;

export async function listNotebooks(page?: ListPageParams): Promise<Notebook[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks", {
      params: { query: listPageQuery(page) },
    }),
  );
  return data.items;
}

export async function getNotebook(id: string): Promise<Notebook> {
  return unwrap(
    await api.GET("/api/v1/notebooks/{id}", { params: { path: { id } } }),
  );
}

export async function createNotebook(title: string): Promise<Notebook> {
  return unwrap(
    await api.POST("/api/v1/notebooks", {
      params: csrf,
      body: {
        title,
        instructions: "",
        output_language: "en",
        access_mode: "invite_only",
      },
    }),
  );
}

export async function renameNotebook(
  id: string,
  title: string,
): Promise<Notebook> {
  return unwrap(
    await api.PATCH("/api/v1/notebooks/{id}", {
      params: { ...csrf, path: { id } },
      body: { title },
    }),
  );
}

/** Save notebook settings: instructions (<=2000) and output language (Phase 11). */
export async function updateNotebook(
  id: string,
  input: { instructions?: string; output_language?: string; title?: string },
): Promise<Notebook> {
  return unwrap(
    await api.PATCH("/api/v1/notebooks/{id}", {
      params: { ...csrf, path: { id } },
      body: input,
    }),
  );
}

export async function deleteNotebook(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/notebooks/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}
