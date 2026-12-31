// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { Markdown } from "@/components/Markdown";

describe("Markdown", () => {
  it("renders headings, bold, lists, code and tables; citations preserved", () => {
    render(
      <Markdown
        content={[
          "## Key idea",
          "",
          "Cells **divide** to grow [1], using `mitosis`.",
          "",
          "- First step",
          "- Second *step*",
          "",
          "1. One",
          "2. Two",
          "",
          "| Stage | What happens |",
          "| --- | --- |",
          "| Prophase | Chromosomes **condense** [1] |",
          "",
          "```",
          "const x = 1; // [1] stays literal in code",
          "```",
        ].join("\n")}
        renderCitation={(token) =>
          token === "[1]" ? <button type="button">1</button> : null
        }
      />,
    );
    expect(
      screen.getByRole("heading", { name: "Key idea" }),
    ).toBeInTheDocument();
    expect(screen.getByText("divide").tagName).toBe("STRONG");
    expect(screen.getByText("mitosis").tagName).toBe("CODE");
    expect(screen.getByText("First step").closest("li")).not.toBeNull();
    expect(screen.getByText("step").tagName).toBe("EM");
    expect(screen.getByText("One").closest("ol")).not.toBeNull();
    expect(screen.getByRole("table")).toBeInTheDocument();
    expect(screen.getByText("condense").tagName).toBe("STRONG");
    // Citation chips render in prose and table, not inside code.
    expect(screen.getAllByRole("button", { name: "1" })).toHaveLength(2);
    expect(screen.getByText(/stays literal in code/)).toBeInTheDocument();
    // No literal markdown markers leak through.
    expect(screen.queryByText(/\*\*/)).toBeNull();
    expect(screen.queryByText(/^##/)).toBeNull();
  });

  it("never renders raw HTML or unsafe links", () => {
    const { container } = render(
      <Markdown
        content={
          "Hello <script>alert(1)</script> [click](javascript:alert(1)) [ok](https://example.com)"
        }
      />,
    );
    expect(container.querySelector("script")).toBeNull();
    expect(screen.getByText(/<script>/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "click" })).toBeNull();
    expect(screen.getByRole("link", { name: "ok" })).toHaveAttribute(
      "href",
      "https://example.com",
    );
  });
  it("renders user highlights and an invisible citation anchor in markdown", () => {
    const content = "# Title\n\nCells **divide** to grow.\n\n- First";
    const start = content.indexOf("Title");
    const end = content.indexOf("grow.") + "grow.".length;
    const { container } = render(
      <Markdown
        content={content}
        marks={[
          {
            start,
            end,
            kind: "highlight",
            highlightId: "hl-1",
            color: "crimson",
          },
        ]}
        anchorOffset={start}
      />,
    );
    expect(screen.getByRole("heading", { name: "Title" })).toBeInTheDocument();
    expect(screen.getByText("divide").closest("strong")).not.toBeNull();
    const marks = [...container.querySelectorAll("mark.pagr-highlight")];
    expect(marks.length).toBeGreaterThan(1);
    expect(marks.map((m) => m.textContent).join(" ")).toContain("grow.");
    expect(container.querySelector("[data-citation-anchor]")).not.toBeNull();
    expect(container.querySelector("mark.pagr-highlight-citation")).toBeNull();
    expect(screen.queryByText(/^#/)).toBeNull();
    expect(screen.queryByText(/\*\*/)).toBeNull();
  });
});
