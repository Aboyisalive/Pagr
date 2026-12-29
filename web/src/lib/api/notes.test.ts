// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  createNote,
  deleteNote,
  docPlainText,
  listNotes,
  saveMessageAsNote,
  textToDoc,
  updateNote,
  type Note,
} from "./notes";

// Phase 7: notes are server-backed; the fetch stub is a tiny
// in-memory stand-in for the real endpoints (integration coverage
// lives in the Go phase7 test).
describe("notes API (server-backed)", () => {
  let notes: Note[];

  beforeEach(() => {
    notes = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const url = new URL(request.url);
        const json = (body: unknown, status = 200) =>
          new Response(JSON.stringify(body), {
            status,
            headers: { "content-type": "application/json" },
          });
        if (request.method === "GET" && url.pathname.endsWith("/notes")) {
          const notebookId = url.pathname.split("/")[4];
          return json({
            items: notes.filter((n) => n.notebook_id === notebookId),
          });
        }
        if (request.method === "POST" && url.pathname.endsWith("/notes")) {
          const body = (await request.json()) as Partial<Note>;
          const now = new Date().toISOString();
          const note: Note = {
            id: `note-${notes.length + 1}`,
            notebook_id: url.pathname.split("/")[4] as string,
            author_id: "user-1",
            title: body.title ?? "",
            content: body.content ?? {},
            plain_text: body.plain_text ?? "",
            from_message_id: body.from_message_id,
            created_at: now,
            updated_at: now,
          };
          notes.unshift(note);
          return json(note, 201);
        }
        if (
          request.method === "POST" &&
          url.pathname.endsWith("/save-as-note")
        ) {
          const messageId = url.pathname.split("/")[4];
          const body = (await request.json()) as Partial<Note>;
          const now = new Date().toISOString();
          const note: Note = {
            id: "note-saved",
            notebook_id: "nb-1",
            author_id: "user-1",
            title: body.title ?? "Saved answer",
            content: textToDoc("Answer [1]"),
            plain_text: "Answer [1]\n\nCitations\n[1] Cells paper",
            from_message_id: messageId,
            created_at: now,
            updated_at: now,
          };
          notes.unshift(note);
          return json(note, 201);
        }
        const id = url.pathname.split("/").pop();
        if (request.method === "PATCH") {
          const body = (await request.json()) as Partial<Note>;
          const index = notes.findIndex((n) => n.id === id);
          if (index === -1) return json({ title: "Not Found" }, 404);
          notes[index] = {
            ...notes[index],
            ...body,
            updated_at: new Date().toISOString(),
          } as Note;
          return json(notes[index]);
        }
        if (request.method === "DELETE") {
          notes = notes.filter((n) => n.id !== id);
          return new Response(null, { status: 204 });
        }
        return json({ title: "Not Found" }, 404);
      }),
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("creates, autosaves and lists notes with zero sources", async () => {
    const note = await createNote("nb-1");
    expect(note.title).toBe("");
    const saved = await updateNote(note.id, {
      title: "Revision",
      content: textToDoc("Spread it out.\n\nMake it harder."),
      plain_text: "Spread it out.\n\nMake it harder.",
    });
    expect(saved.updated_at >= note.updated_at).toBe(true);
    const listed = await listNotes("nb-1");
    expect(listed).toHaveLength(1);
    expect(listed[0].title).toBe("Revision");
    expect(listed[0].plain_text).toContain("Spread it out.");
    expect(await listNotes("other-notebook")).toHaveLength(0);
  });

  it("saves from chat with from_message_id and deletes", async () => {
    const note = await createNote("nb-1", {
      title: "Saved answer",
      content: textToDoc("Answer [1]"),
      plain_text: "Answer [1]",
      from_message_id: "msg-1",
    });
    expect(note.from_message_id).toBe("msg-1");
    await deleteNote(note.id);
    expect(await listNotes("nb-1")).toHaveLength(0);
  });

  it("saves a chat answer via the Phase 8 endpoint", async () => {
    const note = await saveMessageAsNote("msg-9", "Saved answer");
    expect(note.from_message_id).toBe("msg-9");
    expect(note.plain_text).toContain("Citations");
    expect(await listNotes("nb-1")).toHaveLength(1);
  });

  it("round-trips plain text through a TipTap doc", () => {
    const doc = textToDoc("One\nTwo\n\nThree");
    expect(docPlainText(doc)).toBe("One\nTwo\n\nThree");
  });
});
