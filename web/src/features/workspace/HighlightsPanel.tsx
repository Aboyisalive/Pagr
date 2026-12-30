// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  listNotebookHighlights,
  notebookHighlightsQueryKey,
  type Highlight,
} from "@/lib/api/highlights";
import { highlightColorDef } from "@/lib/highlight/colors";

/**
 * Every highlight in the notebook, newest first (Phase 9). Clicking
 * one opens its source at the passage with the highlight card open.
 */
export function HighlightsPanel({
  notebookId,
  onOpenHighlight,
}: {
  notebookId: string;
  onOpenHighlight: (highlight: Highlight) => void;
}) {
  const { t } = useTranslation();
  const highlights = useQuery({
    queryKey: notebookHighlightsQueryKey(notebookId),
    queryFn: () => listNotebookHighlights(notebookId),
  });

  const items = useMemo(() => {
    return [...(highlights.data ?? [])].sort((a, b) =>
      b.created_at.localeCompare(a.created_at),
    );
  }, [highlights.data]);

  if (highlights.isPending) {
    return (
      <p
        aria-busy="true"
        className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground"
      >
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        {t("shell.loading")}
      </p>
    );
  }

  if (highlights.isError) {
    return (
      <div className="space-y-3 px-1 py-2">
        <p role="alert" className="text-sm text-destructive-text">
          {t("workspace.highlightsLoadFailed")}
        </p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void highlights.refetch()}
        >
          {t("shell.retry")}
        </Button>
      </div>
    );
  }

  if (items.length === 0) {
    return (
      <div className="px-1 py-6 text-center">
        <h2 className="text-sm font-semibold">
          {t("workspace.highlightsEmptyTitle")}
        </h2>
        <p className="mx-auto mt-1 max-w-xs text-xs leading-relaxed text-muted-foreground">
          {t("workspace.highlightsEmptyBody")}
        </p>
      </div>
    );
  }

  return (
    <ul className="min-h-0 space-y-1.5 overflow-y-auto pb-1 pr-0.5">
      {items.map((highlight) => (
        <li key={highlight.id}>
          <button
            type="button"
            onClick={() => onOpenHighlight(highlight)}
            className="glass app-panel flex min-h-11 w-full items-start gap-2.5 p-3 text-left transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <span className="sr-only">
              {t(highlightColorDef(highlight.color).labelKey)} —{" "}
            </span>
            <span
              aria-hidden="true"
              className="mt-1 size-3 shrink-0 rounded-full shadow-[0_0_0_1px_rgb(0_0_0/0.25)]"
              style={{
                backgroundColor: highlightColorDef(highlight.color).swatch,
              }}
            />
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-medium">
                {highlight.source_title ?? ""}
                {highlight.source_title
                  ? ` · ${t("workspace.highlightOnPage", { page: highlight.anchor.page })}`
                  : t("workspace.highlightOnPage", {
                      page: highlight.anchor.page,
                    })}
              </span>
              <span className="mt-0.5 line-clamp-3 block text-xs leading-relaxed">
                {highlight.anchor.quote}
              </span>
              {highlight.note ? (
                <span className="mt-1 line-clamp-2 block text-xs italic leading-relaxed text-muted-foreground">
                  {highlight.note}
                </span>
              ) : null}
            </span>
          </button>
        </li>
      ))}
    </ul>
  );
}
