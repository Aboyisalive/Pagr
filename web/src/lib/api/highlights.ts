// SPDX-License-Identifier: AGPL-3.0-only
import type { TextAnchor } from "@/lib/highlight/match";
import {
  api,
  CSRF_HEADER,
  CSRF_VALUE,
  listPageQuery,
  unwrap,
  type ListPageParams,
} from "./client";
import type { components } from "./schema";

/**
 * Highlights API (Phase 7): real server endpoints
 * (GET/POST /sources/{id}/highlights, GET
 * /notebooks/{id}/highlights, PATCH/DELETE /highlights/{id}),
 * replacing the localStorage mock. Highlights are personal: the
 * lists return only the signed-in user's own (the notebook list
 * includes source_title per highlight).
 */

export interface Highlight {
  id: string;
  source_id: string;
  source_title?: string;
  color: string;
  anchor: TextAnchor;
  note?: string;
  shared: boolean;
  created_at: string;
  updated_at: string;
}

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const highlightsQueryKey = (sourceId: string) =>
  ["sources", sourceId, "highlights"] as const;

export const notebookHighlightsQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "highlights"] as const;

function toHighlight(row: components["schemas"]["Highlight"]): Highlight {
  return {
    id: row.id,
    source_id: row.source_id,
    source_title: row.source_title ?? undefined,
    color: row.color,
    anchor: {
      quote: row.anchor.quote,
      prefix: row.anchor.prefix ?? "",
      suffix: row.anchor.suffix ?? "",
      page: row.anchor.page,
      start: row.anchor.start,
      end: row.anchor.end,
    },
    note: row.note ?? undefined,
    shared: row.shared,
    created_at: row.created_at,
    updated_at: row.updated_at,
  };
}

export async function listHighlights(
  sourceId: string,
  page?: ListPageParams,
): Promise<Highlight[]> {
  const data = unwrap(
    await api.GET("/api/v1/sources/{id}/highlights", {
      params: { path: { id: sourceId }, query: listPageQuery(page) },
    }),
  );
  return data.items.map(toHighlight);
}

export async function listNotebookHighlights(
  notebookId: string,
  page?: ListPageParams,
): Promise<Highlight[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/highlights", {
      params: { path: { id: notebookId }, query: listPageQuery(page) },
    }),
  );
  return data.items.map(toHighlight);
}

export async function createHighlight(
  sourceId: string,
  anchor: TextAnchor,
  color = "crimson",
): Promise<Highlight> {
  return toHighlight(
    unwrap(
      await api.POST("/api/v1/sources/{id}/highlights", {
        params: { ...csrf, path: { id: sourceId } },
        body: { color, anchor: { ...anchor }, shared: false },
      }),
    ),
  );
}

export async function updateHighlight(
  id: string,
  patch: { color?: string; note?: string; shared?: boolean },
): Promise<Highlight> {
  return toHighlight(
    unwrap(
      await api.PATCH("/api/v1/highlights/{id}", {
        params: { ...csrf, path: { id } },
        body: patch,
      }),
    ),
  );
}

export async function deleteHighlight(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/highlights/{id}", {
      params: { ...csrf, path: { id } },
    }),
  );
}
