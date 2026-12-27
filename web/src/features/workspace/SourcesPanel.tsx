// SPDX-License-Identifier: AGPL-3.0-only
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  FileText,
  Link2,
  Loader2,
  Plus,
  Trash2,
  Type,
  MonitorPlay,
  BookOpen,
  Sparkles,
} from "lucide-react";
import { useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  addSource,
  deleteSource,
  listSources,
  setSourceEnabled,
  sourcesQueryKey,
  summarizeSource,
  type Source,
  type SourceType,
} from "@/lib/api/sources";
import { summariseSourceOnDevice } from "@/features/ondevice/generate";
import { useModelPaths } from "@/features/ondevice/useModelPath";
import { mockSummaryFor } from "@/lib/api/clientGeneration";
import type { ProviderConnection } from "@/lib/api/connections";
import { cachePdf, forgetPdf } from "@/lib/pdfCache";
import { cn } from "@/lib/utils";

const TYPE_ICONS = {
  pdf: FileText,
  url: Link2,
  text: Type,
  youtube: MonitorPlay,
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
  const ids = useId();

  // Sources with a summary job in flight (plan 5.2: only ever from
  // the button, never automatically on add). Poll until the summary
  // lands on the source row, giving up after two minutes.
  const [summarizing, setSummarizing] = useState<Record<string, number>>({});
  const { browserEngine } = useModelPaths(usable);
  const [, setMockSummaryTick] = useState(0);

  const sources = useQuery({
    queryKey: sourcesQueryKey(notebookId),
    queryFn: () => listSources(notebookId),
    // Ingestion is async: poll while anything is queued/processing,
    // and while a requested summary has not landed yet.
    refetchInterval: (query) => {
      const data = query.state.data ?? [];
      if (
        data.some((s) => s.status === "queued" || s.status === "processing")
      ) {
        return 2500;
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
  const [type, setType] = useState<SourceType>("pdf");
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("");
  const [text, setText] = useState("");
  const [file, setFile] = useState<File | undefined>();
  const [formError, setFormError] = useState<string | undefined>();
  const [actionError, setActionError] = useState<string | undefined>();

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: sourcesQueryKey(notebookId) });

  const addMutation = useMutation({
    mutationFn: () =>
      addSource(notebookId, { type, title, url, text, file }),
    onSuccess: async (source) => {
      // Keep the uploaded PDF on this device for the PDF.js viewer
      // until the server can serve the original file (lib/pdfCache).
      if (file && type === "pdf") void cachePdf(source.id, file);
      setAdding(false);
      setTitle("");
      setUrl("");
      setText("");
      setFile(undefined);
      setFormError(undefined);
      await invalidate();
    },
    onError: () => setFormError(t("workspace.addFailed")),
  });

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
          !sources.data?.find((source) => source.id === id)?.summary,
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
    onMutate: (id) =>
      setSummarizing((prev) => ({ ...prev, [id]: Date.now() })),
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

  function onAdd(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (type === "pdf" && !file) return setFormError(t("workspace.fileRequired"));
    if ((type === "url" || type === "youtube") && !url.trim())
      return setFormError(t("workspace.urlRequired"));
    if (type === "text" && !text.trim())
      return setFormError(t("workspace.textRequired"));
    setFormError(undefined);
    addMutation.mutate();
  }

  const typeOptions: { value: SourceType; label: string }[] = [
    { value: "pdf", label: t("workspace.typePdf") },
    { value: "url", label: t("workspace.typeUrl") },
    { value: "text", label: t("workspace.typeText") },
    { value: "youtube", label: t("workspace.typeYoutube") },
  ];

  return (
    <section aria-label={t("workspace.sources")} className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center justify-between gap-2 px-1">
        <h2 className="text-sm font-semibold uppercase tracking-wide text-muted-foreground">
          {t("workspace.sources")}
        </h2>
        {!adding ? (
          <Button type="button" size="sm" onClick={() => setAdding(true)}>
            <Plus aria-hidden="true" />
            {t("workspace.addSource")}
          </Button>
        ) : null}
      </div>

      {actionError ? (
        <p role="alert" className="mt-3 rounded-xl bg-destructive px-3 py-2 text-sm font-medium text-destructive-foreground">
          {actionError}
        </p>
      ) : null}

      {adding ? (
        <form onSubmit={onAdd} className="glass-strong app-panel mt-3 space-y-4 p-4">
          <h3 className="font-semibold">{t("workspace.addSourceTitle")}</h3>
          <div role="group" aria-label={t("workspace.addSourceTitle")} className="flex flex-wrap gap-1">
            {typeOptions.map((option) => {
              const Icon = TYPE_ICONS[option.value];
              const active = type === option.value;
              return (
                <button
                  key={option.value}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setType(option.value)}
                  className={cn(
                    "inline-flex min-h-11 items-center gap-1.5 rounded-full px-3.5 text-sm font-medium transition-colors",
                    active
                      ? "bg-primary text-primary-foreground"
                      : "bg-secondary text-secondary-foreground hover:text-foreground",
                  )}
                >
                  <Icon aria-hidden="true" className="size-4" />
                  {option.label}
                </button>
              );
            })}
          </div>

          {type === "pdf" ? (
            <div className="space-y-2">
              <Label htmlFor={`${ids}-file`}>{t("workspace.fileLabel")}</Label>
              <Input
                id={`${ids}-file`}
                type="file"
                accept="application/pdf,.pdf"
                onChange={(e) => setFile(e.target.files?.[0])}
                className="py-2 file:mr-3 file:rounded-full file:border-0 file:bg-primary file:px-3 file:py-1 file:text-sm file:font-semibold file:text-primary-foreground"
              />
            </div>
          ) : null}
          {type === "url" || type === "youtube" ? (
            <div className="space-y-2">
              <Label htmlFor={`${ids}-url`}>
                {type === "youtube"
                  ? t("workspace.youtubeLabel")
                  : t("workspace.urlLabel")}
              </Label>
              <Input
                id={`${ids}-url`}
                type="url"
                inputMode="url"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                placeholder={t("workspace.urlPlaceholder")}
              />
            </div>
          ) : null}
          {type === "text" ? (
            <div className="space-y-2">
              <Label htmlFor={`${ids}-text`}>{t("workspace.textLabel")}</Label>
              <textarea
                id={`${ids}-text`}
                value={text}
                onChange={(e) => setText(e.target.value)}
                placeholder={t("workspace.textPlaceholder")}
                rows={6}
                className="w-full rounded-xl border border-input bg-background px-3 py-2 text-base text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:text-sm"
              />
            </div>
          ) : null}

          <div className="space-y-2">
            <Label htmlFor={`${ids}-title`}>
              {t("workspace.sourceTitleLabel")}
            </Label>
            <Input
              id={`${ids}-title`}
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder={t("workspace.sourceTitlePlaceholder")}
              maxLength={200}
            />
          </div>

          {formError ? (
            <p role="alert" className="text-sm text-destructive-text">
              {formError}
            </p>
          ) : null}

          <div className="flex flex-wrap gap-2">
            <Button
              type="submit"
              disabled={addMutation.isPending}
              aria-busy={addMutation.isPending}
            >
              {addMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : null}
              {addMutation.isPending ? t("workspace.adding") : t("workspace.add")}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setAdding(false)}>
              {t("workspace.cancel")}
            </Button>
          </div>
        </form>
      ) : null}

      <div className="chat-scroll mt-3 min-h-0 flex-1 overflow-y-auto pr-0.5">
        {sources.isPending ? (
          <p aria-busy="true" className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground">
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            {t("shell.loading")}
          </p>
        ) : sources.isError ? (
          <div className="glass app-panel space-y-3 p-4">
            <p role="alert" className="text-sm">{t("workspace.sourcesLoadFailed")}</p>
            <Button type="button" variant="outline" size="sm" onClick={() => void sources.refetch()}>
              {t("shell.retry")}
            </Button>
          </div>
        ) : sources.data.length === 0 ? (
          <div className="glass app-panel p-5 text-center">
            <FileText aria-hidden="true" className="mx-auto size-7 text-muted-foreground" />
            <h3 className="mt-2 font-semibold">{t("workspace.noSourcesTitle")}</h3>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("workspace.noSourcesBody")}
            </p>
          </div>
        ) : (
          <ul className="space-y-2 pb-2">
            {sources.data.map((source) => {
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
                      <p className="truncate text-sm font-semibold">{source.title}</p>
                      <p className="mt-1 flex flex-wrap items-center gap-1.5">
                        <StatusChip source={source} />
                        {source.page_count > 0 ? (
                          <span className="text-xs text-muted-foreground">
                            {t("workspace.pages", { count: source.page_count })}
                          </span>
                        ) : null}
                      </p>
                      {source.status === "failed" && source.error ? (
                        <p className="mt-1.5 text-xs text-destructive-text">{source.error}</p>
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
                      ) : mockSummaryFor(source.id) ? (
                        <div className="mt-2">
                          <p className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
                            {t("workspace.summaryLabel")}{" "}
                            <span
                              title={t("workspace.onDeviceHint")}
                              className="rounded-full bg-secondary px-2 py-0.5 text-[11px] font-semibold normal-case tracking-normal text-secondary-foreground"
                            >
                              {t("workspace.onDevice")}
                            </span>
                          </p>
                          <p className="mt-0.5 line-clamp-4 text-xs leading-relaxed text-muted-foreground">
                            {mockSummaryFor(source.id)?.summary}
                          </p>
                        </div>
                      ) : null}
                    </div>
                  </div>
                  <div className="mt-2.5 flex flex-wrap items-center gap-1">
                    <button
                      type="button"
                      role="switch"
                      aria-checked={source.enabled}
                      aria-label={t("workspace.toggleSource", { title: source.title })}
                      disabled={toggleMutation.isPending}
                      onClick={() => {
                        setActionError(undefined);
                        toggleMutation.mutate({ id: source.id, enabled: !source.enabled });
                      }}
                      className={cn(
                        "relative h-7 w-12 shrink-0 rounded-full transition-colors disabled:opacity-60",
                        source.enabled ? "bg-primary" : "bg-secondary",
                      )}
                    >
                      <span
                        aria-hidden="true"
                        className={cn(
                          "absolute top-1 size-5 rounded-full bg-[var(--primary-foreground)] shadow transition-all",
                          source.enabled ? "left-6" : "left-1",
                        )}
                      />
                    </button>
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
                        {summarizing[source.id] !== undefined &&
                        !source.summary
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
                      aria-label={t("workspace.deleteSource", { title: source.title })}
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
      </div>
    </section>
  );
}
