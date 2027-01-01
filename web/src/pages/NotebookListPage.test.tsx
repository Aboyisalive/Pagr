// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { NotebookListPage } from "./NotebookListPage";

const user = {
  id: "00000000-0000-4000-8000-000000000001",
  email: "ada@example.com",
  display_name: "Ada",
  ui_language: "en",
  auto_summarize: false,
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

const notebook = {
  id: "00000000-0000-4000-8000-000000000002",
  owner_id: user.id,
  title: "Biology",
  instructions: "",
  output_language: "en",
  access_mode: "invite_only",
  role: "owner",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/app"]}>
        <NotebookListPage user={user} />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("notebook list (F2)", () => {
  it("lists notebooks and renames one through the API", async () => {
    const calls: { method: string; url: string; body?: string }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        calls.push({
          method: request.method,
          url: request.url,
          body: request.method === "GET" ? undefined : await request.text(),
        });
        if (request.method === "PATCH") {
          return json({ ...notebook, title: "Biology, week 6" });
        }
        return json({
          items: [
            calls.some((c) => c.method === "PATCH")
              ? { ...notebook, title: "Biology, week 6" }
              : notebook,
          ],
        });
      }),
    );
    const actor = userEvent.setup();
    renderPage();

    expect(await screen.findByText("Biology")).toBeInTheDocument();
    await actor.click(
      screen.getByRole("button", { name: "Actions for Biology" }),
    );
    await actor.click(screen.getByRole("menuitem", { name: "Rename Biology" }));
    const input = screen.getByLabelText("Notebook name");
    await actor.clear(input);
    await actor.type(input, "Biology, week 6");
    await actor.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Biology, week 6")).toBeInTheDocument();
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch?.url).toContain(`/api/v1/notebooks/${notebook.id}`);
    expect(JSON.parse(patch?.body ?? "{}")).toEqual({
      title: "Biology, week 6",
    });
  });

  it("creates a notebook and deletes only after confirmation", async () => {
    let items: (typeof notebook)[] = [notebook];
    const methods: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        methods.push(request.method);
        if (request.method === "POST") {
          const created = {
            ...notebook,
            id: "00000000-0000-4000-8000-000000000003",
            title: "History",
          };
          items = [...items, created];
          return json(created, 201);
        }
        if (request.method === "DELETE") {
          items = items.filter((n) => !request.url.endsWith(n.id));
          return new Response(null, { status: 204 });
        }
        return json({ items });
      }),
    );
    const actor = userEvent.setup();
    renderPage();
    expect(await screen.findByText("Biology")).toBeInTheDocument();

    await actor.click(
      screen.getByRole("button", { name: "Actions for Biology" }),
    );
    await actor.click(screen.getByRole("menuitem", { name: "Delete Biology" }));
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(methods).not.toContain("DELETE");
    // Cancel is the safe initial focus; Escape cancels too, and
    // focus returns to the card's kebab (the menu item that opened
    // the dialog no longer exists).
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(methods).not.toContain("DELETE");
    expect(
      screen.getByRole("button", { name: "Actions for Biology" }),
    ).toHaveFocus();

    await actor.click(
      screen.getByRole("button", { name: "Actions for Biology" }),
    );
    await actor.click(screen.getByRole("menuitem", { name: "Delete Biology" }));
    const dialog = screen.getByRole("alertdialog");
    await actor.click(dialog.querySelector("button") as HTMLButtonElement);
    expect(methods).toContain("DELETE");
    // The card is gone, so focus falls back to the page heading
    // instead of dropping to <body> with the deleted kebab.
    expect(await screen.findByText(/no notebooks/i)).toBeInTheDocument();
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: /your notebooks/i }),
    ).toHaveFocus();
  });

  it("pages with limit/offset and a Load more button (Phase 12)", async () => {
    const all = Array.from({ length: 205 }, (_, i) => ({
      ...notebook,
      id: `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`,
      title: `Notebook ${i + 1}`,
    }));
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        urls.push(request.url);
        const url = new URL(request.url);
        if (url.pathname === "/api/v1/notebooks" && request.method === "GET") {
          const limit = Number(url.searchParams.get("limit") ?? "200");
          const offset = Number(url.searchParams.get("offset") ?? "0");
          return json({ items: all.slice(offset, offset + limit) });
        }
        return json({ items: [] });
      }),
    );
    const actor = userEvent.setup();
    renderPage();

    expect(await screen.findByText("Notebook 1")).toBeInTheDocument();
    expect(screen.getByText("Notebook 200")).toBeInTheDocument();
    expect(screen.queryByText("Notebook 201")).not.toBeInTheDocument();
    // Stage 0.4 also fetches recovery-code status on mount; the
    // pagination assertions apply to the notebooks request.
    const notebookUrls = urls.filter((u) => u.includes("/api/v1/notebooks"));
    expect(notebookUrls[0]).toContain("limit=200");
    expect(notebookUrls[0]).toContain("offset=0");

    await actor.click(
      screen.getByRole("button", { name: "Load more notebooks" }),
    );
    expect(await screen.findByText("Notebook 205")).toBeInTheDocument();
    expect(screen.getByText("Notebook 201")).toBeInTheDocument();
    expect(
      urls.some((u) => u.includes("limit=200") && u.includes("offset=200")),
    ).toBe(true);
    expect(
      screen.queryByRole("button", { name: "Load more notebooks" }),
    ).not.toBeInTheDocument();
  }, 15000);

  it("searches, switches view (persisted) and hides stub tabs", async () => {
    const history = {
      ...notebook,
      id: "00000000-0000-4000-8000-000000000004",
      title: "History",
      updated_at: "2026-12-26T00:00:00Z",
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [notebook, history] })),
    );
    const actor = userEvent.setup();
    renderPage();
    expect(await screen.findByText("Biology")).toBeInTheDocument();
    expect(screen.getByText("History")).toBeInTheDocument();

    await actor.type(screen.getByLabelText("Search notebooks"), "hist");
    expect(screen.queryByText("Biology")).not.toBeInTheDocument();
    expect(screen.getByText("History")).toBeInTheDocument();
    await actor.clear(screen.getByLabelText("Search notebooks"));

    await actor.click(screen.getByRole("button", { name: "List view" }));
    expect(localStorage.getItem("pagr.notebooks.view")).toBe("list");
    expect(screen.getByRole("button", { name: "List view" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    // Stub tabs and capture buttons are hidden from primary UI; the
    // default All tab stays selected and notebooks remain visible.
    expect(
      screen.queryByRole("tab", { name: "Collections" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("tab", { name: "Downloaded" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("tab", { name: "Shared" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Camera/ }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Microphone/ }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "All" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByText("Biology")).toBeInTheDocument();
    expect(screen.getByText("History")).toBeInTheDocument();
  });

  it("grid and list layouts actually differ and persist (mobile toggle)", async () => {
    const history = {
      ...notebook,
      id: "00000000-0000-4000-8000-000000000004",
      title: "History",
      updated_at: "2026-12-26T00:00:00Z",
    };
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [notebook, history] })),
    );
    const actor = userEvent.setup();
    const first = renderPage();
    expect(await screen.findByText("Biology")).toBeInTheDocument();

    // Grid is two columns at every width (it used to collapse to a
    // single column of row cards on phones, identical to list).
    const list = () => document.querySelector("ul[data-view]");
    expect(
      screen.getByRole("group", { name: "Notebook layout" }),
    ).toBeInTheDocument();
    expect(list()).toHaveAttribute("data-view", "grid");
    expect(list()?.className).toContain("grid-cols-2");

    await actor.click(screen.getByRole("button", { name: "List view" }));
    expect(list()).toHaveAttribute("data-view", "list");
    expect(list()?.className).toContain("space-y-2");
    expect(localStorage.getItem("pagr.notebooks.view")).toBe("list");

    // The persisted choice is the starting layout on the next visit.
    first.unmount();
    renderPage();
    expect(await screen.findByText("Biology")).toBeInTheDocument();
    expect(list()).toHaveAttribute("data-view", "list");
    expect(screen.getByRole("button", { name: "List view" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    await actor.click(screen.getByRole("button", { name: "Grid view" }));
    expect(list()).toHaveAttribute("data-view", "grid");
    expect(localStorage.getItem("pagr.notebooks.view")).toBe("grid");
  });

  it("opens settings and account menus from the clean header", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json({ items: [notebook] })),
    );
    const actor = userEvent.setup();
    renderPage();
    expect(await screen.findByText("Biology")).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: "Settings" }));
    expect(screen.getByRole("menu", { name: "Settings" })).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Connect a model" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("menuitemradio", { name: /Dark/ }),
    ).not.toBeInTheDocument();
    await actor.click(screen.getByRole("menuitem", { name: /Theme/ }));
    expect(
      screen.getByRole("menuitemradio", { name: /Dark/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitemradio", { name: /Light/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitemradio", { name: /Follow device/ }),
    ).toBeInTheDocument();

    await actor.click(screen.getByRole("button", { name: "Account" }));
    expect(screen.getByRole("menu", { name: "Account" })).toBeInTheDocument();
    expect(screen.getByText("ada@example.com")).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Profile" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Free")).toBeInTheDocument();
    expect(screen.queryByText("Premium soon")).not.toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Sign out" }),
    ).toBeInTheDocument();
  });
});

describe("recovery-code prompt (Stage 0.4)", () => {
  it("prompts a user with no recovery codes and can be dismissed", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        if (request.url.includes("/api/v1/me/recovery-codes")) {
          return json({ remaining: 0 });
        }
        return json({ items: [notebook] });
      }),
    );
    const actor = userEvent.setup();
    renderPage();

    expect(
      await screen.findByText(/You have no recovery codes yet/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Generate recovery codes" }),
    ).toHaveAttribute("href", "/app/account");

    await actor.click(
      screen.getByRole("button", { name: "Dismiss recovery-code reminder" }),
    );
    expect(
      screen.queryByText(/You have no recovery codes yet/),
    ).not.toBeInTheDocument();
    sessionStorage.clear();
  });

  it("stays hidden when the user has unused codes", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        if (request.url.includes("/api/v1/me/recovery-codes")) {
          return json({ remaining: 7 });
        }
        return json({ items: [notebook] });
      }),
    );
    renderPage();

    expect(await screen.findByText("Biology")).toBeInTheDocument();
    expect(
      screen.queryByText(/You have no recovery codes yet/),
    ).not.toBeInTheDocument();
  });
});
