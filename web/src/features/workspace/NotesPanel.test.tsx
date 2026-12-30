// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { MemoryRouter } from "react-router-dom";

import { listNotes } from "@/lib/api/notes";
import { NotesPanel, noteDraftKey } from "./NotesPanel";

function renderPanel() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <NotesPanel notebookId="nb-1" />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("notes panel (server-backed)", () => {
  let failPatch = false;
  beforeEach(() => {
    failPatch = false;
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
          if (failPatch) return json({ title: "Unavailable" }, 503);
          const body = (await request.json()) as Record<string, unknown>;
          Object.assign(notes[0] as object, body);
          return json(notes[0]);
        }
        void url;
        return json({ items: [] });
      }),
    );
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
  });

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

  it("keeps an offline draft and restores it on remount (Phase 8)", async () => {
    const user = userEvent.setup();
    const first = renderPanel();
    await user.click(await screen.findByRole("button", { name: "New note" }));
    const title = await screen.findByLabelText("Note title");
    failPatch = true; // offline: autosave cannot land
    await user.type(title, "Draft title");
    // Draft is persisted immediately, before the 1s debounce lands.
    await waitFor(() => {
      expect(localStorage.getItem(noteDraftKey("note-1"))).toContain(
        "Draft title",
      );
    });
    first.unmount();
    renderPanel();
    // List shows the unsaved draft title, not the server copy.
    const open = await screen.findByRole("button", {
      name: "Open Draft title",
    });
    // Back online: opening restores + flushes the draft.
    failPatch = false;
    await user.click(open);
    expect(await screen.findByLabelText("Note title")).toHaveValue(
      "Draft title",
    );
    await waitFor(async () => {
      const notes = await listNotes("nb-1");
      expect(notes[0]?.title).toBe("Draft title");
      expect(localStorage.getItem(noteDraftKey("note-1"))).toBeNull();
    });
  });

  it("renders stored note JSON safely: no script HTML, no javascript:/data: link hrefs (Phase 12)", async () => {
    const evilNote = {
      id: "evil-note-1",
      notebook_id: "nb-1",
      author_id: "user-1",
      title: "Evil note",
      content: {
        type: "doc",
        content: [
          {
            type: "paragraph",
            content: [
              { type: "text", text: "<script>alert(1)</script> " },
              {
                type: "text",
                text: "JsLink",
                marks: [
                  { type: "link", attrs: { href: "javascript:alert(2)" } },
                ],
              },
              { type: "text", text: " " },
              {
                type: "text",
                text: "DataLink",
                marks: [
                  {
                    type: "link",
                    attrs: { href: "data:text/html,<script>alert(3)</script>" },
                  },
                ],
              },
              { type: "text", text: " " },
              {
                type: "text",
                text: "HttpsLink",
                marks: [
                  { type: "link", attrs: { href: "https://example.com/ok" } },
                ],
              },
              { type: "text", text: " " },
              {
                type: "text",
                text: "InternalLink",
                marks: [
                  {
                    type: "link",
                    attrs: { href: "/app/notebooks/nb-1?tab=sources" },
                  },
                ],
              },
            ],
          },
        ],
      },
      plain_text: "evil note",
      from_message_id: null,
      created_at: "2026-12-29T00:00:00Z",
      updated_at: "2026-12-29T00:00:00Z",
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const json = (body: unknown, status = 200) =>
          new Response(JSON.stringify(body), {
            status,
            headers: { "content-type": "application/json" },
          });
        if (request.method === "GET") return json({ items: [evilNote] });
        if (request.method === "PATCH") return json(evilNote);
        return json(evilNote, 201);
      }),
    );
    const { container } = renderPanel();
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Open Evil note" }),
    );
    expect(await screen.findByText("InternalLink")).toBeInTheDocument();

    // Stored HTML renders as text, never as elements.
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
    expect(container.textContent).toContain("<script>alert(1)</script>");

    // No anchor carries an executable scheme.
    for (const a of container.querySelectorAll("a")) {
      const href = a.getAttribute("href") ?? "";
      expect(href).not.toMatch(/^\s*(javascript|data|vbscript):/i);
    }
    const jsAnchor = screen.getByText("JsLink").closest("a");
    expect(jsAnchor === null || (jsAnchor?.getAttribute("href") ?? "") === "").toBe(true);

    // Safe links keep working with safe rel handling.
    const httpsAnchor = screen.getByText("HttpsLink").closest("a");
    expect(httpsAnchor).not.toBeNull();
    expect(httpsAnchor).toHaveAttribute("href", "https://example.com/ok");
    expect(httpsAnchor?.getAttribute("rel") ?? "").toContain("noopener");
    expect(httpsAnchor?.getAttribute("rel") ?? "").toContain("noreferrer");
    const internalAnchor = screen.getByText("InternalLink").closest("a");
    expect(internalAnchor).toHaveAttribute(
      "href",
      "/app/notebooks/nb-1?tab=sources",
    );
  });

  it("searches notes by text and shows formatting toolbar (Phase 8)", async () => {
    const user = userEvent.setup();
    renderPanel();
    await user.click(await screen.findByRole("button", { name: "New note" }));
    const title = await screen.findByLabelText("Note title");
    await user.type(title, "Biology");
    // Toolbar: headings, code, link all labelled.
    for (const name of ["Bold", "Italic", "Heading", "Code", "Link", "Quote"]) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument();
    }
    expect(
      screen.getByRole("toolbar", { name: "Note formatting" }),
    ).toBeInTheDocument();
    await waitFor(async () => {
      const notes = await listNotes("nb-1");
      expect(notes[0]?.title).toBe("Biology");
    });
    await user.click(screen.getByRole("button", { name: "Back to notes" }));
    const search = await screen.findByLabelText("Search notes");
    await user.type(search, "zzz-no-match");
    expect(await screen.findByText("No notes match.")).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, "bio");
    expect(
      await screen.findByRole("button", { name: "Open Biology" }),
    ).toBeInTheDocument();
  });
});
