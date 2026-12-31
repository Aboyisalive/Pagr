// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { AccountSettings } from "./AccountSettings";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

const exportBody = {
  exported_at: "2026-12-30T00:00:00Z",
  user: {
    id: "00000000-0000-4000-8000-000000000001",
    email: "ada@example.com",
    display_name: "Ada",
    ui_language: "en",
    auto_summarize: false,
    created_at: "2026-12-27T00:00:00Z",
    updated_at: "2026-12-27T00:00:00Z",
  },
  notebooks: [],
};

function renderSettings() {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/app/connect"]}>
        <Routes>
          <Route path="/app/connect" element={<AccountSettings />} />
          <Route path="/sign-in" element={<p>Signed out — please sign in</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("account export (Phase 12)", () => {
  it("downloads pagr-export.json from GET /api/v1/me/export", async () => {
    const urls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        urls.push(request.url);
        return json(exportBody);
      }),
    );
    const createObjectURL = vi.fn<(blob: Blob) => string>(
      () => "blob:pagr-export",
    );
    const revokeObjectURL = vi.fn();
    Object.defineProperty(window.URL, "createObjectURL", {
      value: createObjectURL,
      configurable: true,
    });
    Object.defineProperty(window.URL, "revokeObjectURL", {
      value: revokeObjectURL,
      configurable: true,
    });
    let downloadName: string | undefined;
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      downloadName = this.download;
    });

    const actor = userEvent.setup();
    renderSettings();
    await actor.click(screen.getByRole("button", { name: "Export my data" }));

    expect(
      await screen.findByText("Your export has downloaded."),
    ).toBeInTheDocument();
    expect(urls.some((u) => u.includes("/api/v1/me/export"))).toBe(true);
    expect(createObjectURL).toHaveBeenCalledTimes(1);
    const blob = createObjectURL.mock.calls[0]?.[0];
    expect(blob).toBeInstanceOf(Blob);
    expect(downloadName).toBe("pagr-export.json");
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:pagr-export");
  });

  it("shows an error and downloads nothing when the export fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        json(
          {
            type: "about:blank",
            title: "Internal error",
            status: 500,
            detail: "export failed",
          },
          500,
        ),
      ),
    );
    const createObjectURL = vi.fn(() => "blob:pagr-export");
    Object.defineProperty(window.URL, "createObjectURL", {
      value: createObjectURL,
      configurable: true,
    });
    Object.defineProperty(window.URL, "revokeObjectURL", {
      value: vi.fn(),
      configurable: true,
    });

    const actor = userEvent.setup();
    renderSettings();
    await actor.click(screen.getByRole("button", { name: "Export my data" }));

    expect(
      await screen.findByText(/couldn't prepare your export/),
    ).toBeInTheDocument();
    expect(createObjectURL).not.toHaveBeenCalled();
  });
});

describe("delete account (Phase 12)", () => {
  it("requires the password and the confirmation checkbox, traps focus, and returns focus on Escape", async () => {
    const actor = userEvent.setup();
    renderSettings();
    const trigger = screen.getByRole("button", { name: "Delete account" });
    await actor.click(trigger);

    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete your account?",
    });
    const describedBy = dialog.getAttribute("aria-describedby");
    expect(describedBy).toBeTruthy();
    const body = document.getElementById(describedBy as string);
    expect(body?.textContent).toMatch(/permanently deletes/);
    expect(body?.textContent).toMatch(
      /notebooks, sources, notes, highlights, outputs and connections/,
    );

    // Two "Delete account" buttons exist (trigger + dialog); the
    // scary one inside the dialog starts disabled.
    const confirmButton = within(dialog).getByRole("button", {
      name: "Delete account",
    });
    expect(confirmButton).toBeDisabled();

    await actor.type(
      screen.getByLabelText("Current password"),
      "test-password-1",
    );
    expect(confirmButton).toBeDisabled();
    await actor.click(
      screen.getByLabelText(/I understand this permanently deletes/),
    );
    expect(confirmButton).toBeEnabled();

    // Focus is trapped: tabbing past the ends wraps inside the dialog.
    for (let i = 0; i < 12; i += 1) {
      await actor.tab();
      expect(dialog.contains(document.activeElement)).toBe(true);
    }

    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(document.activeElement).toBe(trigger);
  });

  it("shows a wrong-password error and deletes nothing on a 401", async () => {
    const methods: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        methods.push(request.method);
        return json(
          {
            type: "about:blank",
            title: "Unauthorized",
            status: 401,
            detail: "current password is incorrect",
          },
          401,
        );
      }),
    );
    const actor = userEvent.setup();
    renderSettings();
    await actor.click(screen.getByRole("button", { name: "Delete account" }));
    await actor.type(
      await screen.findByLabelText("Current password"),
      "wrong-test-password",
    );
    await actor.click(
      screen.getByLabelText(/I understand this permanently deletes/),
    );
    const dialog = screen.getByRole("alertdialog");
    await actor.click(
      within(dialog).getByRole("button", { name: "Delete account" }),
    );

    expect(
      await screen.findByText(/password isn't correct\. Nothing was deleted/),
    ).toBeInTheDocument();
    // Stage 0.4 adds a recovery-status GET on mount; the delete
    // itself must still be exactly one DELETE.
    expect(methods.filter((m) => m === "DELETE")).toEqual(["DELETE"]);
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(
      screen.queryByText("Signed out — please sign in"),
    ).not.toBeInTheDocument();
  });

  it("deletes with the confirmed password, sends the CSRF header, and routes to sign-in", async () => {
    const seen: {
      method: string;
      url: string;
      body: string;
      csrf: string | null;
    }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        seen.push({
          method: request.method,
          url: request.url,
          body: request.method === "GET" ? "" : await request.text(),
          csrf: request.headers.get("x-pagr-csrf"),
        });
        return new Response(null, { status: 204 });
      }),
    );
    const actor = userEvent.setup();
    renderSettings();
    await actor.click(screen.getByRole("button", { name: "Delete account" }));
    await actor.type(
      await screen.findByLabelText("Current password"),
      "correct-test-password",
    );
    await actor.click(
      screen.getByLabelText(/I understand this permanently deletes/),
    );
    await actor.click(
      within(screen.getByRole("alertdialog")).getByRole("button", {
        name: "Delete account",
      }),
    );

    expect(
      await screen.findByText("Signed out — please sign in"),
    ).toBeInTheDocument();
    const deletes = seen.filter((r) => r.method === "DELETE");
    expect(deletes).toHaveLength(1);
    expect(deletes[0]?.url).toContain("/api/v1/me");
    expect(deletes[0]?.csrf).toBeTruthy();
    expect(JSON.parse(deletes[0]?.body ?? "{}")).toEqual({
      password: "correct-test-password",
    });
  });
});

describe("recovery codes (Stage 0.4)", () => {
  const codes = [
    "AAAA-BBBB-CCCC",
    "DDDD-EEEE-FFFF",
    "GGGG-HHHH-JJJJ",
    "KKKK-MMMM-NNNN",
    "PPPP-QQQQ-RRRR",
    "SSSS-TTTT-VVVV",
    "WWWW-XXXX-YYYY",
    "ZZZZ-2222-3333",
    "4444-5555-6666",
    "7777-8888-9999",
  ];

  it("prompts a user with no codes, rejects a wrong password, then shows the new set once", async () => {
    let remaining = 0;
    let generateAttempts = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (request: Request) => {
        const path = new URL(request.url).pathname;
        if (path === "/api/v1/me/recovery-codes" && request.method === "GET") {
          return json({ remaining });
        }
        if (path === "/api/v1/me/recovery-codes" && request.method === "POST") {
          generateAttempts += 1;
          const body = (await request.clone().json()) as {
            password: string;
          };
          if (body.password !== "correct-test-password") {
            return json(
              {
                type: "about:blank",
                title: "Unauthorized",
                status: 401,
                detail: "current password is incorrect",
              },
              401,
            );
          }
          remaining = 10;
          return json({ recovery_codes: codes, remaining: 10 }, 201);
        }
        return json({}, 404);
      }),
    );

    const actor = userEvent.setup();
    renderSettings();

    // Existing alpha user with no codes is prompted plainly.
    expect(
      await screen.findByText(/You have no recovery codes yet/),
    ).toBeInTheDocument();

    const passwordInput = screen.getByLabelText(
      "Current password to generate codes",
    );
    await actor.type(passwordInput, "wrong-test-password");
    await actor.click(
      screen.getByRole("button", { name: "Generate recovery codes" }),
    );
    expect(
      await screen.findByText(/existing codes still work/),
    ).toBeInTheDocument();
    expect(screen.queryByText(codes[0] as string)).not.toBeInTheDocument();

    await actor.clear(passwordInput);
    await actor.type(passwordInput, "correct-test-password");
    await actor.click(
      screen.getByRole("button", { name: "Generate recovery codes" }),
    );

    expect(await screen.findByText(codes[0] as string)).toBeInTheDocument();
    for (const code of codes) {
      expect(screen.getByText(code)).toBeInTheDocument();
    }
    expect(
      screen.getByRole("button", { name: "Copy all codes" }),
    ).toBeInTheDocument();
    expect(generateAttempts).toBe(2);
    // Status refetch after generation shows the new remaining count.
    expect(
      await screen.findByText("10 unused recovery codes"),
    ).toBeInTheDocument();
  });
});
