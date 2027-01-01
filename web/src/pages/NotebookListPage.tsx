// SPDX-License-Identifier: AGPL-3.0-only
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  AlertCircle,
  Camera,
  Download,
  FolderOpen,
  LayoutGrid,
  List,
  Loader2,
  Mic,
  MoreVertical,
  NotebookPen,
  Pencil,
  Plus,
  Search,
  Trash2,
} from "lucide-react";
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { InstallPrompt } from "@/components/InstallPrompt";
import { RecoveryCodesBanner } from "@/features/account/RecoveryCodesBanner";
import { FloatingHeader } from "@/components/app/FloatingHeader";
import { Button } from "@/components/ui/button";
import { DropdownSelect } from "@/components/ui/dropdown-select";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DEFAULT_LIST_LIMIT, type User } from "@/lib/api/client";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import { launchDismissed, useUiStore } from "@/store/ui";
import { createNote } from "@/lib/api/notes";
import {
  createNotebook,
  deleteNotebook,
  listNotebooks,
  notebooksQueryKey,
  renameNotebook,
  type Notebook,
} from "@/lib/api/notebooks";
import {
  SHOW_CAPTURE_SOON_BUTTONS,
  SHOW_NOTEBOOK_STUB_TABS,
} from "@/lib/featureFlags";
import { useModalDialog } from "@/lib/useModalDialog";
import { cn } from "@/lib/utils";

type HomeTab = "all" | "mine" | "shared" | "collections" | "downloaded";
type ViewMode = "grid" | "list";
type SortMode = "recent" | "title";

const VIEW_KEY = "pagr.notebooks.view";

/** Home list page size (Phase 12 pagination): one API page per load. */
const NOTEBOOKS_PAGE_SIZE = DEFAULT_LIST_LIMIT;

function initialView(): ViewMode {
  try {
    return localStorage.getItem(VIEW_KEY) === "list" ? "list" : "grid";
  } catch {
    return "grid";
  }
}

function formatDate(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime())
    ? iso
    : d.toLocaleDateString(undefined, {
        day: "numeric",
        month: "short",
        year: "numeric",
      });
}

export function NotebookListPage({ user }: { user: User }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const ids = useId();

  const notebooks = useInfiniteQuery({
    queryKey: notebooksQueryKey,
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      listNotebooks({ limit: NOTEBOOKS_PAGE_SIZE, offset: pageParam }),
    getNextPageParam: (lastPage, allPages) =>
      lastPage.length === NOTEBOOKS_PAGE_SIZE
        ? allPages.reduce((total, page) => total + page.length, 0)
        : undefined,
  });
  const allNotebooks = useMemo(
    () => notebooks.data?.pages.flatMap((page) => page) ?? [],
    [notebooks.data],
  );
  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);
  const hasModel = Boolean(
    usableConnection(connections.data, {
      connectionId: selectedConnectionId,
      model: selectedModel,
    }),
  );
  const onDeviceDownloaded = useUiStore((s) => s.onDeviceDownloaded);
  const localEndpoint = useUiStore((s) => s.localEndpoint);
  const hasWorkingPath =
    hasModel || onDeviceDownloaded || Boolean(localEndpoint);

  // Launch choice (F8): first launch, and whenever there is no
  // working AI connection — unless dismissed for this session.
  useEffect(() => {
    if (connections.isSuccess && !hasWorkingPath && !launchDismissed()) {
      navigate("/app/start", { replace: true });
    }
  }, [connections.isSuccess, hasWorkingPath, navigate]);

  const [tab, setTab] = useState<HomeTab>("all");
  const [soonMessage, setSoonMessage] = useState<string | undefined>();
  const [search, setSearch] = useState("");
  const [sort, setSort] = useState<SortMode>("recent");
  const [view, setView] = useState<ViewMode>(initialView);
  const [menuId, setMenuId] = useState<string | undefined>();

  const [creating, setCreating] = useState(false);
  const [newTitle, setNewTitle] = useState("");
  const [createError, setCreateError] = useState<string | undefined>();
  const newTitleRef = useRef<HTMLInputElement>(null);

  const [renamingId, setRenamingId] = useState<string | undefined>();
  const [renameTitle, setRenameTitle] = useState("");
  const [deleting, setDeleting] = useState<Notebook | undefined>();
  const [actionError, setActionError] = useState<string | undefined>();
  // The kebab that opened the delete dialog (its menu item unmounts
  // with the menu, so it cannot be captured from focus), and the page
  // heading focus falls back to once that card has been deleted.
  const deletingTriggerRef = useRef<HTMLButtonElement | null>(null);
  const notebooksHeadingRef = useRef<HTMLHeadingElement>(null);
  const deleteCancelRef = useRef<HTMLButtonElement>(null);

  // Close the kebab menu on outside click / Escape.
  useEffect(() => {
    if (!menuId) return;
    const onPointer = (e: PointerEvent) => {
      if (!(e.target as HTMLElement).closest("[data-notebook-menu]")) {
        setMenuId(undefined);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMenuId(undefined);
    };
    document.addEventListener("pointerdown", onPointer);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onPointer);
      document.removeEventListener("keydown", onKey);
    };
  }, [menuId]);

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: notebooksQueryKey });

  const createMutation = useMutation({
    mutationFn: (title: string) => createNotebook(title),
    onSuccess: async (notebook) => {
      await invalidate();
      navigate(`/app/notebooks/${notebook.id}`);
    },
    onError: () => setCreateError(t("notebooks.createFailed")),
  });

  // Quick note (mobile bottom bar): a real notebook with a real
  // note inside, opened straight into the note editor.
  const quickNoteMutation = useMutation({
    mutationFn: async () => {
      const notebook = await createNotebook(t("notebooks.untitledNotebook"));
      const note = await createNote(notebook.id);
      return { notebook, note };
    },
    onSuccess: async ({ notebook, note }) => {
      await invalidate();
      navigate(`/app/notebooks/${notebook.id}?tab=notes&note=${note.id}`);
    },
    onError: () => setActionError(t("notebooks.quickNoteFailed")),
  });

  const renameMutation = useMutation({
    mutationFn: ({ id, title }: { id: string; title: string }) =>
      renameNotebook(id, title),
    onSuccess: async () => {
      setRenamingId(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("notebooks.renameFailed")),
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteNotebook(id),
    onSuccess: async () => {
      // Refetch before closing: the deleted card (and its kebab) is
      // gone by the time the dialog returns focus, so the hook lands
      // on the heading fallback instead of a trigger that is about
      // to unmount and drop focus to <body>.
      await invalidate();
      setDeleting(undefined);
    },
    onError: () => setActionError(t("notebooks.deleteFailed")),
  });

  const { dialogRef: deleteDialogRef } = useModalDialog({
    open: Boolean(deleting),
    onEscape: () => {
      if (!deleteMutation.isPending) setDeleting(undefined);
    },
    initialFocusRef: deleteCancelRef,
    returnFocusTo: () => deletingTriggerRef.current,
    fallbackFocusRef: notebooksHeadingRef,
  });

  function onCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const title = newTitle.trim();
    if (!title) {
      setCreateError(t("notebooks.nameRequired"));
      newTitleRef.current?.focus();
      return;
    }
    setCreateError(undefined);
    createMutation.mutate(title);
  }

  function changeView(next: ViewMode) {
    setView(next);
    try {
      localStorage.setItem(VIEW_KEY, next);
    } catch {
      // Preference just won't persist.
    }
  }

  const visible = useMemo(() => {
    const query = search.trim().toLowerCase();
    const filtered = allNotebooks.filter(
      (n) =>
        (!query || n.title.toLowerCase().includes(query)) &&
        (tab === "all" ||
          (tab === "mine" && n.role === "owner") ||
          (tab === "shared" && n.role !== "owner")),
    );
    return [...filtered].sort((a, b) =>
      sort === "title"
        ? a.title.localeCompare(b.title)
        : b.updated_at.localeCompare(a.updated_at),
    );
  }, [allNotebooks, search, sort, tab]);

  const displayName = user.display_name || user.email;
  const tabs = [
    ["all", t("notebooks.filterAll")],
    ["mine", t("notebooks.filterMine")],
    ...(SHOW_NOTEBOOK_STUB_TABS
      ? ([
          ["shared", t("notebooks.filterShared")],
          ["collections", t("notebooks.tabCollections")],
          ["downloaded", t("notebooks.filterDownloaded")],
        ] as [HomeTab, string][])
      : []),
  ] as [HomeTab, string][];

  const roleLabel = (notebook: Notebook) =>
    notebook.role === "owner"
      ? t("notebooks.roleOwner")
      : notebook.role === "member"
        ? t("notebooks.roleMember")
        : t("notebooks.roleRecipient");

  function notebookCard(notebook: Notebook) {
    if (renamingId === notebook.id) {
      return (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const title = renameTitle.trim();
            if (title) renameMutation.mutate({ id: notebook.id, title });
          }}
          className="glass app-panel space-y-3 p-4"
        >
          <Label htmlFor={`${ids}-rename-${notebook.id}`}>
            {t("notebooks.nameLabel")}
          </Label>
          <Input
            id={`${ids}-rename-${notebook.id}`}
            value={renameTitle}
            onChange={(e) => setRenameTitle(e.target.value)}
            maxLength={200}
            autoFocus
          />
          <div className="flex gap-2">
            <Button
              type="submit"
              disabled={renameMutation.isPending}
              aria-busy={renameMutation.isPending}
            >
              {renameMutation.isPending
                ? t("notebooks.saving")
                : t("notebooks.save")}
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => setRenamingId(undefined)}
            >
              {t("notebooks.cancel")}
            </Button>
          </div>
        </form>
      );
    }

    const menu =
      notebook.role === "owner" ? (
        <div
          className={cn(
            "relative shrink-0",
            view === "grid" && "-mr-2 -mt-1.5",
          )}
          data-notebook-menu
        >
          <button
            type="button"
            aria-haspopup="menu"
            aria-expanded={menuId === notebook.id}
            aria-label={t("notebooks.actionsLabel", {
              title: notebook.title,
            })}
            onClick={() =>
              setMenuId(menuId === notebook.id ? undefined : notebook.id)
            }
            className="flex size-11 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <MoreVertical aria-hidden="true" className="size-5" />
          </button>
          {menuId === notebook.id ? (
            <div
              role="menu"
              aria-label={t("notebooks.actionsLabel", {
                title: notebook.title,
              })}
              className="glass-strong app-panel absolute right-0 top-12 z-20 w-44 p-1.5"
            >
              <button
                type="button"
                role="menuitem"
                aria-label={t("notebooks.renameLabel", {
                  title: notebook.title,
                })}
                onClick={() => {
                  setMenuId(undefined);
                  setActionError(undefined);
                  setRenameTitle(notebook.title);
                  setRenamingId(notebook.id);
                }}
                className="flex min-h-11 w-full items-center gap-2 rounded-xl px-3 text-left text-sm font-medium hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <Pencil aria-hidden="true" className="size-4" />
                {t("notebooks.rename")}
              </button>
              <button
                type="button"
                role="menuitem"
                aria-label={t("notebooks.deleteLabel", {
                  title: notebook.title,
                })}
                onClick={(event) => {
                  deletingTriggerRef.current =
                    event.currentTarget
                      .closest("[data-notebook-menu]")
                      ?.querySelector<HTMLButtonElement>(
                        "button[aria-haspopup='menu']",
                      ) ?? null;
                  setMenuId(undefined);
                  setActionError(undefined);
                  setDeleting(notebook);
                }}
                className="flex min-h-11 w-full items-center gap-2 rounded-xl px-3 text-left text-sm font-medium text-destructive-text hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <Trash2 aria-hidden="true" className="size-4" />
                {t("notebooks.delete")}
              </button>
            </div>
          ) : null}
        </div>
      ) : null;

    // Grid cards are compact columns (two across even on phones);
    // list cards are full-width rows. Before this, grid collapsed to
    // one column of the same row card below sm, so the list/grid
    // toggle visibly did nothing on mobile.
    if (view === "grid") {
      return (
        <div className="glass app-panel group relative flex h-full flex-col gap-2 p-3.5 transition-colors hover:bg-muted/60 sm:p-4">
          <div className="flex items-start justify-between gap-2">
            <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary text-primary-foreground">
              <NotebookPen aria-hidden="true" className="size-5" />
            </span>
            {menu}
          </div>
          <Link
            to={`/app/notebooks/${notebook.id}`}
            aria-label={t("notebooks.open", { title: notebook.title })}
            className="flex min-w-0 flex-1 flex-col rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <span className="line-clamp-2 min-h-10 text-[15px] font-semibold leading-snug">
              {notebook.title}
            </span>
            <span className="mt-auto block pt-2 text-xs text-muted-foreground sm:text-[13px]">
              {t("notebooks.updated", {
                date: formatDate(notebook.updated_at),
              })}
              {" · "}
              {roleLabel(notebook)}
            </span>
          </Link>
        </div>
      );
    }

    return (
      <div className="glass app-panel group relative flex h-full items-start gap-3 p-4 transition-colors hover:bg-muted/60">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary text-primary-foreground">
          <NotebookPen aria-hidden="true" className="size-5" />
        </span>
        <Link
          to={`/app/notebooks/${notebook.id}`}
          aria-label={t("notebooks.open", { title: notebook.title })}
          className="min-w-0 flex-1 rounded-lg focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="block truncate text-[15px] font-semibold leading-snug">
            {notebook.title}
          </span>
          <span className="mt-1 block text-[13px] text-muted-foreground">
            {t("notebooks.updated", {
              date: formatDate(notebook.updated_at),
            })}
            {" · "}
            {roleLabel(notebook)}
          </span>
        </Link>
        {menu}
      </div>
    );
  }

  return (
    <AppShell wide hideHeader>
      <FloatingHeader user={user}>
        <div
          role="tablist"
          aria-label={t("notebooks.title")}
          className="chat-scroll order-4 flex min-w-0 flex-1 gap-1 overflow-x-auto pb-0.5 xl:order-2 xl:ml-3 xl:flex-none"
        >
          {tabs.map(([value, label]) => (
            <button
              key={value}
              type="button"
              role="tab"
              aria-selected={tab === value}
              onClick={() => setTab(value)}
              className={cn(
                "min-h-10 shrink-0 rounded-full px-3.5 text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === value
                  ? "bg-secondary font-semibold text-foreground"
                  : "font-medium text-muted-foreground hover:text-foreground",
              )}
            >
              {label}
            </button>
          ))}
        </div>

        <div className="relative order-3 basis-full sm:ml-auto sm:basis-60 xl:order-4 xl:basis-72">
          <Search
            aria-hidden="true"
            className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <label className="sr-only" htmlFor={`${ids}-search`}>
            {t("notebooks.search")}
          </label>
          <Input
            id={`${ids}-search`}
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t("notebooks.searchPlaceholder")}
            className="rounded-full border-transparent bg-secondary/70 pl-10 shadow-none"
          />
        </div>

        <div
          role="group"
          aria-label={t("notebooks.viewLabel")}
          className="order-5 flex shrink-0 rounded-full bg-secondary/70 p-1"
        >
          <button
            type="button"
            aria-pressed={view === "grid"}
            aria-label={t("notebooks.viewGrid")}
            title={t("notebooks.viewGrid")}
            onClick={() => changeView("grid")}
            className={cn(
              "flex size-10 items-center justify-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              view === "grid"
                ? "bg-background text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <LayoutGrid aria-hidden="true" className="size-4" />
          </button>
          <button
            type="button"
            aria-pressed={view === "list"}
            aria-label={t("notebooks.viewList")}
            title={t("notebooks.viewList")}
            onClick={() => changeView("list")}
            className={cn(
              "flex size-10 items-center justify-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              view === "list"
                ? "bg-background text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <List aria-hidden="true" className="size-4" />
          </button>
        </div>
      </FloatingHeader>

      <main className="rise-in mx-auto w-full max-w-6xl flex-1 pb-28 pt-5 sm:pb-0 sm:pt-8">
        <RecoveryCodesBanner />
        {/* In-flow on /app only: never on landing/sign-in. */}
        <InstallPrompt />
        <p className="text-sm text-muted-foreground">
          {t("home.welcome", { name: displayName })}
        </p>
        <div className="mt-1 flex flex-wrap items-end justify-between gap-3">
          <h1
            ref={notebooksHeadingRef}
            tabIndex={-1}
            className="rounded-lg text-3xl font-bold tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-ring sm:text-4xl"
          >
            {t("notebooks.title")}{" "}
            <span className="serif-accent">{t("notebooks.titleAccent")}</span>
          </h1>
          {!creating ? (
            <Button
              type="button"
              className="rounded-full"
              onClick={() => {
                setTab("all");
                setCreating(true);
                requestAnimationFrame(() => newTitleRef.current?.focus());
              }}
            >
              <Plus aria-hidden="true" />
              {t("notebooks.newNotebook")}
            </Button>
          ) : null}
        </div>
        <p className="mt-2 text-sm text-muted-foreground">
          {t("notebooks.subtitle")}
        </p>

        {connections.isSuccess && !hasWorkingPath ? (
          <div className="glass app-panel mt-5 flex flex-wrap items-center gap-3 p-5">
            <div className="min-w-0 flex-1">
              <h2 className="font-semibold">{t("connect.bannerTitle")}</h2>
              <p className="mt-0.5 text-sm text-muted-foreground">
                {t("connect.bannerBody")}
              </p>
            </div>
            <Button asChild>
              <Link to="/app/start">{t("connect.bannerAction")}</Link>
            </Button>
          </div>
        ) : null}

        {SHOW_NOTEBOOK_STUB_TABS &&
        (tab === "collections" || tab === "downloaded") ? (
          <div className="glass app-panel mt-6 p-8 text-center">
            {tab === "downloaded" ? (
              <Download
                aria-hidden="true"
                className="mx-auto size-8 text-muted-foreground"
              />
            ) : (
              <FolderOpen
                aria-hidden="true"
                className="mx-auto size-8 text-muted-foreground"
              />
            )}
            <h2 className="mt-3 text-lg font-semibold">
              {tab === "downloaded"
                ? t("notebooks.downloadedEmptyTitle")
                : t("notebooks.collectionsEmptyTitle")}
            </h2>
            <p className="mx-auto mt-1 max-w-md text-sm text-muted-foreground">
              {tab === "downloaded"
                ? t("notebooks.downloadedEmptyBody")
                : t("notebooks.collectionsEmptyBody")}
            </p>
            <Button
              type="button"
              variant="secondary"
              className="mt-4"
              onClick={() => setTab("all")}
            >
              {t("notebooks.filterAll")}
            </Button>
          </div>
        ) : (
          <>
            <div className="mt-5 flex items-center justify-end gap-2">
              <label className="sr-only" htmlFor={`${ids}-sort`}>
                {t("notebooks.sortLabel")}
              </label>
              <DropdownSelect
                id={`${ids}-sort`}
                label={t("notebooks.sortLabel")}
                value={sort}
                onChange={(value) => setSort(value as SortMode)}
                align="right"
                className="min-w-44 rounded-full bg-background"
                options={[
                  { value: "recent", label: t("notebooks.sortRecent") },
                  { value: "title", label: t("notebooks.sortTitle") },
                ]}
              />
            </div>

            {creating ? (
              <form
                onSubmit={onCreate}
                className="glass-strong app-panel mt-5 space-y-4 p-5"
              >
                <h2 className="text-lg font-semibold">
                  {t("notebooks.createTitle")}
                </h2>
                <div className="space-y-2">
                  <Label htmlFor={`${ids}-new-title`}>
                    {t("notebooks.nameLabel")}
                  </Label>
                  <Input
                    ref={newTitleRef}
                    id={`${ids}-new-title`}
                    value={newTitle}
                    onChange={(e) => setNewTitle(e.target.value)}
                    placeholder={t("notebooks.namePlaceholder")}
                    maxLength={200}
                    aria-invalid={createError ? true : undefined}
                  />
                  {createError ? (
                    <p role="alert" className="text-sm text-destructive-text">
                      {createError}
                    </p>
                  ) : null}
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button
                    type="submit"
                    disabled={createMutation.isPending}
                    aria-busy={createMutation.isPending}
                  >
                    {createMutation.isPending ? (
                      <Loader2 aria-hidden="true" className="animate-spin" />
                    ) : null}
                    {createMutation.isPending
                      ? t("notebooks.creating")
                      : t("notebooks.create")}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() => setCreating(false)}
                  >
                    {t("notebooks.cancel")}
                  </Button>
                </div>
              </form>
            ) : null}

            {actionError ? (
              <p
                role="alert"
                className="mt-5 flex items-start gap-2.5 rounded-2xl bg-destructive px-4 py-3 text-sm font-medium text-destructive-foreground"
              >
                <AlertCircle
                  aria-hidden="true"
                  className="mt-0.5 size-4 shrink-0"
                />
                {actionError}
              </p>
            ) : null}

            {notebooks.isPending ? (
              <p
                aria-busy="true"
                className="mt-10 flex items-center gap-2 text-sm text-muted-foreground"
              >
                <Loader2 aria-hidden="true" className="size-4 animate-spin" />
                {t("shell.loading")}
              </p>
            ) : notebooks.isError ? (
              <div className="glass app-panel mt-6 space-y-3 p-5">
                <p role="alert" className="text-sm">
                  {t("notebooks.loadFailed")}
                </p>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void notebooks.refetch()}
                >
                  {t("shell.retry")}
                </Button>
              </div>
            ) : allNotebooks.length === 0 ? (
              <div className="glass app-panel mt-6 p-8 text-center">
                <NotebookPen
                  aria-hidden="true"
                  className="mx-auto size-8 text-muted-foreground"
                />
                <h2 className="mt-3 text-lg font-semibold">
                  {t("notebooks.emptyTitle")}
                </h2>
                <p className="mt-1 text-sm text-muted-foreground">
                  {t("notebooks.emptyBody")}
                </p>
              </div>
            ) : visible.length === 0 ? (
              <div className="glass app-panel mt-6 p-8 text-center">
                <Search
                  aria-hidden="true"
                  className="mx-auto size-7 text-muted-foreground"
                />
                <h2 className="mt-3 font-semibold">
                  {SHOW_NOTEBOOK_STUB_TABS && tab === "shared" && !search.trim()
                    ? t("notebooks.sharedEmptyTitle")
                    : t("notebooks.noMatchTitle")}
                </h2>
                <p className="mt-1 text-sm text-muted-foreground">
                  {SHOW_NOTEBOOK_STUB_TABS && tab === "shared" && !search.trim()
                    ? t("notebooks.sharedEmptyBody")
                    : t("notebooks.noMatchBody")}
                </p>
              </div>
            ) : (
              <>
                <p className="mt-5 text-xs font-medium uppercase tracking-wide text-muted-foreground">
                  {t("notebooks.count", { count: visible.length })}
                </p>
                <ul
                  data-view={view}
                  className={cn(
                    "mt-2",
                    view === "grid"
                      ? "grid grid-cols-2 gap-2.5 sm:gap-3 lg:grid-cols-3 xl:grid-cols-4"
                      : "space-y-2",
                  )}
                >
                  {visible.map((notebook) => (
                    <li
                      key={notebook.id}
                      className={cn(
                        "min-w-0",
                        view === "grid" &&
                          renamingId === notebook.id &&
                          "col-span-2 sm:col-span-1",
                      )}
                    >
                      {notebookCard(notebook)}
                    </li>
                  ))}
                </ul>
              </>
            )}

            {notebooks.hasNextPage ? (
              <div className="mt-5 flex flex-col items-center gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={notebooks.isFetchingNextPage}
                  aria-busy={notebooks.isFetchingNextPage}
                  onClick={() => void notebooks.fetchNextPage()}
                >
                  {notebooks.isFetchingNextPage ? (
                    <Loader2 aria-hidden="true" className="animate-spin" />
                  ) : null}
                  {t("notebooks.loadMore")}
                </Button>
                {notebooks.isFetchNextPageError ? (
                  <p role="alert" className="text-sm text-destructive-text">
                    {t("notebooks.loadMoreFailed")}
                  </p>
                ) : null}
              </div>
            ) : null}
          </>
        )}

        {soonMessage ? (
          <p
            role="status"
            className="glass-strong app-panel fixed inset-x-3 bottom-[calc(5.75rem+env(safe-area-inset-bottom))] z-40 px-4 py-3 text-sm font-medium sm:hidden"
          >
            {soonMessage}
          </p>
        ) : null}
        <nav
          aria-label={t("notebooks.newNotebook")}
          className="glass pill-nav fixed inset-x-3 bottom-3 z-40 flex max-w-full items-center gap-1 p-1.5 pt-2.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] sm:hidden"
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
          <button
            type="button"
            aria-label={t("notebooks.quickNote")}
            disabled={quickNoteMutation.isPending}
            aria-busy={quickNoteMutation.isPending}
            onClick={() => quickNoteMutation.mutate()}
            className="flex size-11 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60 min-[360px]:size-12"
          >
            {quickNoteMutation.isPending ? (
              <Loader2 aria-hidden="true" className="size-5 animate-spin" />
            ) : (
              <NotebookPen aria-hidden="true" className="size-5" />
            )}
          </button>
          <Button
            type="button"
            className="min-h-12 min-w-0 flex-1 whitespace-nowrap rounded-full px-2 text-sm min-[360px]:px-4"
            onClick={() => {
              setTab("all");
              setCreating(true);
              window.scrollTo({
                top: 0,
                behavior: window.matchMedia("(prefers-reduced-motion: reduce)")
                  .matches
                  ? "auto"
                  : "smooth",
              });
              requestAnimationFrame(() => newTitleRef.current?.focus());
            }}
          >
            <Plus
              aria-hidden="true"
              className="hidden shrink-0 min-[360px]:block"
            />
            {t("notebooks.newNotebook")}
          </Button>
        </nav>

        {deleting ? (
          <div
            ref={deleteDialogRef}
            role="alertdialog"
            aria-modal="true"
            tabIndex={-1}
            aria-labelledby={`${ids}-delete-title`}
            aria-describedby={`${ids}-delete-body`}
            className="fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
            onPointerDown={(event) => {
              if (
                event.target === event.currentTarget &&
                !deleteMutation.isPending
              ) {
                setDeleting(undefined);
              }
            }}
          >
            <div className="glass-strong app-panel w-full max-w-md p-5">
              <h2 id={`${ids}-delete-title`} className="text-lg font-semibold">
                {t("notebooks.deleteTitle")}
              </h2>
              <p
                id={`${ids}-delete-body`}
                className="mt-2 text-sm text-muted-foreground"
              >
                {t("notebooks.deleteBody", { title: deleting.title })}
              </p>
              <div className="mt-5 flex flex-wrap gap-2">
                <Button
                  type="button"
                  disabled={deleteMutation.isPending}
                  aria-busy={deleteMutation.isPending}
                  onClick={() => deleteMutation.mutate(deleting.id)}
                >
                  {deleteMutation.isPending ? (
                    <Loader2 aria-hidden="true" className="animate-spin" />
                  ) : null}
                  {deleteMutation.isPending
                    ? t("notebooks.deleting")
                    : t("notebooks.delete")}
                </Button>
                <Button
                  ref={deleteCancelRef}
                  type="button"
                  variant="ghost"
                  onClick={() => setDeleting(undefined)}
                >
                  {t("notebooks.cancel")}
                </Button>
              </div>
            </div>
          </div>
        ) : null}
      </main>
    </AppShell>
  );
}
