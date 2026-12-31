// SPDX-License-Identifier: AGPL-3.0-only
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { useModalDialog } from "./useModalDialog";

afterEach(() => {
  document.body.style.overflow = "";
  document.body.style.paddingRight = "";
});

function Harness({
  onEscape,
  returnFocus,
  showTrigger = true,
  withFallback = false,
}: {
  onEscape?: () => void;
  returnFocus?: boolean;
  showTrigger?: boolean;
  withFallback?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const fallbackRef = useRef<HTMLHeadingElement>(null);
  const { dialogRef, suppressReturnFocus } = useModalDialog({
    open,
    onEscape: () => {
      onEscape?.();
      setOpen(false);
    },
    returnFocus,
    fallbackFocusRef: withFallback ? fallbackRef : undefined,
  });
  return (
    <div>
      {showTrigger ? (
        <button type="button" onClick={() => setOpen(true)}>
          Open dialog
        </button>
      ) : null}
      <button type="button">Behind the modal</button>
      <h2 ref={fallbackRef} tabIndex={-1}>
        Fallback heading
      </h2>
      {open ? (
        <div ref={dialogRef} role="dialog" aria-modal="true" tabIndex={-1}>
          <button type="button">First</button>
          <input aria-label="Field" />
          <button
            type="button"
            onClick={() => {
              suppressReturnFocus();
              setOpen(false);
            }}
          >
            Hand focus elsewhere
          </button>
          <button type="button" onClick={() => setOpen(false)}>
            Close
          </button>
        </div>
      ) : null}
    </div>
  );
}

describe("useModalDialog", () => {
  it("focuses inside, traps Tab both ways, locks scroll, and returns focus on Escape", async () => {
    document.body.style.overflow = "auto";
    const onEscape = vi.fn();
    const actor = userEvent.setup();
    render(<Harness onEscape={onEscape} />);
    const trigger = screen.getByRole("button", { name: "Open dialog" });
    await actor.click(trigger);

    const dialog = screen.getByRole("dialog");
    expect(screen.getByRole("button", { name: "First" })).toHaveFocus();
    expect(document.body.style.overflow).toBe("hidden");

    // Tab wraps at the end; Shift+Tab wraps at the start.
    screen.getByRole("button", { name: "Close" }).focus();
    await actor.tab();
    expect(screen.getByRole("button", { name: "First" })).toHaveFocus();
    await actor.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Close" })).toHaveFocus();
    for (let i = 0; i < 8; i += 1) {
      await actor.tab();
      expect(dialog.contains(document.activeElement)).toBe(true);
    }

    await actor.keyboard("{Escape}");
    expect(onEscape).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(document.body.style.overflow).toBe("auto");
  });

  it("recaptures focus that escapes behind the modal", async () => {
    const actor = userEvent.setup();
    render(<Harness />);
    await actor.click(screen.getByRole("button", { name: "Open dialog" }));

    const field = screen.getByLabelText("Field");
    await actor.click(field);
    expect(field).toHaveFocus();

    // Programmatic focus behind the modal is pulled back to where
    // the user last was inside it.
    screen.getByRole("button", { name: "Behind the modal" }).focus();
    expect(field).toHaveFocus();

    // Focus lost to <body> (backdrop click) is recaptured by Tab.
    field.blur();
    expect(document.activeElement).toBe(document.body);
    await actor.tab();
    expect(screen.getByRole("button", { name: "First" })).toHaveFocus();
    (document.activeElement as HTMLElement).blur();
    await actor.tab({ shift: true });
    expect(screen.getByRole("button", { name: "Close" })).toHaveFocus();
  });

  it("does not steal focus on re-render, and Escape uses the latest callback", async () => {
    const firstEscape = vi.fn();
    const secondEscape = vi.fn();
    const actor = userEvent.setup();
    const { rerender } = render(<Harness onEscape={firstEscape} />);
    await actor.click(screen.getByRole("button", { name: "Open dialog" }));

    const field = screen.getByLabelText("Field");
    await actor.type(field, "typing");
    // A parent re-render (fresh inline callbacks) must not re-run
    // initial focus and yank the user out of the field.
    rerender(<Harness onEscape={secondEscape} />);
    expect(field).toHaveFocus();
    expect(field).toHaveValue("typing");

    await actor.keyboard("{Escape}");
    expect(firstEscape).not.toHaveBeenCalled();
    expect(secondEscape).toHaveBeenCalledTimes(1);
  });

  it("honours the return-focus opt-outs", async () => {
    const actor = userEvent.setup();
    const { unmount } = render(<Harness />);
    const trigger = screen.getByRole("button", { name: "Open dialog" });
    await actor.click(trigger);
    // Ask/OAuth path: the caller hands focus elsewhere on close.
    await actor.click(
      screen.getByRole("button", { name: "Hand focus elsewhere" }),
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(trigger).not.toHaveFocus();
    unmount();

    render(<Harness returnFocus={false} />);
    const trigger2 = screen.getByRole("button", { name: "Open dialog" });
    await actor.click(trigger2);
    await actor.click(screen.getByRole("button", { name: "Close" }));
    expect(trigger2).not.toHaveFocus();
  });

  it("falls back when the trigger is gone by close time", async () => {
    const actor = userEvent.setup();
    const { rerender } = render(<Harness withFallback />);
    await actor.click(screen.getByRole("button", { name: "Open dialog" }));
    expect(screen.getByRole("dialog")).toBeInTheDocument();

    // The trigger's card is deleted while the dialog is open.
    rerender(<Harness withFallback showTrigger={false} />);
    await actor.click(screen.getByRole("button", { name: "Close" }));
    expect(
      screen.getByRole("heading", { name: "Fallback heading" }),
    ).toHaveFocus();
  });

  it("only the topmost stacked dialog traps and answers Escape", async () => {
    function Stacked() {
      const [outer, setOuter] = useState(false);
      const [inner, setInner] = useState(false);
      const outerDialog = useModalDialog({
        open: outer,
        onEscape: () => setOuter(false),
      });
      const innerDialog = useModalDialog({
        open: inner,
        onEscape: () => setInner(false),
      });
      return (
        <div>
          <button type="button" onClick={() => setOuter(true)}>
            Open outer
          </button>
          {outer ? (
            <div
              ref={outerDialog.dialogRef}
              role="dialog"
              aria-label="Outer"
              tabIndex={-1}
            >
              <button type="button" onClick={() => setInner(true)}>
                Open inner
              </button>
              <button type="button" onClick={() => setOuter(false)}>
                Close outer
              </button>
            </div>
          ) : null}
          {inner ? (
            <div
              ref={innerDialog.dialogRef}
              role="dialog"
              aria-label="Inner"
              tabIndex={-1}
            >
              <button type="button">Inner first</button>
              <button type="button" onClick={() => setInner(false)}>
                Close inner
              </button>
            </div>
          ) : null}
        </div>
      );
    }

    const actor = userEvent.setup();
    render(<Stacked />);
    await actor.click(screen.getByRole("button", { name: "Open outer" }));
    const openInner = screen.getByRole("button", { name: "Open inner" });
    await actor.click(openInner);
    expect(screen.getByRole("button", { name: "Inner first" })).toHaveFocus();
    expect(document.body.style.overflow).toBe("hidden");

    // Tab stays in the inner dialog, Escape closes only the inner
    // one, and focus returns into the outer dialog.
    screen.getByRole("button", { name: "Close inner" }).focus();
    await actor.tab();
    expect(screen.getByRole("button", { name: "Inner first" })).toHaveFocus();
    await actor.keyboard("{Escape}");
    expect(
      screen.queryByRole("dialog", { name: "Inner" }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "Outer" })).toBeInTheDocument();
    expect(openInner).toHaveFocus();
    // Still locked by the outer dialog.
    expect(document.body.style.overflow).toBe("hidden");

    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(document.body.style.overflow).toBe("");
  });

  it("inerts the background while open and releases it before returning focus", async () => {
    const actor = userEvent.setup();
    render(<Harness />);
    const trigger = screen.getByRole("button", { name: "Open dialog" });
    const behind = screen.getByText("Behind the modal");
    expect(behind).not.toHaveAttribute("inert");

    await actor.click(trigger);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    // Background siblings of the dialog (by DOM, not role: inert
    // content leaves the accessibility tree) are inert while open.
    expect(behind).toHaveAttribute("inert");
    expect(trigger).toHaveAttribute("inert");

    await actor.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(behind).not.toHaveAttribute("inert");
    expect(trigger).not.toHaveAttribute("inert");
    // Focus returned to the trigger, which is only possible once
    // its inert was released.
    expect(trigger).toHaveFocus();
  });

  it("keeps the background inert until every stacked dialog closes", async () => {
    function Stacked() {
      const [outer, setOuter] = useState(false);
      const [inner, setInner] = useState(false);
      const outerDialog = useModalDialog({
        open: outer,
        onEscape: () => setOuter(false),
      });
      const innerDialog = useModalDialog({
        open: inner,
        onEscape: () => setInner(false),
      });
      return (
        <div>
          <button type="button" onClick={() => setOuter(true)}>
            Open outer
          </button>
          {outer ? (
            <div
              ref={outerDialog.dialogRef}
              role="dialog"
              aria-label="Outer"
              tabIndex={-1}
            >
              <button type="button" onClick={() => setInner(true)}>
                Open inner
              </button>
              <button type="button" onClick={() => setOuter(false)}>
                Close outer
              </button>
            </div>
          ) : null}
          {inner ? (
            <div
              ref={innerDialog.dialogRef}
              role="dialog"
              aria-label="Inner"
              tabIndex={-1}
            >
              <button type="button">Inner first</button>
              <button type="button" onClick={() => setInner(false)}>
                Close inner
              </button>
            </div>
          ) : null}
        </div>
      );
    }

    const actor = userEvent.setup();
    render(<Stacked />);
    const openOuter = screen.getByRole("button", { name: "Open outer" });
    await actor.click(openOuter);
    // Hold element references: once inert, role queries may no
    // longer find these elements (they have left the a11y tree).
    const outerDialog = screen.getByRole("dialog", { name: "Outer" });
    const openInner = screen.getByRole("button", { name: "Open inner" });
    expect(openOuter).toHaveAttribute("inert");
    expect(outerDialog).not.toHaveAttribute("inert");

    await actor.click(openInner);
    expect(screen.getByRole("dialog", { name: "Inner" })).toBeInTheDocument();
    expect(openOuter).toHaveAttribute("inert");
    expect(outerDialog).toHaveAttribute("inert");

    // Closing the inner dialog releases only its own holds: the
    // outer dialog becomes usable again, the background stays inert.
    await actor.keyboard("{Escape}");
    expect(
      screen.queryByRole("dialog", { name: "Inner" }),
    ).not.toBeInTheDocument();
    expect(outerDialog).not.toHaveAttribute("inert");
    expect(openOuter).toHaveAttribute("inert");
    expect(openInner).toHaveFocus();

    await actor.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(openOuter).not.toHaveAttribute("inert");
    expect(outerDialog).not.toHaveAttribute("inert");
  });

  it("leaves an element that was already inert inert after close", async () => {
    const actor = userEvent.setup();
    render(<Harness />);
    const behind = screen.getByText("Behind the modal");
    behind.setAttribute("inert", "");

    await actor.click(screen.getByRole("button", { name: "Open dialog" }));
    expect(behind).toHaveAttribute("inert");

    await actor.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    // Pre-existing inert state is not ours to remove.
    expect(behind).toHaveAttribute("inert");
  });
});
