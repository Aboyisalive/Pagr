// SPDX-License-Identifier: AGPL-3.0-only
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import {
  ArrowLeft,
  Camera,
  Loader2,
  Mic,
  PanelLeftClose,
  PanelLeftOpen,
  PanelRightClose,
  PanelRightOpen,
  Plus,
} from "lucide-react";
import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { FloatingHeader } from "@/components/app/FloatingHeader";
import { Button } from "@/components/ui/button";
import { ChatPanel } from "@/features/workspace/ChatPanel";
import { HighlightsPanel } from "@/features/workspace/HighlightsPanel";
import { NotebookSettingsPanel } from "@/features/workspace/NotebookSettingsPanel";
import { OutputsPanel } from "@/features/workspace/OutputsPanel";
import {
  SourceViewer,
  type ViewerSelection,
} from "@/features/workspace/SourceViewer";
import { SourcesPanel } from "@/features/workspace/SourcesPanel";
import { AddSourceModal } from "@/features/workspace/AddSourceModal";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import type { Citation } from "@/lib/api/chat";
import { getNotebook, notebookQueryKey } from "@/lib/api/notebooks";
import {
  createNote,
  notesQueryKey,
  saveMessageAsNote,
  textToDoc,
} from "@/lib/api/notes";
import { DEFAULT_LIST_LIMIT, type User } from "@/lib/api/client";
import type { Highlight } from "@/lib/api/highlights";
import { listSources, sourcesQueryKey } from "@/lib/api/sources";
import { appConfigQueryKey, fetchAppConfig } from "@/lib/api/config";
import { SHOW_CAPTURE_SOON_BUTTONS } from "@/lib/featureFlags";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

// Notes pulls in Tiptap/ProseMirror, the heaviest panel dependency,
// and it only renders on the notes view — keep it out of the
// workspace chunk. Preload on intent (hover/focus of a notes
// affordance, or just before a save/create switches to notes) so
// opening notes usually has no wait.
const loadNotesPanel = () =>
  import("@/features/workspace/NotesPanel").then((m) => ({
    default: m.NotesPanel,
  }));
const NotesPanel = lazy(loadNotesPanel);

// Voice capture (Phase 1C) is flag-gated and lazy: flag-off users
// download none of the recorder/Whisper code.
const VoiceCaptureModal = lazy(() =>
  import("@/features/voice/VoiceCaptureModal").then((m) => ({
    default: m.VoiceCaptureModal,
  })),
);

// Camera capture (Phase 1B) is flag-gated and lazy like voice:
// flag-off users download none of the capture code.
const CaptureModal = lazy(() =>
  import("@/features/capture/CaptureModal").then((m) => ({
    default: m.CaptureModal,
  })),
);

function preloadNotesPanel() {
  // Fire-and-forget warm-up. A failed preload is swallowed here; the
  // real load through lazy/Suspense still surfaces any error when
  // the panel actually renders.
  void loadNotesPanel().catch(() => undefined);
}

type Tab = "sources" | "chat" | "notes" | "outputs";
type LeftView = "sources" | "settings";
type RightView = "studio" | "notes" | "highlights";

const PANELS_KEY = "pagr.workspace.panels";

function initialPanels(): { left: boolean; right: boolean } {
  try {
    const raw = localStorage.getItem(PANELS_KEY);
    if (raw) return { left: false, right: false, ...JSON.parse(raw) };
  } catch {
    // Fall through to both open.
  }
  return { left: false, right: false };
}

export function WorkspacePage({ user }: { user: User }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const [searchParams] = useSearchParams();
  const initialTab: Tab =
    searchParams.get("tab") === "notes"
      ? "notes"
      : searchParams.get("tab") === "sources" ||
          searchParams.get("tab") === "settings"
        ? "sources"
        : "chat";
  const [tab, setTab] = useState<Tab>(initialTab);
  // Notebook Settings lives in the left (sources) sidebar, not with
  // Studio/Notes/Highlights on the right.
  const [leftView, setLeftView] = useState<LeftView>(
    searchParams.get("tab") === "settings" ? "settings" : "sources",
  );
  const [rightView, setRightView] = useState<RightView>(
    initialTab === "notes" ? "notes" : "studio",
  );
  const [addSourceOpen, setAddSourceOpen] = useState(false);
  const [voiceOpen, setVoiceOpen] = useState(false);
  const [captureOpen, setCaptureOpen] = useState(false);
  const [soonMessage, setSoonMessage] = useState<string | undefined>();
  const [collapsed, setCollapsed] = useState(initialPanels);

  useEffect(() => {
    try {
      localStorage.setItem(PANELS_KEY, JSON.stringify(collapsed));
    } catch {
      // Preference just won't persist.
    }
  }, [collapsed]);
  const [highlightedSourceId, setHighlightedSourceId] = useState<
    string | undefined
  >();
  const [focusNoteId, setFocusNoteId] = useState<string | undefined>(
    searchParams.get("note") ?? undefined,
  );
  const [viewer, setViewer] = useState<
    | {
        sourceId: string;
        citation?: Citation;
        focusHighlight?: { id: string; anchor: Highlight["anchor"] };
      }
    | undefined
  >();
  const [pendingSelection, setPendingSelection] = useState<
    ViewerSelection | undefined
  >();
  const queryClient = useQueryClient();
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);
  const notebookChoice = useUiStore((s) => s.notebookModels[id]);

  const notebook = useQuery({
    queryKey: notebookQueryKey(id),
    queryFn: () => getNotebook(id),
    enabled: Boolean(id),
  });
  // Same infinite query the sources panel reads: loaded pages are
  // the sources chat/generation and the viewer can see (Phase 12).
  const sourcesQuery = useInfiniteQuery({
    queryKey: sourcesQueryKey(id),
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      listSources(id, { limit: DEFAULT_LIST_LIMIT, offset: pageParam }),
    getNextPageParam: (lastPage, allPages) =>
      lastPage.length === DEFAULT_LIST_LIMIT
        ? allPages.reduce((total, page) => total + page.length, 0)
        : undefined,
    enabled: Boolean(id),
  });
  const sourcesList = useMemo(
    () => sourcesQuery.data?.pages.flatMap((page) => page) ?? [],
    [sourcesQuery.data],
  );
  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const appConfig = useQuery({
    queryKey: appConfigQueryKey,
    queryFn: fetchAppConfig,
  });
  const voiceEnabled = appConfig.data?.voice_capture === true;
  const cameraEnabled = appConfig.data?.camera_capture === true;

  // Offline voice queue: flush on mount and on reconnect (Phase 1C).
  // Dynamic import keeps the queue code in the lazy voice chunk.
  useEffect(() => {
    if (!voiceEnabled || !id) return;
    let cancelled = false;
    const flush = () => {
      void import("@/features/voice/queue")
        .then(async (queue) => {
          const result = await queue.flushQueue(
            queue.indexedDbQueueStore,
            undefined,
            id,
          );
          if (!cancelled && result.uploaded > 0) {
            await queryClient.invalidateQueries({
              queryKey: notesQueryKey(id),
            });
            await queryClient.invalidateQueries({
              queryKey: sourcesQueryKey(id),
            });
          }
        })
        .catch(() => undefined);
    };
    flush();
    window.addEventListener("online", flush);
    return () => {
      cancelled = true;
      window.removeEventListener("online", flush);
    };
  }, [voiceEnabled, id, queryClient]);

  // Offline capture queue: flush on mount and on reconnect (1B).
  useEffect(() => {
    if (!cameraEnabled || !id) return;
    let cancelled = false;
    const flush = () => {
      void import("@/features/capture/queue")
        .then(async (queue) => {
          const result = await queue.flushQueue(
            queue.indexedDbQueueStore,
            undefined,
            id,
          );
          if (!cancelled && result.uploaded > 0) {
            await queryClient.invalidateQueries({
              queryKey: notesQueryKey(id),
            });
            await queryClient.invalidateQueries({
              queryKey: sourcesQueryKey(id),
            });
          }
        })
        .catch(() => undefined);
    };
    flush();
    window.addEventListener("online", flush);
    return () => {
      cancelled = true;
      window.removeEventListener("online", flush);
    };
  }, [cameraEnabled, id, queryClient]);

  const usable = usableConnection(connections.data, {
    connectionId: notebookChoice?.connectionId ?? selectedConnectionId,
    model: notebookChoice?.model ?? selectedModel,
  });
  const enabledSourceIds = useMemo(
    () =>
      sourcesList
        .filter((s) => s.enabled && s.status === "ready")
        .map((s) => s.id),
    [sourcesList],
  );

  function openCitation(citation: Citation) {
    setHighlightedSourceId(citation.source_id);
    setViewer({ sourceId: citation.source_id, citation });
  }

  const viewerSource = viewer
    ? sourcesList.find((source) => source.id === viewer.sourceId)
    : undefined;

  // Citation footnote links in saved notes land here with
  // ?tab=sources&source=<id>: open that source once it loads.
  const sourceParam = searchParams.get("source");
  const [openedSourceParam, setOpenedSourceParam] = useState<string>();
  useEffect(() => {
    if (
      sourceParam &&
      sourceParam !== openedSourceParam &&
      sourcesList.some((source) => source.id === sourceParam)
    ) {
      setOpenedSourceParam(sourceParam);
      setHighlightedSourceId(sourceParam);
      setViewer({ sourceId: sourceParam });
      setTab("sources");
    }
  }, [sourceParam, openedSourceParam, sourcesList]);

  async function saveToNote(input: {
    content: string;
    citations: Citation[];
    messageId?: string;
    title?: string;
  }) {
    preloadNotesPanel();
    const citationLines = input.citations.map(
      (c) =>
        `[${c.n}] ${c.source_title}${c.page ? ` · ${t("workspace.page", { page: c.page })}` : ""} — ${c.quote}`,
    );
    const body =
      citationLines.length > 0
        ? `${input.content}\n\n${t("workspace.citationsHeading")}\n${citationLines.join("\n")}`
        : input.content;
    // Chat answers go through the Phase 8 endpoint: the server
    // formats the answer and adds citation footnote links (web
    // citations included). Selections/outputs have no message, so
    // they still create a note directly.
    const note = input.messageId
      ? await saveMessageAsNote(
          input.messageId,
          input.title ?? t("workspace.savedAnswerTitle"),
        )
      : await createNote(id, {
          title: input.title ?? t("workspace.savedAnswerTitle"),
          content: textToDoc(body),
          plain_text: body,
        });
    await queryClient.invalidateQueries({ queryKey: notesQueryKey(id) });
    setFocusNoteId(note.id);
    setRightView("notes");
    setTab("notes");
  }

  const panelClass = (value: Tab) =>
    cn(
      "glass app-panel min-h-0 min-w-0 flex-1 flex-col p-3 lg:flex",
      tab === value ? "flex" : "hidden",
    );

  const gridClass = cn(
    "mt-1 grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)] gap-3",
    collapsed.left && collapsed.right
      ? "lg:grid-cols-[3.25rem_minmax(0,1fr)_3.25rem]"
      : collapsed.left
        ? "lg:grid-cols-[3.25rem_minmax(0,1fr)_21rem]"
        : collapsed.right
          ? "lg:grid-cols-[19rem_minmax(0,1fr)_3.25rem]"
          : "lg:grid-cols-[19rem_minmax(0,1fr)_21rem]",
  );

  function selectTab(value: Tab) {
    if (value === "notes") preloadNotesPanel();
    setTab(value);
    if (value === "notes") setRightView("notes");
    if (value === "outputs") setRightView("studio");
  }

  return (
    <AppShell wide fill hideHeader>
      {/* Same clean floating header as notebooks home / Connect:
          logo left, settings + account right, no bar. The notebook
          title is the middle control — its own full-width row under
          the logo on phones, inline between logo and account on
          wider screens. Desktop needs no Sources/Chat/Studio tabs:
          the three panels sit side by side below. */}
      <FloatingHeader user={user}>
        <div className="order-3 flex min-w-0 basis-full items-center gap-1 sm:order-2 sm:ml-2 sm:flex-1 sm:basis-auto">
          <span
            aria-hidden="true"
            className="mr-1 hidden h-6 w-px shrink-0 bg-border sm:block"
          />
          <Link
            to="/app"
            aria-label={t("workspace.backToNotebooks")}
            title={t("workspace.backToNotebooks")}
            className="flex size-11 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <ArrowLeft aria-hidden="true" className="size-5" />
          </Link>
          <h1
            title={notebook.data?.title}
            className="min-w-0 flex-1 truncate text-base font-semibold tracking-tight sm:text-lg"
          >
            {notebook.data?.title ?? t("shell.loading")}
          </h1>
          {cameraEnabled ? (
            <Button
              type="button"
              variant="outline"
              className="hidden shrink-0 rounded-full lg:inline-flex"
              onClick={() => setCaptureOpen(true)}
            >
              <Camera aria-hidden="true" />
              {t("capture.open")}
            </Button>
          ) : null}
          {voiceEnabled ? (
            <Button
              type="button"
              variant="outline"
              className="hidden shrink-0 rounded-full lg:inline-flex"
              onClick={() => setVoiceOpen(true)}
            >
              <Mic aria-hidden="true" />
              {t("voice.open")}
            </Button>
          ) : null}
        </div>
      </FloatingHeader>

      <div
        role="tablist"
        aria-label={t("workspace.viewsLabel")}
        className="mb-3 flex rounded-full bg-secondary/70 p-1 lg:hidden"
      >
        {(
          [
            ["sources", t("workspace.sources")],
            ["chat", t("workspace.chat")],
            ["outputs", t("workspace.studio")],
          ] as [Tab, string][]
        ).map(([value, label]) => {
          const active =
            tab === value || (value === "outputs" && tab === "notes");
          return (
            <button
              key={value}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => selectTab(value)}
              className={cn(
                "min-h-11 flex-1 rounded-full text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                active
                  ? "bg-background font-semibold text-foreground shadow-sm"
                  : "font-medium text-muted-foreground hover:text-foreground",
              )}
            >
              {label}
            </button>
          );
        })}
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
          <main className={gridClass}>
            <div className={panelClass("sources")}>
              {collapsed.left ? (
                <button
                  type="button"
                  aria-label={t("workspace.expandSources")}
                  title={t("workspace.expandSources")}
                  onClick={() => setCollapsed((c) => ({ ...c, left: false }))}
                  className="hidden size-11 items-center justify-center self-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring lg:flex"
                >
                  <PanelLeftOpen aria-hidden="true" className="size-5" />
                </button>
              ) : null}
              <div
                className={cn(
                  "flex min-h-0 flex-1 flex-col",
                  collapsed.left && "lg:hidden",
                )}
              >
                <div className="flex items-center gap-1 pb-2">
                  <div
                    role="tablist"
                    aria-label={
                      t("workspace.sources") +
                      " / " +
                      t("workspace.notebookSettings")
                    }
                    className="glass flex min-w-0 flex-wrap rounded-3xl p-1"
                  >
                    {(
                      [
                        ["sources", t("workspace.sources")],
                        ["settings", t("workspace.notebookSettings")],
                      ] as [LeftView, string][]
                    ).map(([value, label]) => (
                      <button
                        key={value}
                        type="button"
                        role="tab"
                        aria-selected={leftView === value}
                        onClick={() => setLeftView(value)}
                        className={cn(
                          "min-h-10 rounded-full px-3 text-[13px] font-semibold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                          leftView === value
                            ? "bg-primary text-primary-foreground"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                  <button
                    type="button"
                    aria-label={t("workspace.collapseSources")}
                    title={t("workspace.collapseSources")}
                    onClick={() => setCollapsed((c) => ({ ...c, left: true }))}
                    className="ml-auto hidden size-9 items-center justify-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring lg:flex"
                  >
                    <PanelLeftClose aria-hidden="true" className="size-4" />
                  </button>
                </div>
                {leftView === "settings" && notebook.data ? (
                  <NotebookSettingsPanel notebook={notebook.data} />
                ) : (
                  <SourcesPanel
                    notebookId={id}
                    usable={usable}
                    highlightedSourceId={highlightedSourceId}
                    onOpenSource={(source) =>
                      setViewer({ sourceId: source.id })
                    }
                  />
                )}
              </div>
            </div>

            <div className={cn(panelClass("chat"), "p-2 sm:p-3")}>
              <ChatPanel
                notebookId={id}
                enabledSourceIds={enabledSourceIds}
                usable={usable}
                language={notebook.data?.output_language}
                voiceCapture={voiceEnabled}
                onShowSource={openCitation}
                onSaveToNote={saveToNote}
                pendingSelection={pendingSelection}
                onClearSelection={() => setPendingSelection(undefined)}
              />
            </div>

            <div
              className={cn(
                "glass app-panel min-h-0 min-w-0 flex-1 flex-col p-3 lg:flex",
                tab === "notes" || tab === "outputs" ? "flex" : "hidden",
              )}
            >
              {collapsed.right ? (
                <button
                  type="button"
                  aria-label={t("workspace.expandStudio")}
                  title={t("workspace.expandStudio")}
                  onClick={() => setCollapsed((c) => ({ ...c, right: false }))}
                  className="hidden size-11 items-center justify-center self-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring lg:flex"
                >
                  <PanelRightOpen aria-hidden="true" className="size-5" />
                </button>
              ) : null}
              <div
                className={cn(
                  "flex min-h-0 flex-1 flex-col",
                  collapsed.right && "lg:hidden",
                )}
              >
                <div className="flex items-center gap-1 pb-2">
                  <div
                    role="tablist"
                    aria-label={t("workspace.studio")}
                    className="glass flex min-w-0 flex-wrap rounded-3xl p-1"
                  >
                    {(
                      [
                        ["studio", t("workspace.studio")],
                        ["notes", t("workspace.notes")],
                        ["highlights", t("workspace.highlightsTab")],
                      ] as [RightView, string][]
                    ).map(([value, label]) => (
                      <button
                        key={value}
                        type="button"
                        role="tab"
                        aria-selected={rightView === value}
                        onMouseEnter={() => {
                          if (value === "notes") preloadNotesPanel();
                        }}
                        onFocus={() => {
                          if (value === "notes") preloadNotesPanel();
                        }}
                        onClick={() => {
                          setRightView(value);
                          setTab(value === "notes" ? "notes" : "outputs");
                        }}
                        className={cn(
                          "min-h-10 rounded-full px-2.5 text-[13px] font-semibold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                          rightView === value
                            ? "bg-primary text-primary-foreground"
                            : "text-muted-foreground hover:text-foreground",
                        )}
                      >
                        {label}
                      </button>
                    ))}
                  </div>
                  <button
                    type="button"
                    aria-label={t("workspace.collapseStudio")}
                    title={t("workspace.collapseStudio")}
                    onClick={() => setCollapsed((c) => ({ ...c, right: true }))}
                    className="ml-auto hidden size-9 items-center justify-center rounded-full text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring lg:flex"
                  >
                    <PanelRightClose aria-hidden="true" className="size-4" />
                  </button>
                </div>
                {rightView === "notes" ? (
                  <Suspense
                    fallback={
                      <p
                        aria-busy="true"
                        className="flex min-h-0 flex-1 items-center justify-center gap-2 px-2 py-6 text-sm text-muted-foreground"
                      >
                        <Loader2
                          aria-hidden="true"
                          className="size-4 animate-spin"
                        />
                        {t("shell.loading")}
                      </p>
                    }
                  >
                    <NotesPanel notebookId={id} focusNoteId={focusNoteId} />
                  </Suspense>
                ) : rightView === "highlights" ? (
                  <HighlightsPanel
                    notebookId={id}
                    onOpenHighlight={(highlight) => {
                      setHighlightedSourceId(highlight.source_id);
                      setViewer({
                        sourceId: highlight.source_id,
                        focusHighlight: {
                          id: highlight.id,
                          anchor: highlight.anchor,
                        },
                      });
                    }}
                  />
                ) : (
                  <OutputsPanel
                    notebookId={id}
                    enabledSourceIds={enabledSourceIds}
                    usable={usable}
                    language={notebook.data?.output_language}
                    onOpenCitation={openCitation}
                    onSaveToNote={saveToNote}
                  />
                )}
              </div>
            </div>
          </main>

          {soonMessage ? (
            <p
              role="status"
              className="glass-strong app-panel mt-3 px-4 py-3 text-sm font-medium lg:hidden"
            >
              {soonMessage}
            </p>
          ) : null}
          <nav
            aria-label={t("workspace.addSources")}
            className="mt-3 flex min-w-0 shrink-0 items-center gap-1 pt-2 pb-[max(0.25rem,env(safe-area-inset-bottom))] lg:hidden"
          >
            {SHOW_CAPTURE_SOON_BUTTONS
              ? (
                  [
                    [Camera, t("notebooks.camera"), t("notebooks.cameraSoon")],
                    [Mic, t("notebooks.microphone"), t("notebooks.micSoon")],
                  ] as const
                ).map(([Icon, label, message]) => (
                  <button
                    key={label}
                    type="button"
                    aria-label={`${label} — ${t("notebooks.comingSoon")}`}
                    onClick={() =>
                      setSoonMessage(
                        soonMessage === message ? undefined : message,
                      )
                    }
                    className="relative flex size-11 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring min-[360px]:size-12"
                  >
                    <Icon aria-hidden="true" className="size-5" />
                    <span className="absolute -top-1.5 left-1/2 -translate-x-1/2 whitespace-nowrap rounded-full bg-primary px-1.5 py-px text-[9px] font-bold uppercase text-primary-foreground">
                      {t("notebooks.comingSoon")}
                    </span>
                  </button>
                ))
              : null}
            {cameraEnabled ? (
              <button
                type="button"
                aria-label={t("capture.open")}
                onClick={() => setCaptureOpen(true)}
                className="flex size-12 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <Camera aria-hidden="true" className="size-5" />
              </button>
            ) : null}
            {voiceEnabled ? (
              <button
                type="button"
                aria-label={t("voice.open")}
                onClick={() => setVoiceOpen(true)}
                className="flex size-11 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring min-[360px]:size-12"
              >
                <Mic aria-hidden="true" className="size-5" />
              </button>
            ) : null}
            <Button
              type="button"
              className="min-h-12 min-w-0 flex-1 whitespace-nowrap rounded-full px-2 text-sm min-[360px]:px-4"
              onClick={() => setAddSourceOpen(true)}
            >
              <Plus
                aria-hidden="true"
                className="hidden shrink-0 min-[360px]:block"
              />
              {t("workspace.addSources")}
            </Button>
          </nav>
        </>
      )}

      {captureOpen ? (
        <Suspense fallback={null}>
          <CaptureModal notebookId={id} onClose={() => setCaptureOpen(false)} />
        </Suspense>
      ) : null}

      {voiceOpen ? (
        <Suspense fallback={null}>
          <VoiceCaptureModal
            notebookId={id}
            language={notebook.data?.output_language}
            onClose={() => setVoiceOpen(false)}
          />
        </Suspense>
      ) : null}

      {addSourceOpen ? (
        <AddSourceModal
          notebookId={id}
          sourceCount={sourcesList.length}
          onClose={() => setAddSourceOpen(false)}
        />
      ) : null}

      {viewer && viewerSource ? (
        <SourceViewer
          source={viewerSource}
          citation={viewer.citation}
          focusHighlight={viewer.focusHighlight}
          onClose={() => setViewer(undefined)}
          onAsk={(selection) => {
            setPendingSelection(selection);
            setViewer(undefined);
            setTab("chat");
          }}
          onSaveToNote={async ({ content, title }) => {
            // Keep the viewer open: the note lands in the notes view
            // behind it (saveToNote updates tab/right view + cache),
            // and the viewer itself shows the saved notice.
            await saveToNote({ content, title, citations: [] });
          }}
        />
      ) : null}
    </AppShell>
  );
}
