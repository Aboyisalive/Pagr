// SPDX-License-Identifier: AGPL-3.0-only
import type { TextAnchor } from "@/lib/highlight/match";
import { mockId, readMockList, writeMockList } from "./mockStore";

/**
 * Highlights API — MOCK (see mockStore.ts). No highlights endpoint in
 * api/openapi.yaml yet; records mirror the `highlights` table
 * (migration 0004): id, source_id, color, anchor (quote/prefix/
 * suffix/page per FRONTEND_PLAN 5.4), note, shared. Highlights are
 * personal (plan section 2): shared stays false until sharing UI
 * exists. They survive reload via localStorage.
 */

export interface Highlight {
  id: string;
  source_id: string;
  color: string;
  anchor: TextAnchor;
  note?: string;
  shared: boolean;
  created_at: string;
  updated_at: string;
}

const KEY = "pagr-mock-highlights-v1";

export const highlightsQueryKey = (sourceId: string) =>
  ["sources", sourceId, "highlights"] as const;

function all(): Highlight[] {
  return readMockList<Highlight>(KEY);
}

export async function listHighlights(
  sourceId: string,
): Promise<Highlight[]> {
  return all()
    .filter((h) => h.source_id === sourceId)
    .sort((a, b) => a.created_at.localeCompare(b.created_at));
}

export async function createHighlight(
  sourceId: string,
  anchor: TextAnchor,
  color = "crimson",
): Promise<Highlight> {
  const now = new Date().toISOString();
  const highlight: Highlight = {
    id: mockId(),
    source_id: sourceId,
    color,
    anchor,
    shared: false,
    created_at: now,
    updated_at: now,
  };
  writeMockList(KEY, [...all(), highlight]);
  return highlight;
}

export async function deleteHighlight(id: string): Promise<void> {
  writeMockList(
    KEY,
    all().filter((h) => h.id !== id),
  );
}
