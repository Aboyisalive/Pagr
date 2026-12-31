// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { DropdownSelect } from "./dropdown-select";

function Harness() {
  const [value, setValue] = useState("recent");
  return (
    <DropdownSelect
      label="Sort notebooks"
      value={value}
      onChange={setValue}
      options={[
        { value: "recent", label: "Recently updated" },
        { value: "title", label: "Title A–Z" },
      ]}
    />
  );
}

describe("DropdownSelect", () => {
  it("opens a solid listbox and chooses with the mouse", async () => {
    const actor = userEvent.setup();
    render(<Harness />);
    const button = screen.getByRole("button", {
      name: "Sort notebooks: Recently updated",
    });
    await actor.click(button);
    expect(screen.getByRole("listbox")).toHaveClass("bg-background");
    expect(
      screen.getByRole("option", { name: "Recently updated" }),
    ).toHaveAttribute("aria-selected", "true");
    await actor.click(screen.getByRole("option", { name: "Title A–Z" }));
    expect(
      screen.getByRole("button", { name: "Sort notebooks: Title A–Z" }),
    ).toHaveFocus();
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("supports keyboard open, arrows, typeahead, choose and escape", async () => {
    const actor = userEvent.setup();
    render(<Harness />);
    const button = screen.getByRole("button", {
      name: "Sort notebooks: Recently updated",
    });
    button.focus();
    await actor.keyboard("{ArrowDown}");
    expect(
      screen.getByRole("option", { name: "Recently updated" }),
    ).toHaveFocus();
    await actor.keyboard("{ArrowDown}{Enter}");
    expect(
      screen.getByRole("button", { name: "Sort notebooks: Title A–Z" }),
    ).toHaveFocus();

    await actor.keyboard("{Enter}");
    await actor.keyboard("r");
    expect(
      screen.getByRole("option", { name: "Recently updated" }),
    ).toHaveFocus();
    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Sort notebooks: Title A–Z" }),
    ).toHaveFocus();
  });
});
