// SPDX-License-Identifier: AGPL-3.0-only
/**
 * The five highlight colours (Phase 9). Crimson is the brand default;
 * there is intentionally no green (brand rule). Each entry carries its
 * i18n label key and the solid swatch hex used for dots/UI chips —
 * the translucent text/PDF fills live in index.css keyed by the same id
 * via `data-color`.
 */
export type HighlightColorId =
  | "crimson"
  | "amber"
  | "violet"
  | "sky"
  | "orange";

export interface HighlightColorDef {
  id: HighlightColorId;
  /** i18n key (en.ts, workspace namespace) for this colour's name. */
  labelKey: string;
  /** Solid hex for swatch dots. */
  swatch: string;
}

export const HIGHLIGHT_COLORS: readonly HighlightColorDef[] = [
  { id: "crimson", labelKey: "workspace.highlightColorCrimson", swatch: "#C8102E" },
  { id: "amber", labelKey: "workspace.highlightColorAmber", swatch: "#D97706" },
  { id: "violet", labelKey: "workspace.highlightColorViolet", swatch: "#7C3AED" },
  { id: "sky", labelKey: "workspace.highlightColorSky", swatch: "#0284C7" },
  { id: "orange", labelKey: "workspace.highlightColorOrange", swatch: "#EA580C" },
];

export const DEFAULT_HIGHLIGHT_COLOR: HighlightColorId = "crimson";

/** localStorage key remembering the last colour chosen in the viewer. */
export const HIGHLIGHT_COLOR_STORAGE_KEY = "pagr.highlightColor";

/** Unknown/legacy colour ids fall back to crimson (the CSS default). */
export function normalizeHighlightColor(
  id: string | null | undefined,
): HighlightColorId {
  return HIGHLIGHT_COLORS.some((c) => c.id === id)
    ? (id as HighlightColorId)
    : DEFAULT_HIGHLIGHT_COLOR;
}

export function highlightColorDef(id: string | null | undefined): HighlightColorDef {
  const normalized = normalizeHighlightColor(id);
  return (
    HIGHLIGHT_COLORS.find((c) => c.id === normalized) ??
    HIGHLIGHT_COLORS[0]
  );
}
