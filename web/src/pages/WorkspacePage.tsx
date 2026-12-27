// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import {
  ArrowLeft,
  FileText,
  Loader2,
  MessageSquare,
  NotebookPen,
  Sparkles,
} from "lucide-react";
import { useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { Button } from "@/components/ui/button";
import { ChatPanel } from "@/features/workspace/ChatPanel";
import { NotesPanel } from "@/features/workspace/NotesPanel";
import {
  SourceViewer,
  type ViewerSelection,
} from "@/features/workspace/SourceViewer";
import { SourcesPanel } from "@/features/workspace/SourcesPanel";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import type { Citation } from "@/lib/api/chat";
import { getNotebook, notebookQueryKey } from "@/lib/api/notebooks";
import { createNote, notesQueryKey, textToDoc } from "@/lib/api/notes";
import { listSources, sourcesQueryKey } from "@/lib/api/sources";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

type Tab = "sources" | "chat" | "notes" | "outputs";

function Placeholder({
  title,
  body,
  icon: Icon,
}: {
  title: string;
  body: string;
  icon: typeof NotebookPen;
}) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center px-4 py-8 text-center">
      <Icon aria-hidden="true" className="size-7 text-muted-foreground" />
      <h3 className="mt-2 text-sm font-semibold">{title}</h3>
      <p className="mt-1 text-sm text-muted-foreground">{body}</p>
    </div>
  );
}

export function WorkspacePage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const [tab, setTab] = useState<Tab>("chat");
  const [highlightedSourceId, setHighlightedSourceId] = useState<
    string | undefined
  >();
  const [focusNoteId, setFocusNoteId] = useState<string | undefined>();
  const [viewer, setViewer] = useState<
    { sourceId: string; citation?: Citation } | undefined
  >();
  const [pendingSelection, setPendingSelection] = useState<
    ViewerSelection | undefined
  >();
  const queryClient = useQueryClient();
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);

  const notebook = useQuery({
    queryKey: notebookQueryKey(id),
    queryFn: () => getNotebook(id),
    enabled: Boolean(id),
  });
  const sources = useQuery({
    queryKey: sourcesQueryKey(id),
    queryFn: () => listSources(id),
    enabled: Boolean(id),
  });
  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: listConnections,
  });

  const usable = usableConnection(connections.data, {
    connectionId: selectedConnectionId,
    model: selectedModel,
  });
  const enabledSourceIds = useMemo(
    () =>
      (sources.data ?? [])
        .filter((s) => s.enabled && s.status === "ready")
        .map((s) => s.id),
    [sources.data],
  );

  function openCitation(citation: Citation) {
    setHighlightedSourceId(citation.source_id);
    setViewer({ sourceId: citation.source_id, citation });
  }

  const viewerSource = viewer
    ? sources.data?.find((source) => source.id === viewer.sourceId)
    : undefined;

  async function saveToNote(input: {
    content: string;
    citations: Citation[];
    messageId?: string;
    title?: string;
  }) {
    const citationLines = input.citations.map(
      (c) =>
        `[${c.n}] ${c.source_title}${c.page ? ` · ${t("workspace.page", { page: c.page })}` : ""} — ${c.quote}`,
    );
    const body =
      citationLines.length > 0
        ? `${input.content}\n\n${t("workspace.citationsHeading")}\n${citationLines.join("\n")}`
        : input.content;
    const note = await createNote(id, {
      title: input.title ?? t("workspace.savedAnswerTitle"),
      content: textToDoc(body),
      plain_text: body,
      from_message_id: input.messageId,
    });
    await queryClient.invalidateQueries({ queryKey: notesQueryKey(id) });
    setFocusNoteId(note.id);
    setTab("notes");
  }

  const tabs: { value: Tab; label: string; icon: typeof FileText }[] = [
    { value: "sources", label: t("workspace.sources"), icon: FileText },
    { value: "chat", label: t("workspace.chat"), icon: MessageSquare },
    { value: "notes", label: t("workspace.notes"), icon: NotebookPen },
    { value: "outputs", label: t("workspace.outputs"), icon: Sparkles },
  ];

  const panelClass = (value: Tab) =>
    cn(
      "glass app-panel min-h-0 flex-1 flex-col p-3 lg:flex",
      tab === value ? "flex" : "hidden",
    );

  return (
    <AppShell wide fill>
      <div className="flex items-center gap-2 px-1 pb-3 pt-4">
        <Button
          asChild
          variant="ghost"
          size="icon"
          aria-label={t("workspace.backToNotebooks")}
        >
          <Link to="/app">
            <ArrowLeft aria-hidden="true" />
          </Link>
        </Button>
        <h1 className="min-w-0 truncate text-lg font-bold tracking-tight sm:text-xl">
          {notebook.data?.title ?? t("shell.loading")}
        </h1>
      </div>

      {notebook.isPending ? (
        <p
          aria-busy="true"
          className="flex items-center gap-2 px-2 py-6 text-sm text-muted-foreground"
        >
          <Loader2 aria-hidden="true" className="size-4 animate-spin" />
          {t("shell.loading")}
        </p>
      ) : notebook.isError ? (
        <div className="glass app-panel mx-auto mt-6 w-full max-w-md space-y-3 p-5">
          <p role="alert" className="text-sm">
            {t("workspace.loadFailed")}
          </p>
          <div className="flex gap-2">
            <Button
              type="button"
              variant="outline"
              onClick={() => void notebook.refetch()}
            >
              {t("shell.retry")}
            </Button>
            <Button asChild variant="ghost">
              <Link to="/app">{t("workspace.backToNotebooks")}</Link>
            </Button>
          </div>
        </div>
      ) : (
        <>
          <main className="grid min-h-0 flex-1 gap-3 lg:grid-cols-[19rem_minmax(0,1fr)_19rem]">
            <div className={panelClass("sources")}>
              <SourcesPanel
                notebookId={id}
                highlightedSourceId={highlightedSourceId}
                onOpenSource={(source) =>
                  setViewer({ sourceId: source.id })
                }
              />
            </div>

            <div className={cn(panelClass("chat"), "p-2 sm:p-3")}>
              <ChatPanel
                notebookId={id}
                enabledSourceIds={enabledSourceIds}
                usable={usable}
                onShowSource={openCitation}
                onSaveToNote={saveToNote}
                pendingSelection={pendingSelection}
                onClearSelection={() => setPendingSelection(undefined)}
              />
            </div>

            <div
              className={cn(
                "min-h-0 flex-1 flex-col gap-3 lg:flex",
                tab === "notes" || tab === "outputs" ? "flex" : "hidden",
              )}
            >
              <section
                aria-label={t("workspace.notes")}
                className={cn(
                  "glass app-panel min-h-0 flex-1 flex-col p-3 lg:flex",
                  tab === "notes" ? "flex" : "hidden",
                )}
              >
                <NotesPanel notebookId={id} focusNoteId={focusNoteId} />
              </section>
              <section
                aria-label={t("workspace.outputs")}
                className={cn(
                  "glass app-panel min-h-0 flex-1 flex-col p-3 lg:flex",
                  tab === "outputs" ? "flex" : "hidden",
                )}
              >
                <h2 className="px-1 text-sm font-semibold uppercase tracking-wide text-muted-foreground">
                  {t("workspace.outputs")}
                </h2>
                <Placeholder
                  title={t("workspace.outputsPlaceholderTitle")}
                  body={t("workspace.outputsPlaceholderBody")}
                  icon={Sparkles}
                />
              </section>
            </div>
          </main>

          <nav
            aria-label={t("workspace.chat")}
            className="glass pill-nav mx-auto mt-3 flex w-full max-w-md shrink-0 items-stretch gap-1 p-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] lg:hidden"
          >
            {tabs.map(({ value, label, icon: Icon }) => (
              <button
                key={value}
                type="button"
                aria-pressed={tab === value}
                onClick={() => setTab(value)}
                className={cn(
                  "flex min-h-11 flex-1 flex-col items-center justify-center gap-0.5 rounded-full px-2 text-xs font-medium transition-colors",
                  tab === value
                    ? "bg-primary text-primary-foreground"
                    : "text-muted-foreground",
                )}
              >
                <Icon aria-hidden="true" className="size-5" />
                {label}
              </button>
            ))}
          </nav>
        </>
      )}

      {viewer && viewerSource ? (
        <SourceViewer
          source={viewerSource}
          citation={viewer.citation}
          onClose={() => setViewer(undefined)}
          onAsk={(selection) => {
            setPendingSelection(selection);
            setViewer(undefined);
            setTab("chat");
          }}
          onSaveToNote={async ({ content, title }) => {
            setViewer(undefined);
            await saveToNote({ content, title, citations: [] });
          }}
        />
      ) : null}
    </AppShell>
  );
}
