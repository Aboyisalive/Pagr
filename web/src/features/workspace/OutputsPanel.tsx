// SPDX-License-Identifier: AGPL-3.0-only
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  ArrowLeft,
  CircleHelp,
  FileText,
  GraduationCap,
  Loader2,
  NotebookPen,
  Sparkles,
  Square,
  Trash2,
  Newspaper,
} from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { Button } from "@/components/ui/button";
import { generateOutputOnDevice } from "@/features/ondevice/generate";
import { useModelPaths } from "@/features/ondevice/useModelPath";
import type { Citation } from "@/lib/api/chat";
import type { ProviderConnection } from "@/lib/api/connections";
import {
  deleteOutput,
  generateOutput,
  listOutputs,
  regenerateOutput,
  outputsQueryKey,
  type NotebookOutput,
  type OutputKind,
} from "@/lib/api/outputs";
import { cn } from "@/lib/utils";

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

function renderCited(
  output: NotebookOutput,
  onOpenCitation: (citation: Citation) => void,
  citationLabel: (n: number, title: string) => string,
): ReactNode[] {
  const byN = new Map(output.payload.citations.map((c) => [c.n, c]));
  return output.payload.body.split(/(\[\d+\])/g).map((part, index) => {
    const match = /^\[(\d+)\]$/.exec(part);
    const citation = match ? byN.get(Number(match[1])) : undefined;
    if (!match || !citation) return <span key={index}>{part}</span>;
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
  });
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
  const [openId, setOpenId] = useState<string | undefined>();
  const [generatingKind, setGeneratingKind] = useState<
    OutputKind | undefined
  >();
  const [streamingText, setStreamingText] = useState("");
  const [actionError, setActionError] = useState<string | undefined>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const abortRef = useRef<AbortController | undefined>(undefined);

  const outputs = useQuery({
    queryKey: outputsQueryKey(notebookId),
    queryFn: () => listOutputs(notebookId),
  });
  const openOutput = outputs.data?.find((o) => o.id === openId);
  const { active, browserEngine } = useModelPaths(usable);
  const canGenerate = Boolean(active) && enabledSourceIds.length > 0;

  async function generate(kind: OutputKind) {
    if (!active || generatingKind) return;
    setActionError(undefined);
    setGeneratingKind(kind);
    setStreamingText("");
    const controller = new AbortController();
    abortRef.current = controller;
    const kindLabel = t(
      KINDS.find((k) => k.kind === kind)?.labelKey ?? "",
    );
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
              language,
              sourceIds: enabledSourceIds,
              onToken: setStreamingText,
              signal: controller.signal,
            })
          ).output
        : await generateOutput({
            notebookId,
            kind,
            title,
            language,
            sourceIds: enabledSourceIds,
            usable: usable as { connection: ProviderConnection; model: string },
            onToken: setStreamingText,
            signal: controller.signal,
          });
      await queryClient.invalidateQueries({
        queryKey: outputsQueryKey(notebookId),
      });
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
      await queryClient.invalidateQueries({
        queryKey: outputsQueryKey(notebookId),
      });
    },
    onError: () => setActionError(t("workspace.outputDeleteFailed")),
  });

  const regenerateMutation = useMutation({
    mutationFn: (id: string) => regenerateOutput(id, usable),
    onSuccess: async (output) => {
      await queryClient.invalidateQueries({
        queryKey: outputsQueryKey(notebookId),
      });
      setOpenId(output.id);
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

  if (openOutput) {
    const kindMeta = KINDS.find((k) => k.kind === openOutput.kind);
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
              {t("workspace.outputVersion", { version: openOutput.version })}{" "}
              ·{" "}
              {t("workspace.outputSources", {
                count: openOutput.source_ids.length,
              })}
              {openOutput.model ? ` · ${openOutput.model}` : ""}
            </p>
          </div>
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
          <p className="whitespace-pre-wrap text-[15px] leading-relaxed">
            {renderCited(openOutput, onOpenCitation, (n, title) =>
              t("workspace.citationLabel", { n, title }),
            )}
          </p>
        </div>
        <div className="flex flex-wrap gap-2 pt-2">
          {usable ? (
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

      <div className="mt-3 grid grid-cols-2 gap-2">
        {KINDS.map(({ kind, icon: Icon, labelKey, bodyKey }) => {
          const busy = generatingKind === kind;
          return (
            <div key={kind} className="glass app-panel flex min-w-0 flex-col p-3">
              <Icon aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
              <h3 className="mt-1.5 text-sm font-semibold">{t(labelKey)}</h3>
              <p className="mt-0.5 line-clamp-2 flex-1 text-xs leading-relaxed text-muted-foreground">
                {t(bodyKey)}
              </p>
              {busy ? (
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
                  aria-label={t("workspace.generateOutput", {
                    kind: t(labelKey),
                  })}
                  onClick={() => void generate(kind)}
                >
                  <Sparkles aria-hidden="true" />
                  {t("workspace.generate")}
                </Button>
              )}
            </div>
          );
        })}
      </div>

      {generatingKind ? (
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
                    className={cn(
                      "glass app-panel w-full p-3.5 text-left transition-colors hover:bg-muted",
                    )}
                  >
                    <span className="flex items-center gap-2">
                      <Icon
                        aria-hidden="true"
                        className="size-4 shrink-0 text-muted-foreground"
                      />
                      <span className="min-w-0 flex-1 truncate text-sm font-semibold">
                        {output.title}
                      </span>
                      <span className="shrink-0 rounded-full bg-primary px-2 py-0.5 text-[11px] font-semibold text-primary-foreground">
                        {t("workspace.outputVersion", {
                          version: output.version,
                        })}
                      </span>
                    </span>
                    <span className="mt-1 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">
                      {output.payload.body}
                    </span>
                    <span className="mt-1.5 block text-[11px] text-muted-foreground">
                      {kindMeta ? t(kindMeta.labelKey) : output.kind} ·{" "}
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
