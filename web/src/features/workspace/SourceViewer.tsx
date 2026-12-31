// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Check,
  ChevronLeft,
  ChevronRight,
  Highlighter,
  Loader2,
  MessageSquare,
  NotebookPen,
  Trash2,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";

import { Markdown, type MarkdownMark } from "@/components/Markdown";
import { Button } from "@/components/ui/button";
import type { Citation } from "@/lib/api/chat";
import {
  createHighlight,
  deleteHighlight,
  highlightsQueryKey,
  listHighlights,
  notebookHighlightsQueryKey,
  updateHighlight,
  type Highlight,
} from "@/lib/api/highlights";
import {
  fetchSourcePdf,
  getSourceContent,
  type Source,
} from "@/lib/api/sources";
import {
  HIGHLIGHT_COLORS,
  HIGHLIGHT_COLOR_STORAGE_KEY,
  highlightColorDef,
  normalizeHighlightColor,
  type HighlightColorId,
} from "@/lib/highlight/colors";
import {
  buildAnchor,
  findAnchor,
  normalizeText,
  type MatchRange,
  type TextAnchor,
} from "@/lib/highlight/match";
import { cachedPdf } from "@/lib/pdfCache";
import { useModalDialog } from "@/lib/useModalDialog";
import { cn } from "@/lib/utils";

export interface ViewerSelection {
  text: string;
  sourceId: string;
  sourceTitle: string;
  /** The exact passage anchor, carried into chat as priority context. */
  anchor: TextAnchor;
}

interface PageText {
  page: number;
  text: string;
}

interface Mark extends MatchRange {
  kind: "highlight";
  id: string;
  /** Present when the mark renders a stored highlight (clickable). */
  highlightId?: string;
  color?: string;
  quote?: string;
}

function initialHighlightColor(): HighlightColorId {
  try {
    return normalizeHighlightColor(
      window.localStorage.getItem(HIGHLIGHT_COLOR_STORAGE_KEY),
    );
  } catch {
    return "crimson";
  }
}

/** Merge overlapping user highlights for text rendering. */
function mergeMarks(marks: Mark[]): Mark[] {
  const sorted = [...marks].sort((a, b) => a.start - b.start || b.end - a.end);
  const merged: Mark[] = [];
  for (const mark of sorted) {
    const last = merged[merged.length - 1];
    if (last && mark.start < last.end) {
      if (mark.highlightId && !last.highlightId) {
        last.highlightId = mark.highlightId;
        last.color = mark.color;
        last.quote = mark.quote;
      }
      last.end = Math.max(last.end, mark.end);
    } else {
      merged.push({ ...mark });
    }
  }
  return merged;
}

/**
 * Locate the cited passage so a citation click can scroll to it.
 * The passage is NOT highlighted — only highlights the user made
 * themselves are rendered as marks. The range start becomes an
 * invisible scroll anchor.
 */
function citationRange(text: string, citation: Citation): MatchRange | null {
  const found = findAnchor(text, {
    quote: citation.quote,
    prefix: "",
    suffix: "",
  });
  if (!found) return null;
  const { char_start: start, char_end: end } = citation;
  if (
    start !== undefined &&
    end !== undefined &&
    end > start &&
    end - start > found.end - found.start
  ) {
    const extendedEnd = Math.min(text.length, found.start + (end - start));
    // Sanity: the extended slice must still begin with the quote.
    // findAnchor may anchor after leading Markdown punctuation
    // ("# Pagr" -> "Pagr"), so compare alphanumeric heads.
    const stripLead = (v: string) =>
      normalizeText(v)
        .toLowerCase()
        .replace(/^[^\p{L}\p{N}]+/u, "");
    const head = stripLead(text.slice(found.start, extendedEnd));
    const quoteHead = stripLead(citation.quote).slice(0, 40);
    if (quoteHead && head.startsWith(quoteHead)) {
      return { start: found.start, end: extendedEnd, partial: false };
    }
  }
  return found;
}

/** Markdown uploads render formatted, not as raw `#`/`**` text. */
function isMarkdownSource(source: Source, text: string): boolean {
  const name = `${source.title} ${source.original_ref ?? ""}`;
  if (/\.(md|markdown|mdown|mkd)\b/i.test(name)) return true;
  return (
    (source.type === "document" || source.type === "text") &&
    /^#{1,6}\s/m.test(text) &&
    /\*\*[^*]+\*\*/.test(text)
  );
}

function TextPage({
  text,
  marks,
  anchorRef,
  citationAnchor,
  onOpenHighlight,
  markdown = false,
}: {
  text: string;
  marks: Mark[];
  anchorRef: React.RefObject<HTMLElement | null>;
  /** Offset of the cited passage start: invisible scroll anchor. */
  citationAnchor?: number;
  onOpenHighlight?: (highlightId: string) => void;
  markdown?: boolean;
}) {
  const { t } = useTranslation();
  if (markdown) {
    const mdMarks: MarkdownMark[] = mergeMarks(marks).map((mark) => {
      const highlightId =
        mark.highlightId ?? (mark.kind === "highlight" ? mark.id : undefined);
      return {
        start: mark.start,
        end: mark.end,
        kind: mark.kind,
        highlightId,
        color: highlightId ? normalizeHighlightColor(mark.color) : undefined,
        label: highlightId
          ? t("workspace.openHighlight", {
              quote: (mark.quote ?? text.slice(mark.start, mark.end)).slice(
                0,
                80,
              ),
            })
          : undefined,
      };
    });
    return (
      <div className="viewer-text text-[15px] leading-[1.75]">
        <Markdown
          content={text}
          marks={mdMarks}
          onMarkClick={onOpenHighlight}
          anchorOffset={citationAnchor}
          anchorRef={anchorRef}
        />
      </div>
    );
  }
  const merged = mergeMarks(marks);
  // Segments of plain text / user highlights, split at the citation
  // anchor so an invisible span can sit at the cited passage start.
  const segments: { start: number; end: number; mark?: Mark }[] = [];
  let cursor = 0;
  for (const mark of merged) {
    if (mark.start > cursor) segments.push({ start: cursor, end: mark.start });
    segments.push({ start: mark.start, end: mark.end, mark });
    cursor = mark.end;
  }
  if (cursor < text.length) segments.push({ start: cursor, end: text.length });
  const parts: React.ReactNode[] = [];
  segments.forEach((segment, segIndex) => {
    const points = [segment.start];
    if (
      citationAnchor !== undefined &&
      citationAnchor > segment.start &&
      citationAnchor < segment.end
    ) {
      points.push(citationAnchor);
    }
    points.push(segment.end);
    for (let i = 0; i + 1 < points.length; i++) {
      const from = points[i];
      const to = points[i + 1];
      if (citationAnchor === from) {
        parts.push(
          <span
            key={`anchor-${segIndex}-${i}`}
            ref={anchorRef as React.Ref<HTMLElement>}
            data-citation-anchor=""
            aria-hidden="true"
          />,
        );
      }
      const piece = text.slice(from, to);
      if (!piece) continue;
      const mark = segment.mark;
      if (!mark) {
        parts.push(piece);
        continue;
      }
      const highlightId = mark.highlightId ?? mark.id;
      const snippet = (mark.quote ?? text.slice(mark.start, mark.end)).slice(
        0,
        80,
      );
      parts.push(
        <mark
          key={`${mark.id}-${segIndex}-${i}`}
          data-color={normalizeHighlightColor(mark.color)}
          data-highlight-id={highlightId}
          role="button"
          tabIndex={0}
          aria-label={t("workspace.openHighlight", { quote: snippet })}
          onClick={() => onOpenHighlight?.(highlightId)}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              onOpenHighlight?.(highlightId);
            }
          }}
          className="pagr-highlight"
        >
          {piece}
        </mark>,
      );
    }
  });
  return (
    <div className="viewer-text whitespace-pre-wrap text-[15px] leading-[1.75]">
      {parts}
    </div>
  );
}

/**
 * Five-colour radiogroup. Selected is shown with a ring AND a check
 * icon (never colour alone); each swatch is a 40px touch target with
 * a visible focus ring. Arrow keys move within the group (APG radio).
 */
function ColorSwatches({
  value,
  onChange,
  label,
}: {
  value: HighlightColorId;
  onChange: (color: HighlightColorId) => void;
  label: string;
}) {
  const { t } = useTranslation();
  const buttonRefs = useRef<Array<HTMLButtonElement | null>>([]);

  function onKeyDown(e: React.KeyboardEvent, index: number) {
    const count = HIGHLIGHT_COLORS.length;
    let next: number | undefined;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      next = (index + 1) % count;
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      next = (index - 1 + count) % count;
    } else if (e.key === "Home") {
      next = 0;
    } else if (e.key === "End") {
      next = count - 1;
    } else {
      return;
    }
    e.preventDefault();
    onChange(HIGHLIGHT_COLORS[next].id);
    buttonRefs.current[next]?.focus();
  }

  return (
    <div
      role="radiogroup"
      aria-label={label}
      className="flex flex-wrap items-center gap-1.5"
    >
      {HIGHLIGHT_COLORS.map((color, i) => {
        const selected = value === color.id;
        const name = t(color.labelKey);
        return (
          <button
            key={color.id}
            ref={(el) => {
              buttonRefs.current[i] = el;
            }}
            type="button"
            role="radio"
            aria-checked={selected}
            aria-label={name}
            title={name}
            onClick={() => onChange(color.id)}
            onKeyDown={(e) => onKeyDown(e, i)}
            className={cn(
              "flex min-h-10 min-w-10 items-center justify-center rounded-full transition focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background",
              selected &&
                "ring-2 ring-ring ring-offset-2 ring-offset-background",
            )}
          >
            <span
              aria-hidden="true"
              className="flex size-6 items-center justify-center rounded-full text-white shadow-[0_0_0_1px_rgb(0_0_0/0.3)]"
              style={{ backgroundColor: color.swatch }}
            >
              {selected ? (
                <Check aria-hidden="true" className="size-4" strokeWidth={3} />
              ) : null}
            </span>
          </button>
        );
      })}
    </div>
  );
}

interface PdfItem {
  str: string;
  transform: number[];
  width: number;
  height: number;
  start: number;
  end: number;
}

interface PdfState {
  // pdfjs-dist types are loaded dynamically with the library.
  doc: {
    numPages: number;
    getPage: (n: number) => Promise<unknown>;
  };
}

export function SourceViewer({
  source,
  citation,
  focusHighlight,
  onClose,
  onAsk,
  onSaveToNote,
}: {
  source: Source;
  citation?: Citation;
  /** Opened from the notebook highlights panel: land on this highlight. */
  focusHighlight?: { id: string; anchor: TextAnchor };
  onClose: () => void;
  onAsk: (selection: ViewerSelection) => void;
  onSaveToNote: (input: { content: string; title: string }) => Promise<void>;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [page, setPage] = useState(
    focusHighlight?.anchor.page ?? citation?.page ?? 1,
  );
  const [mode, setMode] = useState<"loading" | "pdf" | "text" | "error">(
    "loading",
  );
  const [pages, setPages] = useState<PageText[]>([]);
  const [pdf, setPdf] = useState<PdfState | undefined>();
  const [pdfPageText, setPdfPageText] = useState("");
  const [zoom, setZoom] = useState(1);
  const [selection, setSelection] = useState<TextAnchor | undefined>();
  const [notice, setNotice] = useState<string | undefined>();
  const [actionError, setActionError] = useState<string | undefined>();
  const [reloadKey, setReloadKey] = useState(0);
  const [highlightColor, setHighlightColor] = useState<HighlightColorId>(
    initialHighlightColor,
  );
  const [activeHighlightId, setActiveHighlightId] = useState<
    string | undefined
  >();
  const [noteDraft, setNoteDraft] = useState("");
  const [noteSaved, setNoteSaved] = useState(false);
  const [cardError, setCardError] = useState<string | undefined>();
  const [scrollHighlightId, setScrollHighlightId] = useState<
    string | undefined
  >();
  const closeRef = useRef<HTMLButtonElement>(null);
  const cardCloseRef = useRef<HTMLButtonElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const citationRef = useRef<HTMLElement>(null);
  const pdfHostRef = useRef<HTMLDivElement>(null);
  const focusOpenedRef = useRef<string | undefined>(undefined);
  const noteFieldId = `${useId().replace(/:/g, "")}-highlight-note`;

  const highlights = useQuery({
    queryKey: highlightsQueryKey(source.id),
    queryFn: () => listHighlights(source.id),
  });

  const pageCount = mode === "pdf" ? (pdf?.doc.numPages ?? 0) : pages.length;
  const currentText =
    mode === "pdf"
      ? pdfPageText
      : (pages.find((p) => p.page === page)?.text ??
        pages[page - 1]?.text ??
        "");

  // Modal behaviour: trap Tab, lock background scroll, and return
  // focus to the opener on close. Escape closes the highlight card
  // first (focus back to the viewer's close button, since the card's
  // own controls unmount); a second Escape closes the viewer itself.
  // Keyed on open only — the old effect depended on onClose and
  // activeHighlightId, so opening the card or a parent re-render
  // stole focus back to the close button.
  const { dialogRef, suppressReturnFocus } = useModalDialog({
    open: true,
    onEscape: () => {
      if (activeHighlightId) {
        setActiveHighlightId(undefined);
        setCardError(undefined);
        closeRef.current?.focus();
      } else {
        onClose();
      }
    },
    initialFocusRef: closeRef,
  });

  // Ask closes the viewer and the chat composer takes focus; the
  // modal must not return focus to the opener over the top of it.
  const ask = (selection: ViewerSelection) => {
    suppressReturnFocus();
    onAsk(selection);
  };

  // Focus moves into the card when it opens.
  useEffect(() => {
    if (activeHighlightId) cardCloseRef.current?.focus();
  }, [activeHighlightId]);

  const chooseHighlightColor = useCallback((color: HighlightColorId) => {
    setHighlightColor(color);
    try {
      window.localStorage.setItem(HIGHLIGHT_COLOR_STORAGE_KEY, color);
    } catch {
      // Preference just won't persist.
    }
  }, []);

  const invalidateHighlights = useCallback(async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: highlightsQueryKey(source.id),
      }),
      queryClient.invalidateQueries({
        queryKey: notebookHighlightsQueryKey(source.notebook_id),
      }),
    ]);
  }, [queryClient, source.id, source.notebook_id]);

  const activeHighlight = highlights.data?.find(
    (h) => h.id === activeHighlightId,
  );

  const openHighlight = useCallback(
    (highlight: Highlight, options?: { scroll?: boolean }) => {
      setActiveHighlightId(highlight.id);
      setNoteDraft(highlight.note ?? "");
      setNoteSaved(false);
      setCardError(undefined);
      if (options?.scroll) setScrollHighlightId(highlight.id);
    },
    [],
  );

  const openHighlightById = useCallback(
    (id: string, options?: { scroll?: boolean }) => {
      const highlight = highlights.data?.find((h) => h.id === id);
      if (highlight) openHighlight(highlight, options);
    },
    [highlights.data, openHighlight],
  );

  // Notebook-panel deep link: once the source highlights load, open
  // the card for the focused highlight and scroll its mark into view.
  useEffect(() => {
    if (!focusHighlight) return;
    if (focusOpenedRef.current === focusHighlight.id) return;
    const highlight = highlights.data?.find((h) => h.id === focusHighlight.id);
    if (highlight) {
      focusOpenedRef.current = highlight.id;
      openHighlight(highlight, { scroll: true });
    }
  }, [focusHighlight, highlights.data, openHighlight]);

  useEffect(() => {
    if (!scrollHighlightId) return;
    if (mode === "loading" || mode === "error") return;
    const container = scrollRef.current;
    if (!container) return;
    const el = Array.from(
      container.querySelectorAll<HTMLElement>("[data-highlight-id]"),
    ).find((node) => node.dataset.highlightId === scrollHighlightId);
    if (el && typeof el.scrollIntoView === "function") {
      el.scrollIntoView({ block: "center" });
      setScrollHighlightId(undefined);
    }
  }, [scrollHighlightId, mode, page, currentText]);

  // Load: real PDF bytes if we can get them (server file endpoint is
  // missing — see fetchSourcePdf — then the on-device upload cache),
  // otherwise the extracted-text reader from the real /content API.
  useEffect(() => {
    let cancelled = false;
    setMode("loading");
    void (async () => {
      try {
        if (source.type === "pdf") {
          const blob =
            (await fetchSourcePdf(source.id)) ?? (await cachedPdf(source.id));
          if (blob && !cancelled) {
            const pdfjs = await import("pdfjs-dist");
            const worker = await import(
              "pdfjs-dist/build/pdf.worker.min.mjs?url"
            );
            pdfjs.GlobalWorkerOptions.workerSrc = worker.default;
            const data = new Uint8Array(await blob.arrayBuffer());
            const doc = await pdfjs.getDocument({ data }).promise;
            if (cancelled) return;
            setPdf({ doc: doc as unknown as PdfState["doc"] });
            setMode("pdf");
            return;
          }
        }
        const content = await getSourceContent(source.id);
        if (cancelled) return;
        setPages(content.pages);
        setMode("text");
      } catch {
        if (!cancelled) setMode("error");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [source.id, source.type, reloadKey]);

  const marks = useMemo<Mark[]>(() => {
    if (!currentText) return [];
    const found: Mark[] = [];
    for (const highlight of highlights.data ?? []) {
      if (highlight.anchor.page !== page) continue;
      const range = findAnchor(currentText, highlight.anchor);
      if (range)
        found.push({
          ...range,
          kind: "highlight",
          id: highlight.id,
          highlightId: highlight.id,
          color: highlight.color,
          quote: highlight.anchor.quote,
        });
    }
    return found;
  }, [currentText, highlights.data, page]);

  // Cited passage start for the invisible scroll anchor. The passage
  // itself is never highlighted; only the user's highlights show.
  const citationAnchor = useMemo<number | undefined>(() => {
    if (!citation || !currentText) return undefined;
    if ((citation.page ?? page) !== page) return undefined;
    return citationRange(currentText, citation)?.start;
  }, [citation, currentText, page]);

  // Say where the citation landed; scroll to its anchor, no mark.
  useEffect(() => {
    if (!citation || mode === "loading" || mode === "error") return;
    if ((citation.page ?? page) !== page || !currentText) return;
    const range = citationRange(currentText, citation);
    setNotice(
      range
        ? t("workspace.passageMarked", {
            page: t("workspace.page", { page }),
          })
        : t("workspace.passageNotMarked"),
    );
    if (range) {
      requestAnimationFrame(() => {
        if (typeof citationRef.current?.scrollIntoView === "function") {
          citationRef.current.scrollIntoView({ block: "center" });
        }
      });
    }
    // Only when the citation/page first renders, not on every keystroke.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [citation, mode, page, currentText]);

  // Render the current PDF page: canvas + transparent text layer +
  // highlight rectangles mapped from text-item geometry.
  const renderPdfPage = useCallback(async () => {
    const host = pdfHostRef.current;
    if (!pdf || !host) return;
    const pdfjs = await import("pdfjs-dist");
    const pdfPage = (await pdf.doc.getPage(page)) as {
      getViewport: (o: { scale: number }) => {
        width: number;
        height: number;
        scale: number;
        transform: number[];
      };
      render: (o: unknown) => { promise: Promise<void> };
      getTextContent: () => Promise<{
        items: {
          str?: string;
          transform?: number[];
          width?: number;
          height?: number;
          hasEOL?: boolean;
        }[];
      }>;
    };
    const base = pdfPage.getViewport({ scale: 1 });
    const fitWidth = Math.max(
      280,
      (scrollRef.current?.clientWidth ?? 640) - 48,
    );
    const scale = Math.min(3, (fitWidth / base.width) * zoom);
    const viewport = pdfPage.getViewport({ scale });

    host.replaceChildren();
    host.style.width = `${viewport.width}px`;
    host.style.height = `${viewport.height}px`;
    host.style.setProperty("--scale-factor", String(scale));

    const canvas = document.createElement("canvas");
    canvas.width = Math.floor(viewport.width);
    canvas.height = Math.floor(viewport.height);
    canvas.className = "pdf-page block max-w-none";
    canvas.setAttribute("aria-hidden", "true");
    host.append(canvas);
    const context = canvas.getContext("2d");
    if (!context) return;
    await pdfPage.render({ canvasContext: context, viewport, canvas }).promise;

    const textContent = await pdfPage.getTextContent();
    const items: PdfItem[] = [];
    let text = "";
    for (const item of textContent.items) {
      if (typeof item.str !== "string" || !item.transform) continue;
      const start = text.length;
      text += item.str;
      items.push({
        str: item.str,
        transform: item.transform,
        width: item.width ?? 0,
        height: item.height ?? 0,
        start,
        end: text.length,
      });
      text += item.hasEOL ? "\n" : " ";
    }
    setPdfPageText(text);

    // Highlight rectangles under the text layer.
    const pageMarks: Mark[] = [];
    for (const highlight of highlights.data ?? []) {
      if (highlight.anchor.page !== page) continue;
      const range = findAnchor(text, highlight.anchor);
      if (range)
        pageMarks.push({
          ...range,
          kind: "highlight",
          id: highlight.id,
          highlightId: highlight.id,
          color: highlight.color,
          quote: highlight.anchor.quote,
        });
    }
    for (const mark of pageMarks) {
      for (const item of items) {
        if (item.end <= mark.start || item.start >= mark.end) continue;
        const from = Math.max(0, mark.start - item.start);
        const to = Math.min(item.str.length, mark.end - item.start);
        const length = Math.max(1, item.str.length);
        const x = item.transform[4] + (item.width * from) / length;
        const w = (item.width * (to - from)) / length;
        const y = item.transform[5];
        // PDF user space -> viewport pixels via the transform matrix.
        const [a, b, c, d, e, f] = viewport.transform;
        const corner = (px: number, py: number): [number, number] => [
          a * px + c * py + e,
          b * px + d * py + f,
        ];
        const [x1, y1] = corner(x, y - item.height * 0.25);
        const [x2, y2] = corner(x + w, y + item.height * 0.85);
        const rect = [x1, y1, x2, y2];
        const div = document.createElement("div");
        div.className = "pdf-highlight-rect";
        if (mark.highlightId) {
          div.dataset.highlightId = mark.highlightId;
          div.dataset.color = normalizeHighlightColor(mark.color);
        }
        div.style.left = `${Math.min(rect[0], rect[2])}px`;
        div.style.top = `${Math.min(rect[1], rect[3])}px`;
        div.style.width = `${Math.abs(rect[2] - rect[0])}px`;
        div.style.height = `${Math.abs(rect[3] - rect[1])}px`;
        host.append(div);
      }
    }

    // Invisible anchor at the cited passage start so a citation
    // click scrolls there without painting a highlight over the page.
    if (citation && (citation.page ?? page) === page) {
      const range = citationRange(text, citation);
      const item = range
        ? items.find((it) => it.end > range.start && it.start < range.end)
        : undefined;
      if (range && item) {
        const [a, b, c, d, e, f] = viewport.transform;
        const px = a * item.transform[4] + c * item.transform[5] + e;
        const py = b * item.transform[4] + d * item.transform[5] + f;
        const anchor = document.createElement("div");
        anchor.dataset.citationAnchor = "";
        anchor.setAttribute("aria-hidden", "true");
        anchor.style.position = "absolute";
        anchor.style.left = `${px}px`;
        anchor.style.top = `${py}px`;
        anchor.style.width = "1px";
        anchor.style.height = "1px";
        anchor.style.pointerEvents = "none";
        host.append(anchor);
        citationRef.current = anchor;
      }
    }

    const textLayerDiv = document.createElement("div");
    textLayerDiv.className = "pdf-text-layer";
    host.append(textLayerDiv);
    const textLayer = new pdfjs.TextLayer({
      textContentSource: textContent as never,
      container: textLayerDiv,
      viewport: viewport as never,
    });
    await textLayer.render();
  }, [pdf, page, zoom, highlights.data, citation]);

  useEffect(() => {
    if (mode !== "pdf") return;
    let cancelled = false;
    void renderPdfPage().catch((error: unknown) => {
      console.error("PDF page render failed", error);
      if (!cancelled) setMode("error");
    });
    return () => {
      cancelled = true;
    };
  }, [mode, renderPdfPage]);

  // Capture the current text selection as an anchor. Only selections
  // anchored inside the viewer scroll container count, and never ones
  // inside the highlight card, the selection toolbar, or a form field
  // (long-press inside the note textarea must not spring the toolbar).
  // Clearing the selection deliberately does NOT dismiss the toolbar:
  // on touch the user still needs to tap its buttons, so only the
  // explicit close button (or a successful action) dismisses it.
  const captureSelection = useCallback(
    (options?: { requireAnchor?: boolean }) => {
      const sel = window.getSelection();
      if (!sel || sel.isCollapsed) return;
      const selected = sel.toString().trim();
      if (selected.length < 2) return;
      // The document-level long-press path must prove the selection
      // started inside the viewer. The pointer path (mouseup/touchend
      // on the scroll container) is already inside by construction
      // and validates its target in captureFromPointer instead.
      if (options?.requireAnchor !== false) {
        const anchorNode = sel.anchorNode;
        const anchorEl =
          anchorNode instanceof Element
            ? anchorNode
            : anchorNode?.parentElement;
        if (!anchorEl || !scrollRef.current?.contains(anchorEl)) return;
        if (
          anchorEl.closest(
            "[data-highlight-card], [data-selection-toolbar], textarea, input, select, button",
          )
        ) {
          return;
        }
      }
      const range = currentText
        ? findAnchor(currentText, { quote: selected, prefix: "", suffix: "" })
        : null;
      setSelection(
        range
          ? buildAnchor(currentText, range.start, range.end, page)
          : { quote: selected, prefix: "", suffix: "", page },
      );
      setActionError(undefined);
    },
    [currentText, page],
  );

  // Mobile long-press: selectionchange (debounced ~250ms) alongside
  // the mouseup/touchend paths below.
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onChange = () => {
      if (timer) clearTimeout(timer);
      timer = setTimeout(() => captureSelection(), 250);
    };
    document.addEventListener("selectionchange", onChange);
    return () => {
      document.removeEventListener("selectionchange", onChange);
      if (timer) clearTimeout(timer);
    };
  }, [captureSelection]);

  // Pointer path: a press that lands on an existing highlight mark is
  // for opening its card, not for starting a new selection toolbar.
  function captureFromPointer(e: React.SyntheticEvent) {
    const target = e.target;
    if (target instanceof Element) {
      if (target.closest("mark.pagr-highlight[data-highlight-id]")) return;
      if (
        target.closest(
          "[data-highlight-card], [data-selection-toolbar], textarea, input, select, button",
        )
      ) {
        return;
      }
    }
    captureSelection({ requireAnchor: false });
  }

  // PDF: clicking the page where a highlight rect sits (and no text is
  // selected) opens that highlight's card.
  function handlePdfClick(e: React.MouseEvent<HTMLDivElement>) {
    if (window.getSelection()?.toString().trim()) return;
    let hitId: string | undefined;
    try {
      const hit = document
        .elementsFromPoint(e.clientX, e.clientY)
        .find((el) => Boolean((el as HTMLElement).dataset?.highlightId));
      hitId = (hit as HTMLElement | undefined)?.dataset?.highlightId;
    } catch {
      // elementsFromPoint unavailable (e.g. some test DOMs): fall
      // through to the direct-target check below.
    }
    if (!hitId && e.target instanceof HTMLElement) {
      hitId = e.target.dataset.highlightId;
    }
    if (hitId) openHighlightById(hitId);
  }

  const highlightMutation = useMutation({
    mutationFn: (input: { anchor: TextAnchor; color: HighlightColorId }) =>
      createHighlight(source.id, input.anchor, input.color),
    onSuccess: async () => {
      setSelection(undefined);
      setNotice(t("workspace.highlightSaved"));
      const sel = window.getSelection();
      if (typeof sel?.removeAllRanges === "function") sel.removeAllRanges();
      await invalidateHighlights();
    },
    onError: () => setActionError(t("workspace.highlightFailed")),
  });

  const patchHighlightMutation = useMutation({
    mutationFn: (input: { id: string; color?: string; note?: string }) =>
      updateHighlight(
        input.id,
        input.color !== undefined
          ? { color: input.color }
          : { note: input.note },
      ),
    onSuccess: async (_data, input) => {
      if (input.note !== undefined) setNoteSaved(true);
      setCardError(undefined);
      await invalidateHighlights();
    },
    onError: (_error, input) =>
      setCardError(
        input.note !== undefined
          ? t("workspace.highlightNoteFailed")
          : t("workspace.highlightFailed"),
      ),
  });

  const deleteHighlightMutation = useMutation({
    mutationFn: (id: string) => deleteHighlight(id),
    onSuccess: async (_data, id) => {
      const wasActive = id === activeHighlightId;
      setActiveHighlightId((current) => (current === id ? undefined : current));
      if (wasActive) {
        setCardError(undefined);
        // The card unmounts with focus inside it; land back on the
        // viewer's close button instead of dropping to <body>.
        closeRef.current?.focus();
      }
      await invalidateHighlights();
    },
    onError: () => {
      if (activeHighlightId) {
        setCardError(t("workspace.highlightFailed"));
      } else {
        setActionError(t("workspace.highlightFailed"));
      }
    },
  });

  const saveMutation = useMutation({
    mutationFn: (anchor: TextAnchor) =>
      onSaveToNote({
        title: source.title,
        content: `${anchor.quote}\n\n— ${source.title} · ${t("workspace.page", { page: anchor.page })}`,
      }),
    onSuccess: () => {
      // The viewer stays open; WorkspacePage updates notes behind it.
      setSelection(undefined);
      setNotice(t("workspace.savedToNote"));
    },
    onError: () => setActionError(t("workspace.saveToNoteFailed")),
  });

  function closeCard() {
    setActiveHighlightId(undefined);
    setCardError(undefined);
    setNoteSaved(false);
    closeRef.current?.focus();
  }

  return (
    <div
      ref={dialogRef}
      role="dialog"
      aria-modal="true"
      tabIndex={-1}
      aria-label={t("workspace.openSourceViewer", { title: source.title })}
      className="fixed inset-0 z-50 flex items-stretch justify-center bg-black/60 p-0 sm:p-4"
    >
      <div className="flex h-full w-full max-w-3xl flex-col overflow-hidden rounded-none border border-[var(--glass-border)] bg-background shadow-2xl sm:rounded-[1.25rem]">
        <div className="flex items-center gap-1 border-b border-[var(--glass-border)] px-2 py-2">
          <Button
            ref={closeRef}
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("workspace.closeViewer")}
            onClick={onClose}
          >
            <ArrowLeft aria-hidden="true" />
          </Button>
          <h2 className="min-w-0 flex-1 truncate text-sm font-semibold">
            {source.title}
          </h2>
          {mode === "pdf" ? (
            <>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("workspace.zoomOut")}
                disabled={zoom <= 0.6}
                onClick={() => setZoom((z) => Math.max(0.6, z - 0.2))}
              >
                <ZoomOut aria-hidden="true" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("workspace.zoomIn")}
                disabled={zoom >= 2.4}
                onClick={() => setZoom((z) => Math.min(2.4, z + 0.2))}
              >
                <ZoomIn aria-hidden="true" />
              </Button>
            </>
          ) : null}
        </div>

        {notice || actionError ? (
          <p
            role={actionError ? "alert" : "status"}
            className={cn(
              "px-4 py-2 text-xs font-medium",
              actionError ? "text-destructive-text" : "text-muted-foreground",
            )}
          >
            {actionError ?? notice}
          </p>
        ) : null}
        {mode === "text" && source.type === "pdf" ? (
          <p className="px-4 pb-1 text-xs text-muted-foreground">
            {t("workspace.viewerTextFallback")}
          </p>
        ) : null}

        <div
          ref={scrollRef}
          className="chat-scroll min-h-0 flex-1 overflow-auto px-3 py-3 sm:px-5"
          onMouseUp={captureFromPointer}
          onTouchEnd={captureFromPointer}
        >
          {mode === "loading" ? (
            <p
              aria-busy="true"
              className="flex items-center gap-2 py-8 text-sm text-muted-foreground"
            >
              <Loader2 aria-hidden="true" className="size-4 animate-spin" />
              {t("workspace.viewerLoading")}
            </p>
          ) : mode === "error" ? (
            <div className="glass app-panel mx-auto max-w-md space-y-3 p-5">
              <p role="alert" className="text-sm">
                {source.status !== "ready"
                  ? t("workspace.viewerNotReady")
                  : t("workspace.viewerLoadFailed")}
              </p>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setReloadKey((k) => k + 1)}
              >
                {t("shell.retry")}
              </Button>
            </div>
          ) : mode === "pdf" ? (
            <div
              ref={pdfHostRef}
              className="relative mx-auto shrink-0"
              onClick={handlePdfClick}
            />
          ) : (
            <article className="glass app-panel mx-auto max-w-prose p-4 sm:p-6">
              <TextPage
                markdown={isMarkdownSource(source, currentText)}
                text={currentText}
                marks={marks}
                anchorRef={citationRef}
                citationAnchor={citationAnchor}
                onOpenHighlight={(id) => openHighlightById(id)}
              />
            </article>
          )}

          {(highlights.data?.length ?? 0) > 0 ? (
            <section
              aria-label={t("workspace.highlightsLabel")}
              className="mx-auto mt-4 max-w-prose"
            >
              <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                {t("workspace.highlightsLabel")}
              </h3>
              <ul className="mt-2 space-y-1.5">
                {highlights.data?.map((highlight) => (
                  <li
                    key={highlight.id}
                    className="glass app-panel flex items-start gap-2 p-2.5"
                  >
                    <button
                      type="button"
                      className="flex min-w-0 flex-1 items-start gap-2 text-left"
                      onClick={() => {
                        setPage(highlight.anchor.page);
                        openHighlight(highlight, { scroll: true });
                      }}
                    >
                      <span className="sr-only">
                        {t(highlightColorDef(highlight.color).labelKey)} —{" "}
                      </span>
                      <span
                        aria-hidden="true"
                        className="mt-1 size-3 shrink-0 rounded-full shadow-[0_0_0_1px_rgb(0_0_0/0.25)]"
                        style={{
                          backgroundColor: highlightColorDef(highlight.color)
                            .swatch,
                        }}
                      />
                      <span className="min-w-0 flex-1">
                        <span className="line-clamp-2 block text-xs leading-relaxed">
                          {highlight.anchor.quote}
                        </span>
                        <span className="mt-0.5 block text-[11px] text-muted-foreground">
                          {t("workspace.highlightOnPage", {
                            page: highlight.anchor.page,
                          })}
                        </span>
                        {highlight.note ? (
                          <span className="mt-0.5 line-clamp-2 block text-[11px] italic leading-relaxed text-muted-foreground">
                            {highlight.note}
                          </span>
                        ) : null}
                      </span>
                    </button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={t("workspace.deleteHighlight", {
                        quote: highlight.anchor.quote.slice(0, 60),
                      })}
                      disabled={deleteHighlightMutation.isPending}
                      onClick={() =>
                        deleteHighlightMutation.mutate(highlight.id)
                      }
                    >
                      <Trash2 aria-hidden="true" />
                    </Button>
                  </li>
                ))}
              </ul>
            </section>
          ) : mode !== "loading" && mode !== "error" ? (
            <p className="mx-auto mt-4 max-w-prose text-center text-xs text-muted-foreground">
              {t("workspace.noHighlights")}
            </p>
          ) : null}
        </div>

        {activeHighlight ? (
          <section
            data-highlight-card="true"
            aria-label={t("workspace.highlightsLabel")}
            className="glass-strong shrink-0 border-t border-[var(--glass-border)] px-3 py-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] sm:mx-3 sm:mb-3 sm:rounded-[1.25rem] sm:border"
          >
            <div className="flex items-start gap-2">
              <div className="min-w-0 flex-1">
                <p className="line-clamp-3 text-sm leading-relaxed">
                  {activeHighlight.anchor.quote}
                </p>
                <p className="mt-0.5 text-[11px] text-muted-foreground">
                  {t("workspace.highlightOnPage", {
                    page: activeHighlight.anchor.page,
                  })}
                </p>
              </div>
              <Button
                ref={cardCloseRef}
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("workspace.closeHighlightCard")}
                onClick={closeCard}
              >
                <X aria-hidden="true" />
              </Button>
            </div>

            <div className="mt-2 flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-muted-foreground">
                {t("workspace.highlightColorLabel")}
              </span>
              <ColorSwatches
                label={t("workspace.highlightColorLabel")}
                value={normalizeHighlightColor(activeHighlight.color)}
                onChange={(color) => {
                  chooseHighlightColor(color);
                  setCardError(undefined);
                  patchHighlightMutation.mutate({
                    id: activeHighlight.id,
                    color,
                  });
                }}
              />
            </div>

            <div className="mt-3">
              <label
                htmlFor={noteFieldId}
                className="text-xs font-semibold text-muted-foreground"
              >
                {t("workspace.highlightNoteLabel")}
              </label>
              <textarea
                id={noteFieldId}
                value={noteDraft}
                rows={3}
                placeholder={t("workspace.highlightNotePlaceholder")}
                onChange={(e) => {
                  setNoteDraft(e.target.value);
                  setNoteSaved(false);
                }}
                className="mt-1 min-h-11 w-full resize-y rounded-xl border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              />
              {noteSaved ? (
                <p role="status" className="mt-1 text-xs text-muted-foreground">
                  {t("workspace.highlightNoteSaved")}
                </p>
              ) : null}
            </div>

            {cardError ? (
              <p
                role="alert"
                className="mt-2 text-xs font-medium text-destructive-text"
              >
                {cardError}
              </p>
            ) : null}

            <div className="mt-3 flex flex-wrap items-center gap-1.5">
              <Button
                type="button"
                size="sm"
                disabled={
                  patchHighlightMutation.isPending ||
                  noteDraft === (activeHighlight.note ?? "")
                }
                onClick={() =>
                  patchHighlightMutation.mutate({
                    id: activeHighlight.id,
                    note: noteDraft,
                  })
                }
              >
                {t("workspace.saveHighlightNote")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                onClick={() =>
                  ask({
                    text: activeHighlight.anchor.quote,
                    sourceId: source.id,
                    sourceTitle: source.title,
                    anchor: activeHighlight.anchor,
                  })
                }
              >
                <MessageSquare aria-hidden="true" />
                {t("workspace.ask")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={saveMutation.isPending}
                onClick={() => saveMutation.mutate(activeHighlight.anchor)}
              >
                <NotebookPen aria-hidden="true" />
                {t("workspace.saveToNote")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={deleteHighlightMutation.isPending}
                onClick={() =>
                  deleteHighlightMutation.mutate(activeHighlight.id)
                }
              >
                <Trash2 aria-hidden="true" />
                {t("workspace.deleteHighlightAction")}
              </Button>
            </div>
          </section>
        ) : null}

        {selection ? (
          <div
            data-selection-toolbar="true"
            className="flex flex-col gap-2 border-t border-[var(--glass-border)] px-3 pt-2.5 pb-[max(0.625rem,env(safe-area-inset-bottom))]"
          >
            <span className="min-w-0 truncate text-xs text-muted-foreground">
              {selection.quote}
            </span>
            <div className="flex flex-wrap items-center gap-1.5">
              <ColorSwatches
                label={t("workspace.highlightColorLabel")}
                value={highlightColor}
                onChange={chooseHighlightColor}
              />
              <Button
                type="button"
                size="sm"
                disabled={highlightMutation.isPending}
                onClick={() =>
                  highlightMutation.mutate({
                    anchor: selection,
                    color: highlightColor,
                  })
                }
              >
                <Highlighter aria-hidden="true" />
                {t("workspace.highlight")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                onClick={() =>
                  ask({
                    text: selection.quote,
                    sourceId: source.id,
                    sourceTitle: source.title,
                    anchor: selection,
                  })
                }
              >
                <MessageSquare aria-hidden="true" />
                {t("workspace.ask")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={saveMutation.isPending}
                onClick={() => saveMutation.mutate(selection)}
              >
                <NotebookPen aria-hidden="true" />
                {t("workspace.saveToNote")}
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("workspace.clearSelection")}
                onClick={() => setSelection(undefined)}
              >
                <X aria-hidden="true" />
              </Button>
            </div>
          </div>
        ) : null}

        {pageCount > 1 ? (
          <nav
            aria-label={t("workspace.pageOf", { page, count: pageCount })}
            className="flex items-center justify-center gap-2 border-t border-[var(--glass-border)] px-3 py-2 pb-[max(0.5rem,env(safe-area-inset-bottom))]"
          >
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("workspace.prevPage")}
              disabled={page <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
            >
              <ChevronLeft aria-hidden="true" />
            </Button>
            <span className="min-w-28 text-center text-xs font-medium text-muted-foreground">
              {t("workspace.pageOf", { page, count: pageCount })}
            </span>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("workspace.nextPage")}
              disabled={page >= pageCount}
              onClick={() => setPage((p) => Math.min(pageCount, p + 1))}
            >
              <ChevronRight aria-hidden="true" />
            </Button>
          </nav>
        ) : null}
      </div>
    </div>
  );
}
