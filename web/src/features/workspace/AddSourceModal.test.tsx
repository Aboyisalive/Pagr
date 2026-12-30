// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import "@/i18n";
import { AddSourceModal } from "./AddSourceModal";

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
});
