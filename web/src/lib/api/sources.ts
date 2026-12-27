// SPDX-License-Identifier: AGPL-3.0-only
import {
  api,
  ApiProblemError,
  CSRF_HEADER,
  CSRF_VALUE,
  unwrap,
  type Problem,
} from "./client";
import type { components } from "./schema";

export type Source = components["schemas"]["Source"];
export type SourceType = Source["type"];

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const sourcesQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "sources"] as const;

export async function listSources(notebookId: string): Promise<Source[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/sources", {
      params: { path: { id: notebookId } },
    }),
  );
  return data.items;
}

export interface AddSourceInput {
  type: SourceType;
  title?: string;
  url?: string;
  text?: string;
  file?: File;
}

/**
 * Multipart upload. Done with fetch directly (openapi-fetch models
 * the file field as a string); same CSRF header + cookie rules as
 * every other mutating call. Never set Content-Type by hand — the
 * browser adds the multipart boundary.
 */
export async function addSource(
  notebookId: string,
  input: AddSourceInput,
): Promise<Source> {
  const form = new FormData();
  form.set("type", input.type);
  if (input.title?.trim()) form.set("title", input.title.trim());
  if (input.url?.trim()) form.set("url", input.url.trim());
  if (input.text) form.set("text", input.text);
  if (input.file) form.set("file", input.file);

  const response = await fetch(
    `/api/v1/notebooks/${encodeURIComponent(notebookId)}/sources`,
    {
      method: "POST",
      credentials: "include",
      headers: { [CSRF_HEADER]: CSRF_VALUE },
      body: form,
    },
  );
  if (!response.ok) {
    const problem = (await response
      .json()
      .catch(() => undefined)) as Problem | undefined;
    throw new ApiProblemError(response.status, problem);
  }
  return (await response.json()) as Source;
}

export async function setSourceEnabled(
  id: string,
  enabled: boolean,
): Promise<Source> {
  return unwrap(
    await api.PATCH("/api/v1/sources/{id}", {
      params: { ...csrf, path: { id } },
      body: { enabled },
    }),
  );
}

export async function deleteSource(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/sources/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}

export type SourceContent =
  components["schemas"]["SourceContentResponse"];

/** Extracted text per page (real endpoint) for the reader view. */
export async function getSourceContent(
  id: string,
): Promise<SourceContent> {
  return unwrap(
    await api.GET("/api/v1/sources/{id}/content", {
      params: { path: { id } },
    }),
  );
}

/**
 * Queue a per-source summary + key topics (real endpoint, plan 5.2).
 * Nothing is summarised automatically when a source is added; this
 * runs only from the source's "Generate summary" button. The result
 * lands on the source row (`summary`, `key_topics`), so callers poll
 * the source list until `summary` appears.
 */
export async function summarizeSource(id: string): Promise<Source> {
  return unwrap(
    await api.POST("/api/v1/sources/{id}/summarize", {
      params: { ...csrf, path: { id } },
    }),
  );
}

/**
 * Original PDF bytes for the PDF.js viewer.
 *
 * GAP (flagged): `GET /sources/{id}/file` is not in
 * api/openapi.yaml yet. This probes it and returns undefined on any
 * failure, so the viewer falls back to the on-device upload cache
 * (lib/pdfCache) and then the extracted-text reader. When the
 * endpoint lands, this starts working with no UI change.
 */
export async function fetchSourcePdf(
  id: string,
): Promise<Blob | undefined> {
  try {
    const response = await fetch(
      `/api/v1/sources/${encodeURIComponent(id)}/file`,
      { credentials: "include" },
    );
    if (!response.ok) return undefined;
    const blob = await response.blob();
    return blob.type.includes("pdf") || blob.size > 0 ? blob : undefined;
  } catch {
    return undefined;
  }
}
