// SPDX-License-Identifier: AGPL-3.0-only
import { mockId, readMockList, writeMockList } from "./mockStore";

/**
 * Notes API — MOCK (see mockStore.ts). There is no notes endpoint in
 * api/openapi.yaml yet; records mirror the `notes` table (migration
 * 0004): id, notebook_id, title, content (TipTap JSON), plain_text,
 * from_message_id, timestamps. Replace the bodies with real calls
 * when `GET/POST /notebooks/{id}/notes` + `PATCH/DELETE /notes/{id}`
 * land; callers already treat every function as async server state.
 */

export interface Note {
  id: string;
  notebook_id: string;
  title: string;
  /** TipTap / ProseMirror document JSON. */
  content: Record<string, unknown>;
  plain_text: string;
  from_message_id?: string;
  created_at: string;
  updated_at: string;
}

const KEY = "pagr-mock-notes-v1";

export const notesQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "notes"] as const;

function all(): Note[] {
  return readMockList<Note>(KEY);
}

export async function listNotes(notebookId: string): Promise<Note[]> {
  return all()
    .filter((n) => n.notebook_id === notebookId)
    .sort((a, b) => b.updated_at.localeCompare(a.updated_at));
}

export async function createNote(
  notebookId: string,
  input: {
    title?: string;
    content?: Record<string, unknown>;
    plain_text?: string;
    from_message_id?: string;
  } = {},
): Promise<Note> {
  const now = new Date().toISOString();
  const note: Note = {
    id: mockId(),
    notebook_id: notebookId,
    title: input.title ?? "",
    content: input.content ?? { type: "doc", content: [{ type: "paragraph" }] },
    plain_text: input.plain_text ?? "",
    from_message_id: input.from_message_id,
    created_at: now,
    updated_at: now,
  };
  writeMockList(KEY, [note, ...all()]);
  return note;
}

export async function updateNote(
  id: string,
  patch: {
    title?: string;
    content?: Record<string, unknown>;
    plain_text?: string;
  },
): Promise<Note> {
  const items = all();
  const index = items.findIndex((n) => n.id === id);
  if (index === -1) throw new Error("Note not found");
  const updated: Note = {
    ...items[index],
    ...patch,
    updated_at: new Date().toISOString(),
  };
  items[index] = updated;
  writeMockList(KEY, items);
  return updated;
}

export async function deleteNote(id: string): Promise<void> {
  writeMockList(
    KEY,
    all().filter((n) => n.id !== id),
  );
}

/** Plain text (chat answer, selection…) → a TipTap document. */
export function textToDoc(text: string): Record<string, unknown> {
  const paragraphs = text
    .split(/\n{2,}/)
    .map((block) => block.trim())
    .filter(Boolean);
  return {
    type: "doc",
    content: (paragraphs.length > 0 ? paragraphs : [""]).map((block) => ({
      type: "paragraph",
      ...(block
        ? {
            content: block.split("\n").flatMap((line, i, lines) => [
              ...(i > 0 ? [{ type: "hardBreak" }] : []),
              ...(line ? [{ type: "text", text: line }] : []),
              ...(i === lines.length - 1 ? [] : []),
            ]),
          }
        : {}),
    })),
  };
}

export function docPlainText(content: Record<string, unknown>): string {
  const parts: string[] = [];
  const walk = (node: unknown): void => {
    if (!node || typeof node !== "object") return;
    const record = node as Record<string, unknown>;
    if (record.type === "text" && typeof record.text === "string") {
      parts.push(record.text);
    }
    if (record.type === "hardBreak") parts.push("\n");
    if (Array.isArray(record.content)) {
      record.content.forEach(walk);
      if (record.type === "paragraph" || record.type === "heading") {
        parts.push("\n\n");
      } else if (record.type === "listItem") {
        parts.push("\n");
      }
    }
  };
  walk(content);
  return parts.join("").replace(/\n{3,}/g, "\n\n").trim();
}
