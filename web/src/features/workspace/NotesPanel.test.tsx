// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";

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

describe("notes panel (F5)", () => {
  beforeEach(() => localStorage.clear());

  it("works with zero sources: create, title autosaves, survives remount", async () => {
    const user = userEvent.setup();
    const first = renderPanel();
    expect(
      await screen.findByText("No notes yet"),
    ).toBeInTheDocument();
    expect(screen.getByText("On this device")).toBeInTheDocument();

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
