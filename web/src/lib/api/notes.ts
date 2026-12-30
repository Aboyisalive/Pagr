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

/**
 * Notes API (Phase 7/8): real server endpoints
 * (GET/POST /notebooks/{id}/notes, PATCH/DELETE /notes/{id},
 * POST /messages/{id}/save-as-note), replacing the localStorage
 * mock. Notes sync and are shared with notebook members per role
 * (edit_notes to mutate).
 */

export type Note = Omit<components["schemas"]["Note"], "from_message_id"> & {
  from_message_id?: string;
};

const csrf = { header: { [CSRF_HEADER]: CSRF_VALUE } };

export const notesQueryKey = (notebookId: string) =>
  ["notebooks", notebookId, "notes"] as const;

function toNote(row: components["schemas"]["Note"]): Note {
  return { ...row, from_message_id: row.from_message_id ?? undefined };
}

export async function listNotes(
  notebookId: string,
  page?: ListPageParams,
): Promise<Note[]> {
  const data = unwrap(
    await api.GET("/api/v1/notebooks/{id}/notes", {
      params: { path: { id: notebookId }, query: listPageQuery(page) },
    }),
  );
  return data.items.map(toNote);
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
  return toNote(
    unwrap(
      await api.POST("/api/v1/notebooks/{id}/notes", {
        params: { ...csrf, path: { id: notebookId } },
        body: {
          title: input.title ?? "",
          content: input.content ?? {
            type: "doc",
            content: [{ type: "paragraph" }],
          },
          plain_text: input.plain_text ?? "",
          ...(input.from_message_id
            ? { from_message_id: input.from_message_id }
            : {}),
        },
      }),
    ),
  );
}

export async function updateNote(
  id: string,
  patch: {
    title?: string;
    content?: Record<string, unknown>;
    plain_text?: string;
  },
): Promise<Note> {
  return toNote(
    unwrap(
      await api.PATCH("/api/v1/notes/{id}", {
        params: { ...csrf, path: { id } },
        body: patch,
      }),
    ),
  );
}

export async function deleteNote(id: string): Promise<void> {
  unwrap(
    await api.DELETE("/api/v1/notes/{id}", {
      params: { ...csrf, path: { id } },
    }),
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

/**
 * Save a chat answer as a note (Phase 8). The server builds the
 * formatted document plus citation footnote links from the stored
 * message, so web citations survive too.
 */
export async function saveMessageAsNote(
  messageId: string,
  title?: string,
): Promise<Note> {
  return toNote(
    unwrap(
      await api.POST("/api/v1/messages/{id}/save-as-note", {
        params: { ...csrf, path: { id: messageId } },
        body: title ? { title } : {},
      }),
    ),
  );
}
