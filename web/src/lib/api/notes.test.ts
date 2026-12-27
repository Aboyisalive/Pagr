// SPDX-License-Identifier: AGPL-3.0-only
import { beforeEach, describe, expect, it } from "vitest";

import {
  createNote,
  deleteNote,
  docPlainText,
  listNotes,
  textToDoc,
  updateNote,
} from "./notes";

describe("notes mock store (F5, no backend endpoint yet)", () => {
  beforeEach(() => localStorage.clear());

  it("creates, autosaves and lists notes with zero sources", async () => {
    const note = await createNote("nb-1");
    expect(note.title).toBe("");
    const saved = await updateNote(note.id, {
      title: "Revision",
      content: textToDoc("Spread it out.\n\nMake it harder."),
      plain_text: "Spread it out.\n\nMake it harder.",
    });
    expect(saved.updated_at >= note.updated_at).toBe(true);

    // Survives a reload: a fresh read sees the same record.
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

  it("round-trips plain text through a TipTap doc", () => {
    const doc = textToDoc("One\nTwo\n\nThree");
    expect(docPlainText(doc)).toBe("One\nTwo\n\nThree");
  });
});
