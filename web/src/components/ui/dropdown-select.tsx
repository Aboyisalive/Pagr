// SPDX-License-Identifier: AGPL-3.0-only
import { Check, ChevronDown } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";

import { cn } from "@/lib/utils";

export interface DropdownSelectOption {
  value: string;
  label: string;
}

interface DropdownSelectProps {
  id?: string;
  /** Accessible name prefix, e.g. "Provider". The selected label is appended. */
  label: string;
  value: string;
  options: DropdownSelectOption[];
  onChange: (value: string) => void;
  className?: string;
  panelClassName?: string;
  align?: "left" | "right";
  disabled?: boolean;
}

/**
 * Select-only combobox (APG pattern) with a solid panel matching the
 * settings/account menus, replacing native <select> whose popup the
 * browser themes (translucent, off-brand). Keyboard: Enter/Space/
 * ArrowDown/ArrowUp open, arrows/Home/End move, typeahead jumps,
 * Enter/Space choose, Escape closes and returns focus, Tab closes.
 */
export function DropdownSelect({
  id,
  label,
  value,
  options,
  onChange,
  className,
  panelClassName,
  align = "left",
  disabled,
}: DropdownSelectProps) {
  const [open, setOpen] = useState(false);
  const [openUp, setOpenUp] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const optionRefs = useRef<(HTMLDivElement | null)[]>([]);
  const typeahead = useRef({ text: "", at: 0 });
  const listId = useId();
  const selectedIndex = Math.max(
    0,
    options.findIndex((option) => option.value === value),
  );
  const selected = options[selectedIndex];

  function openMenu(index: number) {
    const rect = buttonRef.current?.getBoundingClientRect();
    if (rect) {
      const panelHeight = Math.min(320, options.length * 44 + 16);
      setOpenUp(
        rect.bottom + panelHeight > window.innerHeight &&
          rect.top > panelHeight,
      );
    }
    setActiveIndex(index);
    setOpen(true);
  }

  function closeMenu(refocus: boolean) {
    setOpen(false);
    if (refocus) buttonRef.current?.focus();
  }

  function choose(index: number) {
    const option = options[index];
    if (!option) return;
    onChange(option.value);
    closeMenu(true);
  }

  useEffect(() => {
    if (!open) return;
    const active = optionRefs.current[activeIndex];
    active?.focus();
    if (typeof active?.scrollIntoView === "function") {
      active.scrollIntoView({ block: "nearest" });
    }
  }, [open, activeIndex]);

  useEffect(() => {
    if (!open) return;
    function onPointerDown(event: PointerEvent) {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    }
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [open]);

  function onButtonKeyDown(event: React.KeyboardEvent) {
    if (disabled) return;
    if (["Enter", " ", "ArrowDown"].includes(event.key)) {
      event.preventDefault();
      openMenu(selectedIndex);
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      openMenu(options.length - 1);
    }
  }

  function onOptionKeyDown(event: React.KeyboardEvent, index: number) {
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        setActiveIndex(Math.min(options.length - 1, index + 1));
        break;
      case "ArrowUp":
        event.preventDefault();
        setActiveIndex(Math.max(0, index - 1));
        break;
      case "Home":
        event.preventDefault();
        setActiveIndex(0);
        break;
      case "End":
        event.preventDefault();
        setActiveIndex(options.length - 1);
        break;
      case "Enter":
      case " ":
        event.preventDefault();
        choose(index);
        break;
      case "Escape":
        event.preventDefault();
        closeMenu(true);
        break;
      case "Tab":
        setOpen(false);
        break;
      default: {
        if (event.key.length !== 1) return;
        const now = Date.now();
        const text =
          now - typeahead.current.at < 600
            ? typeahead.current.text + event.key.toLowerCase()
            : event.key.toLowerCase();
        typeahead.current = { text, at: now };
        const match = options.findIndex((option) =>
          option.label.toLowerCase().startsWith(text),
        );
        if (match >= 0) setActiveIndex(match);
      }
    }
  }

  return (
    <div ref={rootRef} className="relative">
      <button
        ref={buttonRef}
        type="button"
        id={id}
        disabled={disabled}
        aria-label={selected ? `${label}: ${selected.label}` : label}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={listId}
        onClick={() => (open ? closeMenu(false) : openMenu(selectedIndex))}
        onKeyDown={onButtonKeyDown}
        className={cn(
          "flex min-h-11 w-full items-center justify-between gap-2 rounded-xl border border-input bg-transparent px-3 text-left text-sm font-medium text-foreground transition-colors hover:bg-muted/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-60",
          className,
        )}
      >
        <span className="min-w-0 truncate">{selected?.label}</span>
        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-4 shrink-0 text-muted-foreground transition-transform",
            open && "rotate-180",
          )}
        />
      </button>
      {open ? (
        <div
          id={listId}
          role="listbox"
          aria-label={label}
          className={cn(
            "absolute z-50 max-h-80 w-full min-w-56 overflow-y-auto rounded-2xl border border-border bg-background p-1.5 shadow-2xl",
            align === "right" ? "right-0" : "left-0",
            openUp
              ? "bottom-[calc(100%+0.375rem)]"
              : "top-[calc(100%+0.375rem)]",
            panelClassName,
          )}
        >
          {options.map((option, index) => {
            const isSelected = option.value === value;
            return (
              <div
                key={option.value}
                ref={(node) => {
                  optionRefs.current[index] = node;
                }}
                role="option"
                aria-selected={isSelected}
                tabIndex={-1}
                onClick={() => choose(index)}
                onMouseEnter={() => setActiveIndex(index)}
                onKeyDown={(event) => onOptionKeyDown(event, index)}
                className={cn(
                  "flex min-h-11 cursor-pointer items-center gap-2 rounded-xl px-3 text-sm font-medium outline-none",
                  index === activeIndex && "bg-muted",
                  isSelected && "text-foreground",
                )}
              >
                <span className="min-w-0 flex-1 truncate">{option.label}</span>
                {isSelected ? (
                  <Check aria-hidden="true" className="size-4 shrink-0" />
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
