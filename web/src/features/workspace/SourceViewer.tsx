// SPDX-License-Identifier: AGPL-3.0-only
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  ArrowLeft,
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
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import type { Citation } from "@/lib/api/chat";
import {
  createHighlight,
  deleteHighlight,
  highlightsQueryKey,
  listHighlights,
} from "@/lib/api/highlights";
import {
  fetchSourcePdf,
  getSourceContent,
  type Source,
} from "@/lib/api/sources";
import {
  buildAnchor,
  findAnchor,
  type MatchRange,
  type TextAnchor,
} from "@/lib/highlight/match";
import { cachedPdf } from "@/lib/pdfCache";
import { cn } from "@/lib/utils";

export interface ViewerSelection {
  text: string;
  sourceId: string;
  sourceTitle: string;
}

interface PageText {
  page: number;
  text: string;
}

interface Mark extends MatchRange {
  kind: "highlight" | "citation";
  id: string;
}

/** Merge overlapping marks for text rendering (citation wins). */
function mergeMarks(marks: Mark[]): Mark[] {
  const sorted = [...marks].sort(
    (a, b) => a.start - b.start || b.end - a.end,
  );
  const merged: Mark[] = [];
  for (const mark of sorted) {
    const last = merged[merged.length - 1];
    if (last && mark.start < last.end) {
      if (mark.kind === "citation") last.kind = "citation";
      last.end = Math.max(last.end, mark.end);
    } else {
      merged.push({ ...mark });
    }
  }
  return merged;
}

function TextPage({
  text,
  marks,
  citationRef,
}: {
  text: string;
  marks: Mark[];
  citationRef: React.RefObject<HTMLElement | null>;
}) {
  const merged = mergeMarks(marks);
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  merged.forEach((mark, i) => {
    if (mark.start > cursor) parts.push(text.slice(cursor, mark.start));
    parts.push(
      <mark
        key={`${mark.id}-${i}`}
        ref={
          mark.kind === "citation"
            ? (citationRef as React.Ref<HTMLElement>)
            : undefined
        }
        className={cn(
          "pagr-highlight",
          mark.kind === "citation" && "pagr-highlight-citation",
        )}
      >
        {text.slice(mark.start, mark.end)}
      </mark>,
    );
    cursor = mark.end;
  });
  if (cursor < text.length) parts.push(text.slice(cursor));
  return (
    <div className="viewer-text whitespace-pre-wrap text-[15px] leading-[1.75]">
      {parts}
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
  onClose,
  onAsk,
  onSaveToNote,
}: {
  source: Source;
  citation?: Citation;
  onClose: () => void;
  onAsk: (selection: ViewerSelection) => void;
  onSaveToNote: (input: { content: string; title: string }) => Promise<void>;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [page, setPage] = useState(citation?.page ?? 1);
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
  const closeRef = useRef<HTMLButtonElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const citationRef = useRef<HTMLElement>(null);
  const pdfHostRef = useRef<HTMLDivElement>(null);

  const highlights = useQuery({
    queryKey: highlightsQueryKey(source.id),
    queryFn: () => listHighlights(source.id),
  });

  const pageCount =
    mode === "pdf" ? (pdf?.doc.numPages ?? 0) : pages.length;
  const currentText =
    mode === "pdf"
      ? pdfPageText
      : (pages.find((p) => p.page === page)?.text ??
        pages[page - 1]?.text ??
        "");

  useEffect(() => {
    closeRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);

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
            (await fetchSourcePdf(source.id)) ??
            (await cachedPdf(source.id));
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
      if (range) found.push({ ...range, kind: "highlight", id: highlight.id });
    }
    if (citation && (citation.page ?? page) === page) {
      const range = findAnchor(currentText, {
        quote: citation.quote,
        prefix: "",
        suffix: "",
      });
      if (range) found.push({ ...range, kind: "citation", id: "citation" });
    }
    return found;
  }, [currentText, highlights.data, page, citation]);

  // 5.4 step 4: say so when the cited passage could not be marked.
  useEffect(() => {
    if (!citation || mode === "loading" || mode === "error") return;
    if ((citation.page ?? page) !== page || !currentText) return;
    const range = findAnchor(currentText, {
      quote: citation.quote,
      prefix: "",
      suffix: "",
    });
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
  }, [citation, mode, page, Boolean(currentText)]);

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
    const fitWidth = Math.max(280, (scrollRef.current?.clientWidth ?? 640) - 48);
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
    await pdfPage.render({ canvasContext: context, viewport, canvas })
      .promise;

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
      if (range) pageMarks.push({ ...range, kind: "highlight", id: highlight.id });
    }
    if (citation && (citation.page ?? page) === page) {
      const range = findAnchor(text, {
        quote: citation.quote,
        prefix: "",
        suffix: "",
      });
      if (range) pageMarks.push({ ...range, kind: "citation", id: "citation" });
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
        div.className = cn(
          "pdf-highlight-rect",
          mark.kind === "citation" && "pdf-highlight-rect-citation",
        );
        div.style.left = `${Math.min(rect[0], rect[2])}px`;
        div.style.top = `${Math.min(rect[1], rect[3])}px`;
        div.style.width = `${Math.abs(rect[2] - rect[0])}px`;
        div.style.height = `${Math.abs(rect[3] - rect[1])}px`;
        host.append(div);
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

  function captureSelection() {
    const selected = window.getSelection()?.toString().trim() ?? "";
    if (selected.length < 2) return;
    const range = currentText
      ? findAnchor(currentText, { quote: selected, prefix: "", suffix: "" })
      : null;
    setSelection(
      range
        ? buildAnchor(currentText, range.start, range.end, page)
        : { quote: selected, prefix: "", suffix: "", page },
    );
    setActionError(undefined);
  }

  const highlightMutation = useMutation({
    mutationFn: (anchor: TextAnchor) => createHighlight(source.id, anchor),
    onSuccess: async () => {
      setSelection(undefined);
      setNotice(t("workspace.highlightSaved"));
      window.getSelection()?.removeAllRanges();
      await queryClient.invalidateQueries({
        queryKey: highlightsQueryKey(source.id),
      });
    },
    onError: () => setActionError(t("workspace.highlightFailed")),
  });

  const deleteHighlightMutation = useMutation({
    mutationFn: (id: string) => deleteHighlight(id),
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: highlightsQueryKey(source.id),
      }),
  });

  const saveMutation = useMutation({
    mutationFn: (anchor: TextAnchor) =>
      onSaveToNote({
        title: source.title,
        content: `${anchor.quote}\n\n— ${source.title} · ${t("workspace.page", { page: anchor.page })}`,
      }),
    onSuccess: () => setSelection(undefined),
    onError: () => setActionError(t("workspace.saveToNoteFailed")),
  });

  return (
    <div
      role="dialog"
      aria-modal="true"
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
          <span
            title={t("workspace.onDeviceHint")}
            className="hidden shrink-0 rounded-full bg-secondary px-2 py-0.5 text-[11px] font-semibold text-secondary-foreground sm:inline"
          >
            {t("workspace.onDevice")}
          </span>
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
              actionError
                ? "text-destructive-text"
                : "text-muted-foreground",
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
          onMouseUp={captureSelection}
          onTouchEnd={captureSelection}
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
            <div ref={pdfHostRef} className="relative mx-auto shrink-0" />
          ) : (
            <article className="glass app-panel mx-auto max-w-prose p-4 sm:p-6">
              <TextPage
                text={currentText}
                marks={marks}
                citationRef={citationRef}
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
                      className="min-w-0 flex-1 text-left"
                      onClick={() => setPage(highlight.anchor.page)}
                    >
                      <span className="line-clamp-2 block text-xs leading-relaxed">
                        {highlight.anchor.quote}
                      </span>
                      <span className="mt-0.5 block text-[11px] text-muted-foreground">
                        {t("workspace.highlightOnPage", {
                          page: highlight.anchor.page,
                        })}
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

        {selection ? (
          <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--glass-border)] px-3 py-2.5">
            <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
              {selection.quote}
            </span>
            <Button
              type="button"
              size="sm"
              disabled={highlightMutation.isPending}
              onClick={() => highlightMutation.mutate(selection)}
            >
              <Highlighter aria-hidden="true" />
              {t("workspace.highlight")}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="secondary"
              onClick={() =>
                onAsk({
                  text: selection.quote,
                  sourceId: source.id,
                  sourceTitle: source.title,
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
