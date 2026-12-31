// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { AddSourceModal } from "./AddSourceModal";

afterEach(() => {
  document.body.style.overflow = "";
});

describe("add sources modal", () => {
  it("renders inside the app token scope so it matches the app neutrals", () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <AddSourceModal notebookId="nb-1" sourceCount={2} onClose={vi.fn()} />
      </QueryClientProvider>,
    );
    const dialog = screen.getByRole("dialog");
    // Portalled to <body>, outside .app-shell: without .app-scope the
    // panel falls back to the maroon root tokens (tokens.css).
    expect(dialog.parentElement).toHaveClass("app-scope");
    expect(dialog).toHaveClass("bg-card");
    expect(screen.getByRole("tab", { name: /upload/i })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /link/i })).toBeInTheDocument();
    expect(
      screen.getByRole("tab", { name: /copied text/i }),
    ).toBeInTheDocument();
    expect(screen.getByText(/add documents/i)).toBeInTheDocument();
    const accept = document.querySelector('input[type="file"]')?.getAttribute("accept");
    expect(accept).toContain(".docx");
    expect(accept).toContain(".odt");
    expect(accept).toContain(".md");
    expect(accept).toContain(".pdf");
  });

  it("traps focus, keeps it while typing across re-renders, and returns it on Escape", async () => {
    function Harness({ tick }: { tick: number }) {
      const [open, setOpen] = useState(false);
      return (
        <QueryClientProvider client={new QueryClient()}>
          <button type="button" onClick={() => setOpen(true)}>
            Add sources {tick}
          </button>
          {open ? (
            <AddSourceModal
              notebookId="nb-1"
              sourceCount={0}
              // Fresh identity every render, like WorkspacePage's
              // inline onClose: this used to re-run the focus effect
              // and steal focus back to the close button.
              onClose={() => setOpen(false)}
            />
          ) : null}
        </QueryClientProvider>
      );
    }

    const actor = userEvent.setup();
    const { rerender } = render(<Harness tick={0} />);
    const trigger = screen.getByRole("button", { name: /add sources/i });
    await actor.click(trigger);

    const dialog = screen.getByRole("dialog");
    expect(
      screen.getByRole("button", { name: "Close add sources" }),
    ).toHaveFocus();
    expect(document.body.style.overflow).toBe("hidden");

    await actor.click(screen.getByRole("tab", { name: /copied text/i }));
    const field = screen.getByLabelText("Paste text");
    await actor.type(field, "my notes");
    rerender(<Harness tick={1} />);
    expect(field).toHaveFocus();
    expect(field).toHaveValue("my notes");

    for (let i = 0; i < 10; i += 1) {
      await actor.tab();
      expect(dialog.contains(document.activeElement)).toBe(true);
    }

    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(document.body.style.overflow).toBe("");
  });
});
