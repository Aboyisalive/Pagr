// SPDX-License-Identifier: AGPL-3.0-only
/**
 * Passage matching for highlights and citations
 * (docs/FRONTEND_PLAN.md section 5.4).
 *
 * The server reads a PDF's text to index it; the browser reads it
 * again to display it. The two readings differ in spaces, line
 * breaks and hyphens, so character offsets cannot be trusted.
 * Highlights are therefore stored as quote + prefix + suffix + page
 * (plus optional start/end offsets) and located by their words:
 *
 *   0. Resolve by offsets first when they still slice out the quote.
 *   1. Normalize both texts: collapse whitespace, rejoin hyphenated
 *      line breaks, unify Unicode forms (NFKC, curly quotes, dashes,
 *      ligatures, non-breaking spaces, soft hyphens).
 *   2. Find the quote on the page; prefix/suffix pick between repeats.
 *   3. Fall back to case-insensitive, then punctuation-insensitive,
 *      then a long-enough leading run of the quote's words.
 *   4. Return null when nothing matches — the viewer opens the page
 *      and says the passage could not be marked.
 */

export interface TextAnchor {
  quote: string;
  prefix: string;
  suffix: string;
  page: number;
  /** Optional offsets in the page text the anchor was made from. */
  start?: number;
  end?: number;
}

export interface MatchRange {
  /** Offsets into the original (un-normalized) page text. */
  start: number;
  end: number;
  /** True when only a leading run of the quote could be located. */
  partial: boolean;
}

const CONTEXT_CHARS = 48;

export function buildAnchor(
  pageText: string,
  start: number,
  end: number,
  page: number,
): TextAnchor {
  return {
    quote: pageText.slice(start, end),
    prefix: pageText.slice(Math.max(0, start - CONTEXT_CHARS), start),
    suffix: pageText.slice(end, end + CONTEXT_CHARS),
    page,
    start,
    end,
  };
}

interface Normalized {
  text: string;
  /** map[i] = index in the original text of normalized char i. */
  map: number[];
}

const UNIFY: Record<string, string> = {
  "\u2018": "'",
  "\u2019": "'",
  "\u201A": "'",
  "\u201C": '"',
  "\u201D": '"',
  "\u201E": '"',
  "\u2010": "-",
  "\u2011": "-",
  "\u2012": "-",
  "\u2013": "-",
  "\u2014": "-",
  "\u2212": "-",
  "\u00A0": " ",
  "\u202F": " ",
  "\u2009": " ",
  "\u200B": "",
  "\u00AD": "",
  "\uFB01": "fi",
  "\uFB02": "fl",
  "\uFB00": "ff",
  "\uFB03": "ffi",
  "\uFB04": "ffl",
};

function isSpace(ch: string): boolean {
  return /\s/.test(ch);
}

function isLowerLetter(ch: string | undefined): boolean {
  return ch !== undefined && /[a-zà-öø-ÿ]/.test(ch);
}

/**
 * Normalize with an index map back to the original text, so a match
 * in normalized space becomes a range in the text being displayed.
 */
export function normalizeWithMap(input: string): Normalized {
  const chars: string[] = [];
  const map: number[] = [];

  const push = (text: string, originalIndex: number) => {
    for (const ch of text) {
      chars.push(ch);
      map.push(originalIndex);
    }
  };

  let i = 0;
  while (i < input.length) {
    const raw = input[i];

    // Hyphenated line break: "exam-\nple" (server) vs "example"
    // (browser), and the PDF.js item-join variant "exam- ple".
    // Only rejoin letter-hyphen-lowercase so real compounds split
    // across lines ("well-\nknown") still normalize the same way on
    // both sides, and spaced dashes ("word - word") are untouched.
    if (
      raw === "-" &&
      chars.length > 0 &&
      /[A-Za-zÀ-ÖØ-öø-ÿ]/.test(chars[chars.length - 1])
    ) {
      let j = i + 1;
      let sawBreak = false;
      while (j < input.length && isSpace(input[j])) {
        if (input[j] === "\n" || input[j] === "\r") sawBreak = true;
        j += 1;
      }
      // "-\n" always rejoins; "- " only before a lowercase letter.
      if (j > i + 1 && (sawBreak || isLowerLetter(input[j]))) {
        i = j;
        continue;
      }
    }

    if (isSpace(raw)) {
      // Collapse a whitespace run to one space (never leading).
      if (chars.length > 0 && chars[chars.length - 1] !== " ") {
        push(" ", i);
      }
      i += 1;
      continue;
    }

    const unified = UNIFY[raw] ?? raw.normalize("NFKC");
    push(unified, i);
    i += 1;
  }

  // Trim a trailing collapsed space.
  if (chars.length > 0 && chars[chars.length - 1] === " ") {
    chars.pop();
    map.pop();
  }
  return { text: chars.join(""), map };
}

export function normalizeText(input: string): string {
  return normalizeWithMap(input).text;
}

function occurrences(haystack: string, needle: string): number[] {
  const found: number[] = [];
  if (!needle) return found;
  let index = haystack.indexOf(needle);
  while (index !== -1) {
    found.push(index);
    index = haystack.indexOf(needle, index + 1);
  }
  return found;
}

/** How much of `context` matches the tail of `before` (prefix) … */
function prefixScore(before: string, prefix: string): number {
  const wanted = prefix.replace(/ $/, "");
  let score = 0;
  while (
    score < wanted.length &&
    score < before.length &&
    before[before.length - 1 - score] === wanted[wanted.length - 1 - score]
  ) {
    score += 1;
  }
  return score;
}

function suffixScore(after: string, suffix: string): number {
  const wanted = suffix.replace(/^ /, "");
  let score = 0;
  while (
    score < wanted.length &&
    score < after.length &&
    after[score] === wanted[score]
  ) {
    score += 1;
  }
  return score;
}

function pickBest(
  page: Normalized,
  starts: number[],
  quoteLength: number,
  prefix: string,
  suffix: string,
): number {
  let best = starts[0];
  let bestScore = -1;
  for (const start of starts) {
    const before = page.text.slice(0, start).replace(/ $/, "");
    const after = page.text
      .slice(start + quoteLength)
      .replace(/^ /, "");
    const score =
      prefixScore(before, prefix) + suffixScore(after, suffix);
    if (score > bestScore) {
      bestScore = score;
      best = start;
    }
  }
  return best;
}

function toRange(
  page: Normalized,
  start: number,
  length: number,
  partial: boolean,
): MatchRange {
  const originalStart = page.map[start];
  const lastIndex = page.map[start + length - 1];
  return { start: originalStart, end: lastIndex + 1, partial };
}

function findIn(
  page: Normalized,
  quote: string,
  prefix: string,
  suffix: string,
): MatchRange | null {
  const starts = occurrences(page.text, quote);
  if (starts.length === 0) return null;
  const start = pickBest(page, starts, quote.length, prefix, suffix);
  return toRange(page, start, quote.length, false);
}

/** Second normalized form with punctuation removed (map preserved). */
function stripPunctuation(page: Normalized): Normalized {
  const chars: string[] = [];
  const map: number[] = [];
  for (let i = 0; i < page.text.length; i += 1) {
    const ch = page.text[i];
    if (/[^\p{L}\p{N} ]/u.test(ch)) continue;
    if (ch === " " && (chars.length === 0 || chars[chars.length - 1] === " ")) {
      continue;
    }
    chars.push(ch);
    map.push(page.map[i]);
  }
  if (chars[chars.length - 1] === " ") {
    chars.pop();
    map.pop();
  }
  return { text: chars.join(""), map };
}

function stripPunctuationText(text: string): string {
  return text
    .replace(/[^\p{L}\p{N} ]/gu, "")
    .replace(/ {2,}/g, " ")
    .trim();
}

/**
 * Locate an anchor's quote in one page of display text.
 * Returns offsets into `pageText`, or null (5.4 step 4).
 */
export function findAnchor(
  pageText: string,
  anchor: Pick<TextAnchor, "quote" | "prefix" | "suffix" | "start" | "end">,
): MatchRange | null {
  // Offsets first (Phase 9): when the stored offsets are still valid
  // and slice out the quote (modulo normalization), trust them over
  // quote search — that resolves repeats deterministically. Stale
  // offsets (text edited before the passage) fail this check and fall
  // through to quote+context matching below.
  const normalizedQuote = normalizeText(anchor.quote ?? "");
  if (
    normalizedQuote &&
    anchor.start !== undefined &&
    anchor.end !== undefined &&
    Number.isInteger(anchor.start) &&
    Number.isInteger(anchor.end) &&
    anchor.start >= 0 &&
    anchor.end >= anchor.start &&
    anchor.end <= pageText.length &&
    normalizeText(pageText.slice(anchor.start, anchor.end)) ===
      normalizedQuote
  ) {
    return { start: anchor.start, end: anchor.end, partial: false };
  }

  const page = normalizeWithMap(pageText);
  const quote = normalizeText(anchor.quote);
  const prefix = normalizeText(anchor.prefix ?? "");
  const suffix = normalizeText(anchor.suffix ?? "");
  if (!quote || !page.text) return null;

  const exact = findIn(page, quote, prefix, suffix);
  if (exact) return exact;

  const lowerPage: Normalized = {
    text: page.text.toLowerCase(),
    map: page.map,
  };
  const insensitive = findIn(
    lowerPage,
    quote.toLowerCase(),
    prefix.toLowerCase(),
    suffix.toLowerCase(),
  );
  if (insensitive) return insensitive;

  const barePage = stripPunctuation(lowerPage);
  const bareQuote = stripPunctuationText(quote.toLowerCase());
  if (bareQuote) {
    const bare = findIn(
      barePage,
      bareQuote,
      stripPunctuationText(prefix.toLowerCase()),
      stripPunctuationText(suffix.toLowerCase()),
    );
    if (bare) return bare;
  }

  // Leading run of words: the tail may differ (column reordering,
  // footnote markers). Require at least 4 words and half the quote.
  const words = quote.split(" ");
  const minWords = Math.max(4, Math.ceil(words.length / 2));
  for (let count = words.length - 1; count >= minWords; count -= 1) {
    const head = words.slice(0, count).join(" ");
    const starts = occurrences(lowerPage.text, head.toLowerCase());
    if (starts.length > 0) {
      const start = pickBest(
        lowerPage,
        starts,
        head.length,
        prefix.toLowerCase(),
        suffix.toLowerCase(),
      );
      return toRange(lowerPage, start, head.length, true);
    }
  }
  return null;
}
