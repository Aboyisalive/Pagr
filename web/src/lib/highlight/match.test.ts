// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";

import { buildAnchor, findAnchor, normalizeText } from "./match";

/**
 * Simulates section 5.4: the server's extracted text (quote side)
 * versus the browser's reading of the same page (page side).
 */
function marked(pageText: string, quote: string, prefix = "", suffix = "") {
  const range = findAnchor(pageText, { quote, prefix, suffix });
  return range ? pageText.slice(range.start, range.end) : null;
}

describe("highlight matcher (FRONTEND_PLAN 5.4)", () => {
  it("finds an exact quote", () => {
    const page = "Mitosis divides the cell into two daughter cells.";
    expect(marked(page, "divides the cell")).toBe("divides the cell");
  });

  it("collapses whitespace and line breaks", () => {
    const page = "Spaced   revision\nworks\n\n  better than cramming.";
    expect(marked(page, "Spaced revision works better")).toBe(
      "Spaced   revision\nworks\n\n  better",
    );
  });

  it("rejoins hyphenated line breaks on either side", () => {
    // Server kept the hyphen + newline; browser joined the word.
    expect(
      marked(
        "The examination covers photosynthesis in depth.",
        "The exam-\nination covers photo-\nsynthesis",
      ),
    ).toBe("The examination covers photosynthesis");
    // And the reverse: server joined, browser split (incl. "- ").
    expect(
      marked(
        "The exam-\nination covers photo- synthesis in depth.",
        "examination covers photosynthesis",
      ),
    ).toBe("exam-\nination covers photo- synthesis");
  });

  it("does not eat real spaced dashes", () => {
    const page = "Revision - done well - beats cramming every time.";
    expect(marked(page, "Revision - done well")).toBe("Revision - done well");
  });

  it("unifies curly quotes, dashes, ligatures and NBSP", () => {
    const page = "The \u201Cﬁnal\u201D result\u00A0—\u00A0it\u2019s ﬂat.";
    expect(marked(page, 'The "final" result - it\'s flat.')).toBe(page);
  });

  it("uses prefix and suffix to pick between repeats", () => {
    const page =
      "Cells divide. Later, cells divide again in the root tip. Cells divide.";
    const range = findAnchor(page, {
      quote: "cells divide",
      prefix: "Later, ",
      suffix: " again in the root tip.",
    });
    expect(range).not.toBeNull();
    expect(page.slice(range!.start, range!.end)).toBe("cells divide");
    expect(range!.start).toBe(page.indexOf("cells divide again"));
  });

  it("falls back to case-insensitive matching", () => {
    const page = "PHOTOSYNTHESIS converts light into chemical energy.";
    expect(marked(page, "Photosynthesis converts light")).toBe(
      "PHOTOSYNTHESIS converts light",
    );
  });

  it("falls back to punctuation-insensitive matching", () => {
    const page = "Entropy, simply put, measures disorder (roughly).";
    expect(marked(page, "Entropy simply put measures disorder roughly")).toBe(
      "Entropy, simply put, measures disorder (roughly",
    );
  });

  it("marks a leading run when the tail differs", () => {
    const page =
      "The mitochondria is the powerhouse of the cell and produces ATP 12";
    const range = findAnchor(page, {
      quote:
        "The mitochondria is the powerhouse of the cell and produces most ATP",
      prefix: "",
      suffix: "",
    });
    expect(range?.partial).toBe(true);
    expect(page.slice(range!.start, range!.end)).toContain("powerhouse");
  });

  it("returns null when the passage is not on the page", () => {
    expect(
      findAnchor("Nothing relevant here at all.", {
        quote: "quantum tunnelling in enzymes",
        prefix: "",
        suffix: "",
      }),
    ).toBeNull();
  });

  it("buildAnchor captures quote with surrounding context", () => {
    const page = "Alpha beta gamma delta epsilon zeta eta theta.";
    const start = page.indexOf("gamma");
    const anchor = buildAnchor(page, start, start + 5, 3);
    expect(anchor).toMatchObject({ quote: "gamma", page: 3, start });
    expect(anchor.prefix).toContain("beta");
    expect(anchor.suffix).toContain("delta");
    // And it relocates in a differently-spaced reading.
    expect(marked("Alpha  beta\ngamma   delta epsilon.", anchor.quote, anchor.prefix, anchor.suffix)).toBe("gamma");
  });

  it("offsets win when the quote repeats", () => {
    const page = "First cells divide here. Later, cells divide again.";
    const second = page.indexOf("cells divide again");
    // Empty context would pick the first repeat; valid offsets must
    // resolve to the second occurrence immediately.
    const range = findAnchor(page, {
      quote: "cells divide",
      prefix: "",
      suffix: "",
      start: second,
      end: second + "cells divide".length,
    });
    expect(range).toEqual({
      start: second,
      end: second + "cells divide".length,
      partial: false,
    });
  });

  it("re-anchors by quote+context after text edits before the passage", () => {
    const original = "Short intro. The powerhouse produces ATP for the cell.";
    const start = original.indexOf("powerhouse");
    const anchor = buildAnchor(
      original,
      start,
      start + "powerhouse produces ATP".length,
      1,
    );
    // Text inserted before the passage makes the stored offsets stale:
    // they now slice different words, so quote+context must relocate.
    const edited =
      "A much longer introduction was inserted here. The powerhouse produces ATP for the cell.";
    const range = findAnchor(edited, anchor);
    expect(range).not.toBeNull();
    expect(edited.slice(range!.start, range!.end)).toBe(
      "powerhouse produces ATP",
    );
    expect(range!.start).toBe(edited.indexOf("powerhouse produces ATP"));
    expect(range!.partial).toBe(false);
  });

  it("still partial-matches when the edited quote tail differs", () => {
    const original =
      "The mitochondria is the powerhouse of the cell and produces ATP efficiently.";
    const start = original.indexOf("mitochondria");
    const anchor = buildAnchor(
      original,
      start,
      start + "mitochondria is the powerhouse of the cell and produces ATP".length,
      2,
    );
    //offsets stale (inserted prefix) and the tail word changed.
    const edited =
      "Notes: The mitochondria is the powerhouse of the cell and produces energy efficiently.";
    const range = findAnchor(edited, anchor);
    expect(range?.partial).toBe(true);
    expect(edited.slice(range!.start, range!.end)).toContain("powerhouse");
  });

  it("buildAnchor round-trips through findAnchor offsets", () => {
    const page = "Alpha beta gamma delta epsilon zeta.";
    const start = page.indexOf("gamma");
    const anchor = buildAnchor(page, start, start + 5, 3);
    expect(findAnchor(page, anchor)).toEqual({
      start,
      end: start + 5,
      partial: false,
    });
    // And on a differently-spaced reading of the same page, the
    // stale offsets fall back to quote matching.
    const respaced = "Alpha  beta\ngamma   delta epsilon zeta.";
    const range = findAnchor(respaced, anchor);
    expect(range).not.toBeNull();
    expect(respaced.slice(range!.start, range!.end)).toBe("gamma");
  });

  it("normalizeText is idempotent", () => {
    const once = normalizeText("  Exam-\nple   \u201Ctext\u201D\u00A0here ");
    expect(normalizeText(once)).toBe(once);
  });
});
