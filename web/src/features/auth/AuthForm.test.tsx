// SPDX-License-Identifier: AGPL-3.0-only
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

import "@/i18n";
import { AuthForm } from "./AuthForm";

function renderSignIn() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/sign-in"]}>
        <AuthForm mode="sign-in" />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const user = {
  id: "00000000-0000-4000-8000-000000000001",
  email: "ada@example.com",
  display_name: "Ada",
  ui_language: "en",
  created_at: "2026-12-27T00:00:00Z",
  updated_at: "2026-12-27T00:00:00Z",
};

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("sign-in form", () => {
  it("renders labelled email and password fields with a submit button", () => {
    renderSignIn();
    expect(screen.getByLabelText("Email")).toBeInTheDocument();
    expect(screen.getByLabelText("Password")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "PaGR" })).toBeInTheDocument();
  });

  it("validates before calling the API", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderSignIn();

    await actor.click(screen.getByRole("button", { name: "Sign in" }));

    expect(
      await screen.findByText("Enter your email address."),
    ).toBeInTheDocument();
    expect(screen.getByText("Enter your password.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("submits to the login endpoint with the CSRF header and credentials", async () => {
    const fetchMock = vi.fn(async (request: Request) => {
      void request;
      return Response.json(user, { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderSignIn();

    await actor.type(screen.getByLabelText("Email"), "ada@example.com");
    await actor.type(screen.getByLabelText("Password"), "not-a-real-password-test-fixture");
    await actor.click(screen.getByRole("button", { name: "Sign in" }));

    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    const request = fetchMock.mock.calls[0]![0];
    expect(new URL(request.url).pathname).toBe("/api/v1/auth/login");
    expect(request.method).toBe("POST");
    expect(request.headers.get("X-Pagr-CSRF")).toBeTruthy();
    expect(request.credentials).toBe("include");
    await expect(request.clone().json()).resolves.toEqual({
      email: "ada@example.com",
      password: "not-a-real-password-test-fixture",
    });
  });

  it("shows the problem-details error when sign-in fails", async () => {
    const fetchMock = vi.fn(async () =>
      Response.json(
        {
          type: "about:blank",
          title: "Unauthorized",
          status: 401,
          detail: "Invalid email or password.",
        },
        {
          status: 401,
          headers: { "Content-Type": "application/problem+json" },
        },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);
    const actor = userEvent.setup();
    renderSignIn();

    await actor.type(screen.getByLabelText("Email"), "ada@example.com");
    await actor.type(screen.getByLabelText("Password"), "wrong password");
    await actor.click(screen.getByRole("button", { name: "Sign in" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Invalid email or password.");
  });
});
