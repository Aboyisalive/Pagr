// SPDX-License-Identifier: AGPL-3.0-only
import { useCallback, useLayoutEffect, useRef, type RefObject } from "react";

export interface UseModalDialogOptions {
  /** Whether the dialog is currently open (mounted dialogs pass true). */
  open: boolean;
  /**
   * Called on Escape while this is the topmost dialog. Omit to leave
   * Escape alone. Guards (e.g. "not while a delete is pending") belong
   * in the callback, which is always read at its latest render.
   */
  onEscape?: () => void;
  /**
   * Element to focus when the dialog opens. Defaults to the first
   * focusable element in the dialog, keeping focus that is already
   * inside (e.g. from autoFocus) where it is.
   */
  initialFocusRef?: RefObject<HTMLElement | null>;
  /**
   * Return focus to the element that had it before the dialog opened
   * when it closes. Defaults to true; pass false for dialogs whose
   * close always hands focus somewhere else. For a close path that
   * only sometimes does (Ask, OAuth continue), call the returned
   * suppressReturnFocus() on that path instead.
   */
  returnFocus?: boolean;
  /**
   * Explicit return target, resolved at close time. Use when the
   * trigger is not the previously focused element (it was removed
   * with a menu, or a click never focused it). Returning null or a
   * disconnected element falls through to the captured element and
   * then to fallbackFocusRef.
   */
  returnFocusTo?: () => HTMLElement | null | undefined;
  /**
   * Last-resort return target when the trigger no longer exists —
   * e.g. the notebook card whose kebab opened a delete dialog has
   * itself been deleted. Should be an element that always exists,
   * such as the page heading (tabIndex={-1}).
   */
  fallbackFocusRef?: RefObject<HTMLElement | null>;
}

const FOCUSABLE_SELECTOR = [
  "a[href]",
  "button:not([disabled])",
  "input:not([disabled]):not([type='hidden'])",
  "select:not([disabled])",
  "textarea:not([disabled])",
  "summary",
  "[tabindex]:not([tabindex='-1'])",
  "[contenteditable]:not([contenteditable='false'])",
].join(", ");

function isFocusable(element: HTMLElement): boolean {
  if (element.hasAttribute("disabled")) return false;
  if (element.closest("[hidden], [aria-hidden='true']")) return false;
  const style = window.getComputedStyle(element);
  return style.display !== "none" && style.visibility !== "hidden";
}

function focusableIn(dialog: HTMLElement): HTMLElement[] {
  return Array.from(
    dialog.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
  ).filter(isFocusable);
}

// Background scroll lock, reference-counted so stacked dialogs do not
// unlock each other. The first lock remembers the body's inline
// styles and compensates for the disappearing scrollbar so the page
// behind the dialog does not shift sideways.
let scrollLockCount = 0;
let savedOverflow = "";
let savedRootOverflow = "";
let savedPaddingRight = "";

function lockScroll() {
  if (scrollLockCount === 0) {
    savedOverflow = document.body.style.overflow;
    savedRootOverflow = document.documentElement.style.overflow;
    savedPaddingRight = document.body.style.paddingRight;
    document.body.style.overflow = "hidden";
    // Some mobile browsers scroll the root element instead of body.
    document.documentElement.style.overflow = "hidden";
    const scrollbarWidth =
      window.innerWidth - document.documentElement.clientWidth;
    if (savedOverflow !== "hidden" && scrollbarWidth > 0) {
      const current =
        Number.parseFloat(
          window.getComputedStyle(document.body).paddingRight,
        ) || 0;
      document.body.style.paddingRight = `${current + scrollbarWidth}px`;
    }
  }
  scrollLockCount += 1;
}

function unlockScroll() {
  scrollLockCount -= 1;
  if (scrollLockCount <= 0) {
    scrollLockCount = 0;
    document.body.style.overflow = savedOverflow;
    document.documentElement.style.overflow = savedRootOverflow;
    document.body.style.paddingRight = savedPaddingRight;
  }
}

// Background `inert`, reference-counted per element (like the scroll
// lock) so stacked dialogs keep the background inert until every one
// closes, and an element that was inert before any dialog opened
// stays inert afterwards. The focus trap alone cannot keep keyboard
// or assistive-tech users out of the background (inert also removes
// it from sequential focus navigation and the accessibility tree);
// `inert` does.
interface InertEntry {
  count: number;
  wasInert: boolean;
}

const inertEntries = new Map<HTMLElement, InertEntry>();
// Non-rendered elements are never focusable background; inerting
// them is pointless and (for <link>/<style>) could disturb loading.
const INERT_SKIP_TAGS = new Set(["SCRIPT", "STYLE", "LINK"]);

function retainInert(element: HTMLElement) {
  const entry = inertEntries.get(element);
  if (entry) {
    entry.count += 1;
    return;
  }
  const wasInert = element.hasAttribute("inert");
  inertEntries.set(element, { count: 1, wasInert });
  if (!wasInert) element.setAttribute("inert", "");
}

function releaseInert(element: HTMLElement) {
  const entry = inertEntries.get(element);
  if (!entry) return;
  entry.count -= 1;
  if (entry.count > 0) return;
  inertEntries.delete(element);
  if (!entry.wasInert) element.removeAttribute("inert");
}

/**
 * Inert everything that is not the dialog or one of its ancestors.
 * Dialogs may exist anywhere (inside #root, or portalled straight
 * to <body>), so walk from the dialog up to <body> and inert each
 * ancestor's other children — those subtrees are exactly the
 * background, at every level. Returns the inerted elements so the
 * caller can release them on close.
 */
function inertBackground(dialog: HTMLElement): HTMLElement[] {
  if (!document.body) return [];
  const targets: HTMLElement[] = [];
  let node: HTMLElement = dialog;
  while (node !== document.body && node.parentElement) {
    const parent = node.parentElement as HTMLElement;
    for (const child of Array.from(parent.children)) {
      if (child === node || !(child instanceof HTMLElement)) continue;
      if (INERT_SKIP_TAGS.has(child.tagName)) continue;
      targets.push(child);
    }
    node = parent;
  }
  for (const target of targets) retainInert(target);
  return targets;
}

function releaseBackground(targets: HTMLElement[]) {
  for (const target of targets) releaseInert(target);
}

// Open dialogs, innermost last. Only the topmost traps Tab, recaptures
// stray focus, and answers Escape; a dialog underneath stays quiet
// until the one above it closes.
const dialogStack: object[] = [];

/**
 * Shared modal behaviour for the app's hand-rolled dialogs: initial
 * focus, a Tab trap with focus recapture, Escape, background scroll
 * lock, inert background, and focus return on close.
 *
 * Attach the returned dialogRef to the element with role="dialog" /
 * "alertdialog" (give it tabIndex={-1} so it can hold focus when it
 * has no focusable children).
 *
 * The behaviour is keyed only on `open`: callbacks and refs are read
 * through a ref at event time, so re-renders with fresh inline
 * callbacks never re-run initial focus and steal it from wherever
 * the user has tabbed or typed to.
 */
export function useModalDialog<T extends HTMLElement = HTMLDivElement>(
  options: UseModalDialogOptions,
) {
  const dialogRef = useRef<T>(null);
  const optionsRef = useRef(options);
  const suppressedRef = useRef(false);

  useLayoutEffect(() => {
    optionsRef.current = options;
  });

  const { open } = options;

  useLayoutEffect(() => {
    if (!open) return;
    const dialog = dialogRef.current;
    const token = {};
    dialogStack.push(token);
    const isTopmost = () => dialogStack[dialogStack.length - 1] === token;

    const active = document.activeElement;
    const previouslyFocused =
      active instanceof HTMLElement &&
      active !== document.body &&
      !(dialog && dialog.contains(active))
        ? active
        : null;

    suppressedRef.current = false;
    lockScroll();
    // Inert the background before moving focus inside, so focus can
    // never land (or stay) on inert content while the dialog is open.
    const inerted = dialog ? inertBackground(dialog) : [];

    let lastFocusedInside: HTMLElement | null = null;
    const focusEdge = (last: boolean) => {
      const items = dialog ? focusableIn(dialog) : [];
      const target = last ? items[items.length - 1] : items[0];
      if (target) {
        lastFocusedInside = target;
        target.focus();
      } else {
        dialog?.focus();
      }
    };

    const initial = optionsRef.current.initialFocusRef?.current;
    if (initial && dialog?.contains(initial) && isFocusable(initial)) {
      lastFocusedInside = initial;
      initial.focus();
    } else if (
      dialog &&
      active instanceof HTMLElement &&
      active !== dialog &&
      dialog.contains(active)
    ) {
      // Focus is already inside (autoFocus): leave it there.
      lastFocusedInside = active;
    } else {
      focusEdge(false);
    }

    const onKeyDown = (event: KeyboardEvent) => {
      if (!isTopmost() || !dialog) return;
      if (event.key === "Escape") {
        const onEscape = optionsRef.current.onEscape;
        if (onEscape) {
          event.preventDefault();
          event.stopPropagation();
          onEscape();
        }
        return;
      }
      if (event.key !== "Tab") return;
      const items = focusableIn(dialog);
      if (items.length === 0) {
        event.preventDefault();
        dialog.focus();
        return;
      }
      const index = items.indexOf(document.activeElement as HTMLElement);
      if (index === -1) {
        // Focus escaped the dialog (backdrop click, programmatic
        // move): Tab recaptures it at the edge it was heading for.
        event.preventDefault();
        focusEdge(event.shiftKey);
      } else if (event.shiftKey && index === 0) {
        event.preventDefault();
        focusEdge(true);
      } else if (!event.shiftKey && index === items.length - 1) {
        event.preventDefault();
        focusEdge(false);
      }
    };

    const onFocusIn = (event: FocusEvent) => {
      if (!isTopmost() || !dialog) return;
      const target = event.target;
      if (!(target instanceof HTMLElement)) return;
      if (dialog.contains(target)) {
        if (target !== dialog) lastFocusedInside = target;
        return;
      }
      // Something behind the modal took focus: pull it back to where
      // the user last was inside the dialog.
      if (
        lastFocusedInside?.isConnected &&
        dialog.contains(lastFocusedInside) &&
        isFocusable(lastFocusedInside)
      ) {
        lastFocusedInside.focus();
      } else {
        focusEdge(false);
      }
    };

    document.addEventListener("keydown", onKeyDown, true);
    document.addEventListener("focusin", onFocusIn, true);
    return () => {
      document.removeEventListener("keydown", onKeyDown, true);
      document.removeEventListener("focusin", onFocusIn, true);
      const stackIndex = dialogStack.indexOf(token);
      if (stackIndex !== -1) dialogStack.splice(stackIndex, 1);
      unlockScroll();
      // Release inert BEFORE returning focus: the return target is
      // in the background and is unfocusable while inert.
      releaseBackground(inerted);

      const latest = optionsRef.current;
      if (latest.returnFocus === false || suppressedRef.current) return;
      const candidates = [
        latest.returnFocusTo?.(),
        previouslyFocused,
        latest.fallbackFocusRef?.current,
      ];
      for (const candidate of candidates) {
        if (
          candidate &&
          candidate.isConnected &&
          !(dialog && dialog.contains(candidate)) &&
          isFocusable(candidate)
        ) {
          candidate.focus();
          break;
        }
      }
    };
  }, [open]);

  /**
   * Skip the focus return for this close: the caller is handing focus
   * somewhere specific (chat composer after Ask, the provider after
   * OAuth consent) and returning it to the trigger would steal it
   * back. Resets the next time the dialog opens.
   */
  const suppressReturnFocus = useCallback(() => {
    suppressedRef.current = true;
  }, []);

  return { dialogRef, suppressReturnFocus };
}
