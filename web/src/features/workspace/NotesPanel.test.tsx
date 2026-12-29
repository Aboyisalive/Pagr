// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { listNotes } from "@/lib/api/notes";
import { NotesPanel } from "./NotesPanel";

function renderPanel() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <NotesPanel notebookId="nb-1" />
    </QueryClientProvider>,
  );
}

describe("notes panel (server-backed)", () => {
  beforeEach(() => {
    const notes: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const url = new URL(request.url);
        const json = (body: unknown, status = 200) =>
          new Response(JSON.stringify(body), {
            status,
            headers: { "content-type": "application/json" },
          });
        if (request.method === "GET") return json({ items: notes });
        if (request.method === "POST") {
          const body = (await request.json()) as Record<string, unknown>;
          const note = {
            id: "note-1",
            notebook_id: "nb-1",
            author_id: "user-1",
            title: "",
            content: { type: "doc", content: [{ type: "paragraph" }] },
            plain_text: "",
            from_message_id: null,
            created_at: "2026-12-29T00:00:00Z",
            updated_at: "2026-12-29T00:00:00Z",
            ...body,
          };
          notes.unshift(note);
          return json(note, 201);
        }
        if (request.method === "PATCH") {
          const body = (await request.json()) as Record<string, unknown>;
          Object.assign(notes[0] as object, body);
          return json(notes[0]);
        }
        void url;
        return json({ items: [] });
      }),
    );
  });
  afterEach(() => vi.unstubAllGlobals());

  it("works with zero sources: create, title autosaves, survives remount", async () => {
    const user = userEvent.setup();
    const first = renderPanel();
    expect(
      await screen.findByText("No notes yet"),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "New note" }));
    const title = await screen.findByLabelText("Note title");
    await user.type(title, "Biology");

    await waitFor(async () => {
      const notes = await listNotes("nb-1");
      expect(notes[0]?.title).toBe("Biology");
    });

    first.unmount();
    renderPanel();
    expect(
      await screen.findByRole("button", { name: "Open Biology" }),
    ).toBeInTheDocument();
  });
});
