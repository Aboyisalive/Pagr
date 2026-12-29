// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Check,
  CircleHelp,
  Copy,
  FileText,
  GraduationCap,
  Loader2,
  Newspaper,
  NotebookPen,
  RotateCcw,
  Sparkles,
  Square,
  Trash2,
} from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { generateOutputOnDevice } from "@/features/ondevice/generate";
import { useModelPaths } from "@/features/ondevice/useModelPath";
import { ModelPicker } from "@/features/workspace/ModelPicker";
import type { Citation } from "@/lib/api/chat";
import type { ProviderConnection } from "@/lib/api/connections";
import {
  deleteOutput,
  generateOutput,
  listOutputs,
  outputsQueryKey,
  regenerateOutput,
  retryOutput,
  type NotebookOutput,
  type OutputKind,
} from "@/lib/api/outputs";
import { LANGUAGES, languageCode, languageName } from "@/lib/languages";
import { cn } from "@/lib/utils";

/**
 * Studio outputs (Phase 10). Connected-model generation queues a
 * server job (queued -> running -> ready/failed, polled here);
 * on-device generation streams in the browser and saves through
 * outputs/client. Language defaults to the notebook
 * output_language and can be overridden per generation, with an
 * optional focus. Sources are the notebook's enabled (selected)
 * sources. Several versions coexist; regenerate queues a new
 * version linked by title+kind, retry re-queues a failed row.
 */

const KINDS: {
  kind: OutputKind;
  icon: typeof FileText;
  labelKey: string;
  bodyKey: string;
}[] = [
  {
    kind: "summary",
    icon: FileText,
    labelKey: "workspace.outputKindSummary",
    bodyKey: "workspace.outputKindSummaryBody",
  },
  {
    kind: "study_guide",
    icon: GraduationCap,
    labelKey: "workspace.outputKindStudyGuide",
    bodyKey: "workspace.outputKindStudyGuideBody",
  },
  {
    kind: "faq",
    icon: CircleHelp,
    labelKey: "workspace.outputKindFaq",
    bodyKey: "workspace.outputKindFaqBody",
  },
  {
    kind: "briefing",
    icon: Newspaper,
    labelKey: "workspace.outputKindBriefing",
    bodyKey: "workspace.outputKindBriefingBody",
  },
];

function renderInline(
  text: string,
  output: NotebookOutput,
  onOpenCitation: (citation: Citation) => void,
  citationLabel: (n: number, title: string) => string,
): ReactNode[] {
  const byN = new Map(output.payload.citations.map((c) => [c.n, c]));
  return text.split(/(\[\d+\]|\*\*[^*]+\*\*)/g).map((part, index) => {
    const cite = /^\[(\d+)\]$/.exec(part);
    const citation = cite ? byN.get(Number(cite[1])) : undefined;
    if (cite && citation) {
      return (
        <button
          key={index}
          type="button"
          className="citation-chip mx-0.5"
          aria-label={citationLabel(citation.n, citation.source_title)}
          onClick={() => onOpenCitation(citation)}
        >
          {citation.n}
        </button>
      );
    }
    if (part.startsWith("**") && part.endsWith("**") && part.length > 4) {
      return <strong key={index}>{part.slice(2, -2)}</strong>;
    }
    return <span key={index}>{part}</span>;
  });
}

/** Minimal, safe Markdown rendering: headings, lists, bold, chips. */
function renderMarkdown(
  output: NotebookOutput,
  onOpenCitation: (citation: Citation) => void,
  citationLabel: (n: number, title: string) => string,
): ReactNode[] {
  const lines = output.payload.body.split("\n");
  const blocks: ReactNode[] = [];
  let list: string[] = [];
  const flushList = (key: string) => {
    if (list.length === 0) return;
    const items = list;
    list = [];
    blocks.push(
      <ul key={key} className="list-disc space-y-1 pl-5">
        {items.map((item, i) => (
          <li key={i}>
            {renderInline(item, output, onOpenCitation, citationLabel)}
          </li>
        ))}
      </ul>,
    );
  };
  lines.forEach((line, index) => {
    const trimmed = line.trim();
    const item =
      /^[-*]\s+(.*)$/.exec(trimmed) ?? /^\d+[.)]\s+(.*)$/.exec(trimmed);
    if (item) {
      list.push(item[1]);
      return;
    }
    flushList(`list-${index}`);
    if (!trimmed) return;
    const heading = /^(#{1,3})\s+(.*)$/.exec(trimmed);
    if (heading) {
      const text = renderInline(
        heading[2],
        output,
        onOpenCitation,
        citationLabel,
      );
      blocks.push(
        heading[1].length === 1 ? (
          <h3 key={index} className="text-lg font-bold tracking-tight">
            {text}
          </h3>
        ) : (
          <h4 key={index} className="pt-2 text-[15px] font-semibold">
            {text}
          </h4>
        ),
      );
      return;
    }
    blocks.push(
      <p key={index}>
        {renderInline(trimmed, output, onOpenCitation, citationLabel)}
      </p>,
    );
  });
  flushList("list-end");
  return blocks;
}

function StatusBadge({ output }: { output: NotebookOutput }) {
  const { t } = useTranslation();
  if (output.status === "ready") return null;
  const label =
    output.status === "queued"
      ? t("workspace.outputQueued")
      : output.status === "running"
        ? t("workspace.outputRunning")
        : t("workspace.outputFailed");
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-semibold",
        output.status === "failed"
          ? "bg-destructive text-destructive-foreground"
          : "bg-secondary text-secondary-foreground",
      )}
    >
      {output.status !== "failed" ? (
        <Loader2 aria-hidden="true" className="size-3 animate-spin" />
      ) : null}
      {label}
    </span>
  );
}

export function OutputsPanel({
  notebookId,
  enabledSourceIds,
  usable,
  language,
  onOpenCitation,
  onSaveToNote,
}: {
  notebookId: string;
  enabledSourceIds: string[];
  usable?: { connection: ProviderConnection; model: string };
  language?: string;
  onOpenCitation: (citation: Citation) => void;
  onSaveToNote: (input: {
    content: string;
    citations: Citation[];
    title?: string;
  }) => Promise<void>;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const ids = useId();
  const [openId, setOpenId] = useState<string | undefined>();
  const [generatingKind, setGeneratingKind] = useState<
    OutputKind | undefined
  >();
  const [streamingText, setStreamingText] = useState("");
  const [actionError, setActionError] = useState<string | undefined>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [copied, setCopied] = useState(false);
  const [selectedLanguage, setSelectedLanguage] = useState(() =>
    languageCode(language),
  );
  const [focus, setFocus] = useState("");
  const abortRef = useRef<AbortController | undefined>(undefined);

  // Notebook default language follows the notebook; the user can
  // still override per generation after that.
  useEffect(() => {
    setSelectedLanguage(languageCode(language));
  }, [notebookId, language]);

  const outputs = useQuery({
    queryKey: outputsQueryKey(notebookId),
    queryFn: () => listOutputs(notebookId),
    // Poll while a server job is queued/running (Phase 10 progress).
    refetchInterval: (query) =>
      query.state.data?.some(
        (o) => o.status === "queued" || o.status === "running",
      )
        ? 1500
        : false,
  });
  const openOutput = outputs.data?.find((o) => o.id === openId);
  const { active, browserEngine } = useModelPaths(usable, notebookId);
  const canGenerate = Boolean(active) && enabledSourceIds.length > 0;
  const invalidate = () =>
    queryClient.invalidateQueries({
      queryKey: outputsQueryKey(notebookId),
    });

  async function generate(kind: OutputKind) {
    if (!active || generatingKind) return;
    setActionError(undefined);
    setGeneratingKind(kind);
    setStreamingText("");
    const controller = new AbortController();
    abortRef.current = controller;
    const kindLabel = t(KINDS.find((k) => k.kind === kind)?.labelKey ?? "");
    const title = t("workspace.outputTitle", {
      kind: kindLabel,
      date: new Date().toLocaleDateString([], {
        month: "short",
        day: "numeric",
      }),
    });
    try {
      const output = browserEngine
        ? (
            await generateOutputOnDevice({
              engine: browserEngine,
              notebookId,
              kind,
              title,
              language: selectedLanguage,
              focus: focus.trim() || undefined,
              sourceIds: enabledSourceIds,
              onToken: setStreamingText,
              signal: controller.signal,
            })
          ).output
        : await generateOutput({
            notebookId,
            kind,
            title,
            language: selectedLanguage,
            focus: focus.trim() || undefined,
            sourceIds: enabledSourceIds,
            usable: usable as { connection: ProviderConnection; model: string },
          });
      await invalidate();
      setOpenId(output.id);
    } catch {
      if (!controller.signal.aborted) {
        setActionError(t("workspace.outputGenerateFailed"));
      }
    } finally {
      setGeneratingKind(undefined);
      setStreamingText("");
      abortRef.current = undefined;
    }
  }

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteOutput(id),
    onSuccess: async () => {
      setConfirmDelete(false);
      setOpenId(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("workspace.outputDeleteFailed")),
  });

  const regenerateMutation = useMutation({
    mutationFn: (id: string) => regenerateOutput(id, usable),
    onSuccess: async (output) => {
      await invalidate();
      setOpenId(output.id);
    },
    onError: () => setActionError(t("workspace.outputGenerateFailed")),
  });

  const retryMutation = useMutation({
    mutationFn: (id: string) => retryOutput(id, usable),
    onSuccess: async () => {
      setActionError(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("workspace.outputGenerateFailed")),
  });

  const saveMutation = useMutation({
    mutationFn: (output: NotebookOutput) =>
      onSaveToNote({
        content: output.payload.body,
        citations: output.payload.citations,
        title: output.title,
      }),
    onError: () => setActionError(t("workspace.saveToNoteFailed")),
  });

  async function copyMarkdown(output: NotebookOutput) {
    try {
      await navigator.clipboard.writeText(output.payload.body);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setActionError(t("workspace.outputCopyFailed"));
    }
  }

  if (openOutput) {
    const kindMeta = KINDS.find((k) => k.kind === openOutput.kind);
    const busy =
      openOutput.status === "queued" || openOutput.status === "running";
    return (
      <section
        aria-label={t("workspace.outputs")}
        className="flex min-h-0 flex-1 flex-col"
      >
        <div className="flex items-center gap-1 px-0.5">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("workspace.backToOutputs")}
            onClick={() => setOpenId(undefined)}
          >
            <ArrowLeft aria-hidden="true" />
          </Button>
          <div className="min-w-0 flex-1">
            <h3 className="truncate text-sm font-semibold">
              {openOutput.title}
            </h3>
            <p className="text-[11px] text-muted-foreground">
              {kindMeta ? t(kindMeta.labelKey) : openOutput.kind} ·{" "}
              {t("workspace.outputVersion", { version: openOutput.version })} ·{" "}
              {languageName(openOutput.language)} ·{" "}
              {t("workspace.outputSources", {
                count: openOutput.source_ids.length,
              })}
              {openOutput.model ? ` · ${openOutput.model}` : ""}
              {openOutput.focus
                ? ` · ${t("workspace.outputFocusMeta")}: ${openOutput.focus}`
                : ""}
            </p>
          </div>
          <StatusBadge output={openOutput} />
          {confirmDelete ? (
            <>
              <span className="text-xs font-medium">
                {t("workspace.deleteOutputConfirm")}
              </span>
              <Button
                type="button"
                size="sm"
                disabled={deleteMutation.isPending}
                onClick={() => deleteMutation.mutate(openOutput.id)}
              >
                {t("notebooks.delete")}
              </Button>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => setConfirmDelete(false)}
              >
                {t("workspace.cancel")}
              </Button>
            </>
          ) : (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t("workspace.deleteOutput", {
                title: openOutput.title,
              })}
              onClick={() => setConfirmDelete(true)}
            >
              <Trash2 aria-hidden="true" />
            </Button>
          )}
        </div>
        {actionError ? (
          <p role="alert" className="px-1 pt-2 text-sm text-destructive-text">
            {actionError}
          </p>
        ) : null}
        <div className="chat-scroll min-h-0 flex-1 overflow-y-auto px-1 py-3">
          {busy ? (
            <p
              aria-busy="true"
              aria-live="polite"
              className="flex items-center gap-2 text-sm text-muted-foreground"
            >
              <Loader2 aria-hidden="true" className="size-4 animate-spin" />
              {openOutput.status === "queued"
                ? t("workspace.outputQueuedBody")
                : t("workspace.outputRunningBody")}
            </p>
          ) : openOutput.status === "failed" ? (
            <div className="glass app-panel space-y-2 p-4">
              <p role="alert" className="text-sm font-medium">
                {t("workspace.outputFailedBody")}
              </p>
              {openOutput.error ? (
                <p className="text-xs text-muted-foreground">
                  {openOutput.error}
                </p>
              ) : null}
              <p className="text-sm">
                <Link
                  to="/app/connect"
                  className="font-semibold underline underline-offset-4"
                >
                  {t("workspace.outputSwitchConnection")}
                </Link>
              </p>
            </div>
          ) : (
            <div className="space-y-3 text-[15px] leading-relaxed">
              {renderMarkdown(openOutput, onOpenCitation, (n, title) =>
                t("workspace.citationLabel", { n, title }),
              )}
            </div>
          )}
        </div>
        <div className="flex flex-wrap gap-2 pt-2">
          {openOutput.status === "failed" && usable ? (
            <Button
              type="button"
              size="sm"
              disabled={retryMutation.isPending}
              aria-busy={retryMutation.isPending}
              onClick={() => retryMutation.mutate(openOutput.id)}
            >
              {retryMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : (
                <RotateCcw aria-hidden="true" />
              )}
              {t("workspace.retryOutput")}
            </Button>
          ) : null}
          {usable && !busy ? (
            <Button
              type="button"
              variant="secondary"
              size="sm"
              title={t("workspace.regenerateOutputHint")}
              disabled={regenerateMutation.isPending}
              aria-busy={regenerateMutation.isPending}
              onClick={() => regenerateMutation.mutate(openOutput.id)}
            >
              {regenerateMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : (
                <Sparkles aria-hidden="true" />
              )}
              {t("workspace.regenerateOutput")}
            </Button>
          ) : null}
          {openOutput.status === "ready" ? (
            <>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                onClick={() => void copyMarkdown(openOutput)}
              >
                {copied ? (
                  <Check aria-hidden="true" />
                ) : (
                  <Copy aria-hidden="true" />
                )}
                {copied
                  ? t("workspace.outputCopied")
                  : t("workspace.copyMarkdown")}
              </Button>
              <Button
                type="button"
                variant="secondary"
                size="sm"
                disabled={saveMutation.isPending}
                onClick={() => saveMutation.mutate(openOutput)}
              >
                {saveMutation.isPending ? (
                  <Loader2 aria-hidden="true" className="animate-spin" />
                ) : (
                  <NotebookPen aria-hidden="true" />
                )}
                {t("workspace.saveOutputToNote")}
              </Button>
            </>
          ) : null}
        </div>
      </section>
    );
  }

  return (
    <section
      aria-label={t("workspace.outputs")}
      className="chat-scroll flex min-h-0 flex-1 flex-col overflow-y-auto pr-0.5"
    >
      <h2 className="flex items-center gap-2 px-1 text-sm font-semibold uppercase tracking-wide text-muted-foreground">
        {t("workspace.studio")}
      </h2>

      {!active ? (
        <p className="mt-3 rounded-xl bg-secondary px-3 py-2.5 text-sm text-secondary-foreground">
          {t("workspace.outputConnectModel")}{" "}
          <Link
            to="/app/connect"
            className="font-semibold underline underline-offset-4"
          >
            {t("connect.bannerAction")}
          </Link>
        </p>
      ) : enabledSourceIds.length === 0 ? (
        <p className="mt-3 rounded-xl bg-secondary px-3 py-2.5 text-sm text-secondary-foreground">
          {t("workspace.outputNoSources")}
        </p>
      ) : null}

      {actionError ? (
        <p
          role="alert"
          className="mt-3 rounded-xl bg-destructive px-3 py-2 text-sm font-medium text-destructive-foreground"
        >
          {actionError}
        </p>
      ) : null}

      <ModelPicker notebookId={notebookId} usable={usable} />
      <div className="mt-3 space-y-2 px-0.5">
        <div className="flex items-center gap-2">
          <label
            htmlFor={`${ids}-language`}
            className="shrink-0 text-xs font-semibold text-muted-foreground"
          >
            {t("workspace.outputLanguage")}
          </label>
          <select
            id={`${ids}-language`}
            value={selectedLanguage}
            onChange={(e) =>
              setSelectedLanguage(e.target.value as typeof selectedLanguage)
            }
            className="min-h-11 min-w-0 flex-1 rounded-full border border-input bg-background px-3 text-sm font-medium text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            {LANGUAGES.map((lang) => (
              <option key={lang.code} value={lang.code}>
                {lang.name}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label
            htmlFor={`${ids}-focus`}
            className="text-xs font-semibold text-muted-foreground"
          >
            {t("workspace.outputFocusLabel")}
          </label>
          <Input
            id={`${ids}-focus`}
            value={focus}
            onChange={(e) => setFocus(e.target.value)}
            maxLength={500}
            placeholder={t("workspace.outputFocusPlaceholder")}
            className="mt-1 rounded-full"
          />
        </div>
        <p className="text-[11px] text-muted-foreground" aria-live="polite">
          {t("workspace.outputFromSelected", {
            count: enabledSourceIds.length,
          })}
        </p>
      </div>

      <div className="mt-3 grid grid-cols-2 gap-2">
        {KINDS.map(({ kind, icon: Icon, labelKey, bodyKey }) => {
          const busy = generatingKind === kind;
          return (
            <div
              key={kind}
              className="glass app-panel flex min-w-0 flex-col p-3"
            >
              <Icon
                aria-hidden="true"
                className="size-5 shrink-0 text-muted-foreground"
              />
              <h3 className="mt-1.5 text-sm font-semibold">{t(labelKey)}</h3>
              <p className="mt-0.5 line-clamp-2 flex-1 text-xs leading-relaxed text-muted-foreground">
                {t(bodyKey)}
              </p>
              {busy && browserEngine ? (
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  className="mt-2.5 self-start"
                  aria-label={t("workspace.stop")}
                  onClick={() => abortRef.current?.abort()}
                >
                  <Square aria-hidden="true" />
                  {t("workspace.generating")}
                </Button>
              ) : (
                <Button
                  type="button"
                  size="sm"
                  className="mt-2.5 self-start"
                  disabled={!canGenerate || Boolean(generatingKind)}
                  aria-busy={busy}
                  aria-label={t("workspace.generateOutput", {
                    kind: t(labelKey),
                  })}
                  onClick={() => void generate(kind)}
                >
                  {busy ? (
                    <Loader2 aria-hidden="true" className="animate-spin" />
                  ) : (
                    <Sparkles aria-hidden="true" />
                  )}
                  {busy
                    ? t("workspace.outputQueueing")
                    : t("workspace.generate")}
                </Button>
              )}
            </div>
          );
        })}
      </div>

      {generatingKind && browserEngine ? (
        <div
          aria-busy="true"
          className="glass app-panel mt-3 max-h-40 overflow-y-auto p-3.5"
        >
          <p className="flex items-center gap-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
            <Loader2 aria-hidden="true" className="size-3.5 animate-spin" />
            {t("workspace.generating")}
          </p>
          {streamingText ? (
            <p className="mt-1.5 whitespace-pre-wrap text-xs leading-relaxed text-muted-foreground">
              {streamingText}
            </p>
          ) : null}
        </div>
      ) : null}

      <h3 className="mt-5 px-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
        {t("workspace.savedOutputs")}
      </h3>
      <div className="chat-scroll mt-2 min-h-0 flex-1 overflow-y-auto pr-0.5">
        {outputs.isPending ? (
          <p
            aria-busy="true"
            className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground"
          >
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            {t("shell.loading")}
          </p>
        ) : outputs.isError ? (
          <div className="glass app-panel space-y-3 p-4">
            <p role="alert" className="text-sm">
              {t("workspace.outputsLoadFailed")}
            </p>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => void outputs.refetch()}
            >
              {t("shell.retry")}
            </Button>
          </div>
        ) : outputs.data.length === 0 ? (
          <div className="glass app-panel p-5 text-center">
            <Sparkles
              aria-hidden="true"
              className="mx-auto size-7 text-muted-foreground"
            />
            <h3 className="mt-2 font-semibold">
              {t("workspace.outputsEmptyTitle")}
            </h3>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("workspace.outputsEmptyBody")}
            </p>
          </div>
        ) : (
          <ul className="space-y-2 pb-2">
            {outputs.data.map((output) => {
              const kindMeta = KINDS.find((k) => k.kind === output.kind);
              const Icon = kindMeta?.icon ?? FileText;
              return (
                <li key={output.id}>
                  <button
                    type="button"
                    aria-label={t("workspace.openOutput", {
                      title: output.title,
                    })}
                    onClick={() => setOpenId(output.id)}
                    className="glass app-panel w-full p-3.5 text-left transition-colors hover:bg-muted"
                  >
                    <span className="flex items-center gap-2">
                      <Icon
                        aria-hidden="true"
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 flex-1 truncate text-sm font-semibold">
                        {output.title}
                      </span>
                      <StatusBadge output={output} />
                      <span className="shrink-0 rounded-full bg-primary px-2 py-0.5 text-[11px] font-semibold text-primary-foreground">
                        {t("workspace.outputVersion", {
                          version: output.version,
                        })}
                      </span>
                    </span>
                    <span className="mt-1 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">
                      {output.status === "ready"
                        ? output.payload.body.replace(/[#*]/g, "")
                        : output.status === "failed"
                          ? (output.error ?? t("workspace.outputFailedBody"))
                          : t("workspace.outputRunningBody")}
                    </span>
                    <span className="mt-1.5 block text-[11px] text-muted-foreground">
                      {kindMeta ? t(kindMeta.labelKey) : output.kind} ·{" "}
                      {languageName(output.language)} ·{" "}
                      {new Date(output.created_at).toLocaleDateString([], {
                        month: "short",
                        day: "numeric",
                      })}{" "}
                      ·{" "}
                      {t("workspace.outputSources", {
                        count: output.source_ids.length,
                      })}
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}
