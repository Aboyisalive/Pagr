// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it } from "vitest";

import "@/i18n";
import { LandingPage } from "./LandingPage";

describe("LandingPage", () => {
  it("renders hero, features and CTA links", () => {
    render(
      <MemoryRouter>
        <LandingPage />
      </MemoryRouter>,
    );
    expect(
      screen.getByRole("heading", { name: /every answer, cited/i }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Cited answers" }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("link", { name: /start free/i })[0],
    ).toHaveAttribute("href", "/sign-up");
    expect(
      screen.getByRole("region", { name: "PaGR features" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("tab", { name: /highlight and ask/i }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute(
      "href",
      "/sign-in",
    );
    expect(
      screen.getByRole("heading", { name: /one notebook\. four moves\./i }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: /free, honestly/i }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Questions" }),
    ).toBeInTheDocument();
    expect(screen.getByText(/do i need an ai account/i)).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: /switch to (light|dark) theme/i }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("img", { name: "PaGR" })[0]).toHaveAttribute(
      "src",
      expect.stringMatching(/logo-mono-(black|white)\.png/),
    );
  });
});
