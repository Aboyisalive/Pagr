// SPDX-License-Identifier: AGPL-3.0-only
import {
  useInfiniteQuery,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  FileText,
  FileType2,
  Link2,
  Loader2,
  Plus,
  Trash2,
  Type,
  Mic,
  Camera,
  MonitorPlay,
  BookOpen,
  Sparkles,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { AddSourceModal } from "./AddSourceModal";
import {
  deleteSource,
  listSources,
  setSourceEnabled,
  sourcesQueryKey,
  summarizeSource,
  type Source,
} from "@/lib/api/sources";
import { summariseSourceOnDevice } from "@/features/ondevice/generate";
import { useModelPaths } from "@/features/ondevice/useModelPath";
import type { ProviderConnection } from "@/lib/api/connections";
import { forgetPdf } from "@/lib/pdfCache";
import { DEFAULT_LIST_LIMIT } from "@/lib/api/client";
import { cn } from "@/lib/utils";

/** Sources list page size (Phase 12 pagination): one API page per load. */
const SOURCES_PAGE_SIZE = DEFAULT_LIST_LIMIT;

const TYPE_ICONS = {
  pdf: FileText,
  document: FileType2,
  url: Link2,
  text: Type,
  youtube: MonitorPlay,
  voice: Mic,
  capture: Camera,
} as const;

function StatusChip({ source }: { source: Source }) {
  const { t } = useTranslation();
  const config = {
    queued: { icon: Clock, label: t("workspace.statusQueued") },
    processing: { icon: Loader2, label: t("workspace.statusProcessing") },
    ready: { icon: CheckCircle2, label: t("workspace.statusReady") },
    failed: { icon: AlertCircle, label: t("workspace.statusFailed") },
  }[source.status];
  const Icon = config.icon;
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-semibold",
        source.status === "ready"
          ? "bg-primary text-primary-foreground"
          : source.status === "failed"
            ? "bg-destructive text-destructive-foreground"
            : "bg-secondary text-secondary-foreground",
      )}
    >
      <Icon
        aria-hidden="true"
        className={cn(
          "size-3.5",
          source.status === "processing" && "animate-spin",
        )}
      />
      {config.label}
    </span>
  );
}

export function SourcesPanel({
  notebookId,
  highlightedSourceId,
  onOpenSource,
  usable,
}: {
  notebookId: string;
  highlightedSourceId?: string;
  onOpenSource?: (source: Source) => void;
  usable?: { connection: ProviderConnection; model: string };
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();

  // Sources with a summary job in flight (plan 5.2: only ever from
  // the button, never automatically on add). Poll until the summary
  // lands on the source row, giving up after two minutes.
  const [summarizing, setSummarizing] = useState<Record<string, number>>({});
  const { browserEngine } = useModelPaths(usable);
  const [, setMockSummaryTick] = useState(0);

  const sources = useInfiniteQuery({
    queryKey: sourcesQueryKey(notebookId),
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      listSources(notebookId, {
        limit: SOURCES_PAGE_SIZE,
        offset: pageParam,
      }),
    getNextPageParam: (lastPage, allPages) =>
      lastPage.length === SOURCES_PAGE_SIZE
        ? allPages.reduce((total, page) => total + page.length, 0)
        : undefined,
    // Ingestion is async: poll while anything is queued/processing,
    // and while a requested summary has not landed yet.
    refetchInterval: (query) => {
      const data = query.state.data?.pages.flatMap((page) => page) ?? [];
      if (
        data.some((s) => s.status === "queued" || s.status === "processing")
      ) {
        return 2000;
      }
      const waiting = data.some(
        (s) =>
          summarizing[s.id] !== undefined &&
          !s.summary &&
          Date.now() - summarizing[s.id] < 120_000,
      );
      return waiting ? 3000 : false;
    },
  });

  const [adding, setAdding] = useState(false);
  const [actionError, setActionError] = useState<string | undefined>();

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: sourcesQueryKey(notebookId) });

  const toggleMutation = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      setSourceEnabled(id, enabled),
    onSuccess: invalidate,
    onError: () => setActionError(t("workspace.toggleFailed")),
  });

  const deleteMutation = useMutation({
    mutationFn: async (id: string) => {
      await deleteSource(id);
      void forgetPdf(id);
    },
    onSuccess: invalidate,
    onError: () => setActionError(t("workspace.deleteSourceFailed")),
  });

  // A summary job can finish without producing a summary (e.g. no
  // model connected): stop waiting after two minutes and say so,
  // instead of leaving the button spinning forever.
  useEffect(() => {
    if (Object.keys(summarizing).length === 0) return;
    const timer = setInterval(() => {
      const now = Date.now();
      const expired = Object.entries(summarizing).filter(
        ([id, started]) =>
          now - started >= 120_000 &&
          !(sources.data?.pages.flatMap((page) => page) ?? []).find(
            (source) => source.id === id,
          )?.summary,
      );
      if (expired.length > 0) {
        setSummarizing((prev) => {
          const next = { ...prev };
          for (const [id] of expired) delete next[id];
          return next;
        });
        setActionError(t("workspace.summaryFailed"));
      }
    }, 5000);
    return () => clearInterval(timer);
  }, [summarizing, sources.data, t]);

  const summarizeMutation = useMutation({
    mutationFn: async (id: string) => {
      // On-device / local-endpoint path: generate in the browser and
      // save through summary/client (plan 6.1); the server job path
      // stays for connected providers.
      if (browserEngine) {
        const controller = new AbortController();
        await summariseSourceOnDevice({
          engine: browserEngine,
          notebookId,
          sourceId: id,
          signal: controller.signal,
        });
        setMockSummaryTick((n) => n + 1);
        setSummarizing((prev) => {
          const next = { ...prev };
          delete next[id];
          return next;
        });
        return;
      }
      await summarizeSource(id);
    },
    onMutate: (id) => setSummarizing((prev) => ({ ...prev, [id]: Date.now() })),
    onSuccess: invalidate,
    onError: (_error, id) => {
      setSummarizing((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      setActionError(t("workspace.summaryFailed"));
    },
  });

  const allSources = sources.data?.pages.flatMap((page) => page) ?? [];
  const selectedCount = allSources.filter((s) => s.enabled).length;
  const bulkMutation = useMutation({
    mutationFn: async (enabled: boolean) => {
      const targets = allSources.filter((s) => s.enabled !== enabled);
      await Promise.all(targets.map((s) => setSourceEnabled(s.id, enabled)));
    },
    onSuccess: invalidate,
    onError: () => setActionError(t("workspace.toggleFailed")),
  });

  return (
    <section
      aria-label={t("workspace.sources")}
      className="flex min-h-0 flex-1 flex-col"
    >
      <div className="flex items-center justify-end gap-2 px-1">
        <span className="text-xs text-muted-foreground" aria-live="polite">
          {allSources.length > 0
            ? t("workspace.sourcesSelected", {
                count: selectedCount,
                total: allSources.length,
              })
            : ""}
        </span>
      </div>

      {/* Notes live in the right pane; no duplicate create-note here. */}
      <div className="mt-3">
        <Button
          type="button"
          size="sm"
          className="w-full"
          onClick={() => setAdding(true)}
        >
          <Plus aria-hidden="true" />
          {t("workspace.addSources")}
        </Button>
      </div>

      {allSources.length > 0 ? (
        <div className="mt-2 flex items-center gap-1 px-1">
          <label className="flex min-h-11 flex-1 cursor-pointer items-center gap-2 text-sm font-medium">
            <input
              type="checkbox"
              aria-label={t("workspace.selectAllSources")}
              checked={selectedCount === allSources.length}
              ref={(el) => {
                if (el) {
                  el.indeterminate =
                    selectedCount > 0 && selectedCount < allSources.length;
                }
              }}
              disabled={bulkMutation.isPending}
              onChange={(e) => {
                setActionError(undefined);
                bulkMutation.mutate(e.target.checked);
              }}
              className="size-5 shrink-0 accent-[var(--primary)]"
            />
            {t("workspace.selectAllSources")}
          </label>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={bulkMutation.isPending || selectedCount === 0}
            onClick={() => {
              setActionError(undefined);
              bulkMutation.mutate(false);
            }}
          >
            {t("workspace.selectNoneSources")}
          </Button>
        </div>
      ) : null}

      {actionError ? (
        <p
          role="alert"
          className="mt-3 rounded-xl bg-destructive px-3 py-2 text-sm font-medium text-destructive-foreground"
        >
          {actionError}
        </p>
      ) : null}

      <div className="chat-scroll mt-3 min-h-0 flex-1 overflow-y-auto pr-0.5">
        {sources.isPending ? (
          <p
            aria-busy="true"
            className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground"
          >
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            {t("shell.loading")}
          </p>
        ) : sources.isError ? (
          <div className="glass app-panel space-y-3 p-4">
            <p role="alert" className="text-sm">
              {t("workspace.sourcesLoadFailed")}
            </p>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => void sources.refetch()}
            >
              {t("shell.retry")}
            </Button>
          </div>
        ) : allSources.length === 0 ? (
          <div className="glass app-panel p-5 text-center">
            <FileText
              aria-hidden="true"
              className="mx-auto size-7 text-muted-foreground"
            />
            <h2 className="mt-2 font-semibold">
              {t("workspace.noSourcesTitle")}
            </h2>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("workspace.noSourcesBody")}
            </p>
          </div>
        ) : (
          <ul className="space-y-2 pb-2">
            {allSources.map((source) => {
              const Icon = TYPE_ICONS[source.type];
              const highlighted = source.id === highlightedSourceId;
              return (
                <li
                  key={source.id}
                  className={cn(
                    "glass app-panel p-3.5",
                    highlighted && "outline outline-2 outline-[var(--ring)]",
                    !source.enabled && "opacity-60",
                  )}
                >
                  <div className="flex items-start gap-2.5">
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground">
                      <Icon aria-hidden="true" className="size-4" />
                    </span>
                    <div className="min-w-0 flex-1">
                      <p
                        className="truncate text-sm font-semibold"
                        title={source.title}
                      >
                        {source.title}
                      </p>
                      <p className="mt-1 flex flex-wrap items-center gap-1.5">
                        <StatusChip source={source} />
                        {source.type === "document" && source.original_ref ? (
                          <span className="text-xs uppercase text-muted-foreground">
                            {source.original_ref.split(".").pop()}
                          </span>
                        ) : null}
                        {source.type === "pdf" && source.page_count > 0 ? (
                          <span className="text-xs text-muted-foreground">
                            {t("workspace.pages", { count: source.page_count })}
                          </span>
                        ) : null}
                        {source.type === "voice" && source.audio_duration_ms ? (
                          <span className="text-xs text-muted-foreground">
                            {t("voice.duration", {
                              time: `${Math.floor(source.audio_duration_ms / 60000)}:${String(Math.floor(source.audio_duration_ms / 1000) % 60).padStart(2, "0")}`,
                            })}
                          </span>
                        ) : null}
                      </p>
                      {source.status === "failed" && source.error ? (
                        <p className="mt-1.5 text-xs text-destructive-text">
                          {source.error}
                        </p>
                      ) : null}
                      {source.summary ? (
                        <div className="mt-2">
                          <p className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
                            {t("workspace.summaryLabel")}
                          </p>
                          <p className="mt-0.5 line-clamp-4 text-xs leading-relaxed text-muted-foreground">
                            {source.summary}
                          </p>
                          {source.key_topics.length > 0 ? (
                            <p
                              aria-label={t("workspace.keyTopicsLabel")}
                              className="mt-1.5 flex flex-wrap gap-1"
                            >
                              {source.key_topics.map((topic) => (
                                <span
                                  key={topic}
                                  className="rounded-full bg-secondary px-2 py-0.5 text-[11px] font-medium text-secondary-foreground"
                                >
                                  {topic}
                                </span>
                              ))}
                            </p>
                          ) : null}
                        </div>
                      ) : null}
                    </div>
                  </div>
                  <div className="mt-2.5 flex flex-wrap items-center gap-1">
                    <label className="flex min-h-11 cursor-pointer items-center">
                      <input
                        type="checkbox"
                        aria-label={t("workspace.toggleSource", {
                          title: source.title,
                        })}
                        checked={source.enabled}
                        disabled={toggleMutation.isPending}
                        onChange={() => {
                          setActionError(undefined);
                          toggleMutation.mutate({
                            id: source.id,
                            enabled: !source.enabled,
                          });
                        }}
                        className="size-5 shrink-0 accent-[var(--primary)]"
                      />
                    </label>
                    {source.status === "ready" && onOpenSource ? (
                      <Button
                        type="button"
                        variant="secondary"
                        size="sm"
                        aria-label={t("workspace.openSourceViewer", {
                          title: source.title,
                        })}
                        onClick={() => onOpenSource(source)}
                      >
                        <BookOpen aria-hidden="true" />
                        {t("workspace.open")}
                      </Button>
                    ) : null}
                    {source.status === "ready" ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        disabled={
                          summarizeMutation.isPending ||
                          (summarizing[source.id] !== undefined &&
                            !source.summary)
                        }
                        aria-busy={
                          summarizing[source.id] !== undefined &&
                          !source.summary
                        }
                        onClick={() => {
                          setActionError(undefined);
                          summarizeMutation.mutate(source.id);
                        }}
                      >
                        {summarizing[source.id] !== undefined &&
                        !source.summary ? (
                          <Loader2
                            aria-hidden="true"
                            className="animate-spin"
                          />
                        ) : (
                          <Sparkles aria-hidden="true" />
                        )}
                        {summarizing[source.id] !== undefined && !source.summary
                          ? t("workspace.generatingSummary")
                          : source.summary
                            ? t("workspace.regenerateSummary")
                            : t("workspace.generateSummary")}
                      </Button>
                    ) : null}
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="ml-auto"
                      aria-label={t("workspace.deleteSource", {
                        title: source.title,
                      })}
                      disabled={deleteMutation.isPending}
                      onClick={() => {
                        setActionError(undefined);
                        deleteMutation.mutate(source.id);
                      }}
                    >
                      <Trash2 aria-hidden="true" />
                    </Button>
                  </div>
                </li>
              );
            })}
          </ul>
        )}

        {sources.hasNextPage ? (
          <div className="flex flex-col items-center gap-2 pb-2 pt-1">
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={sources.isFetchingNextPage}
              aria-busy={sources.isFetchingNextPage}
              onClick={() => void sources.fetchNextPage()}
            >
              {sources.isFetchingNextPage ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : null}
              {t("workspace.loadMoreSources")}
            </Button>
            {sources.isFetchNextPageError ? (
              <p role="alert" className="text-sm text-destructive-text">
                {t("workspace.loadMoreSourcesFailed")}
              </p>
            ) : null}
          </div>
        ) : null}
      </div>

      {adding ? (
        <AddSourceModal
          notebookId={notebookId}
          sourceCount={allSources.length}
          onClose={() => setAdding(false)}
        />
      ) : null}
    </section>
  );
}
