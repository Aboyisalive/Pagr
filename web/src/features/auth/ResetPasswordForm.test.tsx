// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { ResetPasswordForm } from "./ResetPasswordForm";

function renderReset() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/reset-password"]}>
        <Routes>
          <Route path="/reset-password" element={<ResetPasswordForm />} />
          <Route path="/sign-in" element={<p>Sign in screen</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("reset password with a recovery code (Stage 0.4)", () => {
  it("validates before calling the API", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderReset();

    await actor.click(screen.getByRole("button", { name: "Reset password" }));

    expect(
      await screen.findByText("Enter your email address."),
    ).toBeInTheDocument();
    expect(screen.getByText("Enter your recovery code.")).toBeInTheDocument();
    expect(screen.getByText("Enter your password.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("posts email + code + new password and routes to sign-in on success", async () => {
    const fetchMock = vi.fn(async (request: Request) => {
      void request;
      return new Response(null, { status: 204 });
    });
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderReset();

    await actor.type(screen.getByLabelText("Email"), "ada@example.com");
    await actor.type(screen.getByLabelText("Recovery code"), "AAAA-BBBB-CCCC");
    await actor.type(
      screen.getByLabelText("New password"),
      "not-a-real-new-password-fixture",
    );
    await actor.click(screen.getByRole("button", { name: "Reset password" }));

    expect(await screen.findByText("Sign in screen")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const request = fetchMock.mock.calls[0]![0] as Request;
    expect(new URL(request.url).pathname).toBe("/api/v1/auth/reset-password");
    expect(request.method).toBe("POST");
    expect(request.headers.get("X-Pagr-CSRF")).toBeTruthy();
    await expect(request.clone().json()).resolves.toEqual({
      email: "ada@example.com",
      recovery_code: "AAAA-BBBB-CCCC",
      new_password: "not-a-real-new-password-fixture",
    });
  });

  it("shows the uniform API error on failure", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        Response.json(
          {
            type: "about:blank",
            title: "Unauthorized",
            status: 401,
            detail: "invalid email or recovery code",
          },
          {
            status: 401,
            headers: { "Content-Type": "application/problem+json" },
          },
        ),
      ),
    );
    const actor = userEvent.setup();
    renderReset();

    await actor.type(screen.getByLabelText("Email"), "ada@example.com");
    await actor.type(screen.getByLabelText("Recovery code"), "AAAA-BBBB-CCCC");
    await actor.type(
      screen.getByLabelText("New password"),
      "not-a-real-new-password-fixture",
    );
    await actor.click(screen.getByRole("button", { name: "Reset password" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("invalid email or recovery code");
    expect(screen.queryByText("Sign in screen")).not.toBeInTheDocument();
  });
});
