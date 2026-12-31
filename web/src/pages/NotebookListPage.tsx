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
  Database,
  Download,
  FolderOpen,
  LayoutGrid,
  List,
  Loader2,
  LogOut,
  Mic,
  Moon,
  MoreVertical,
  NotebookPen,
  Pencil,
  Plus,
  PlugZap,
  Search,
  Settings,
  ShieldCheck,
  Sparkles,
  Sun,
  Trash2,
  UserRound,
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
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { DEFAULT_LIST_LIMIT, type User } from "@/lib/api/client";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import { launchDismissed, useUiStore } from "@/store/ui";
import { meQueryKey, signOut } from "@/lib/api/auth";
import { createNote } from "@/lib/api/notes";
import {
  createNotebook,
  deleteNotebook,
  listNotebooks,
  notebooksQueryKey,
  renameNotebook,
  type Notebook,
} from "@/lib/api/notebooks";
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
  const [openMenu, setOpenMenu] = useState<"settings" | "account" | undefined>();
  const theme = useUiStore((s) => s.theme);
  const toggleTheme = useUiStore((s) => s.toggleTheme);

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

  useEffect(() => {
    if (!openMenu) return;
    const onPointer = (e: PointerEvent) => {
      if (!(e.target as HTMLElement).closest("[data-home-menu]")) {
        setOpenMenu(undefined);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpenMenu(undefined);
    };
    document.addEventListener("pointerdown", onPointer);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onPointer);
      document.removeEventListener("keydown", onKey);
    };
  }, [openMenu]);

  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: () => {
      queryClient.clear();
      queryClient.removeQueries({ queryKey: meQueryKey });
      navigate("/sign-in", { replace: true });
    },
  });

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
  const initials = displayName
    .split(/[\s@._-]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part[0]?.toUpperCase())
    .join("") || "P";
  const tabs = [
    ["all", t("notebooks.filterAll")],
    ["mine", t("notebooks.filterMine")],
    ["shared", t("notebooks.filterShared")],
    ["collections", t("notebooks.tabCollections")],
    ["downloaded", t("notebooks.filterDownloaded")],
  ] as [HomeTab, string][];
  const menuItemClass =
    "flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-left text-sm font-medium transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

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
        {notebook.role === "owner" ? (
          <div className="relative shrink-0" data-notebook-menu>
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
        ) : null}
      </div>
    );
  }

  return (
    <AppShell wide hideHeader>
      <header className="sticky top-0 z-30 -mx-3 flex flex-wrap items-center gap-x-2 gap-y-2 bg-background/85 px-3 py-3 backdrop-blur-xl sm:-mx-5 sm:px-5">
        <Link
          to="/app"
          aria-label={t("shell2.notebooks")}
          className="order-1 flex shrink-0 items-center gap-2.5 rounded-full pr-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <img
            src="/logo-icon.png"
            alt=""
            width={299}
            height={319}
            className="size-9 shrink-0 rounded-[10px] object-cover"
          />
          <span className="text-xl font-semibold tracking-tight">
            {t("app.name")}
          </span>
        </Link>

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
          aria-label={t("notebooks.viewGrid")}
          className="order-5 flex shrink-0 rounded-full bg-secondary/70 p-1"
        >
          <button
            type="button"
            aria-pressed={view === "grid"}
            aria-label={t("notebooks.viewGrid")}
            onClick={() => changeView("grid")}
            className={cn(
              "flex size-9 items-center justify-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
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
            onClick={() => changeView("list")}
            className={cn(
              "flex size-9 items-center justify-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
              view === "list"
                ? "bg-background text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            <List aria-hidden="true" className="size-4" />
          </button>
        </div>

        <div className="order-2 ml-auto flex shrink-0 items-center gap-1 sm:ml-0 xl:order-6">
          <div className="relative" data-home-menu>
            <button
              type="button"
              aria-haspopup="menu"
              aria-expanded={openMenu === "settings"}
              aria-label={t("shell2.settings")}
              title={t("shell2.settings")}
              onClick={() =>
                setOpenMenu(openMenu === "settings" ? undefined : "settings")
              }
              className="flex size-11 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <Settings aria-hidden="true" className="size-5" />
            </button>
            {openMenu === "settings" ? (
              <div
                role="menu"
                aria-label={t("shell2.settings")}
                className="app-panel absolute right-0 top-[calc(100%+0.5rem)] z-40 w-72 max-w-[calc(100vw-1.5rem)] border border-border bg-background p-2 shadow-2xl"
              >
                <Link
                  to="/app/connect"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <PlugZap aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  {t("shell2.connectModel")}
                </Link>
                <button
                  type="button"
                  role="menuitem"
                  aria-pressed={theme === "dark"}
                  onClick={toggleTheme}
                  className={menuItemClass}
                >
                  {theme === "dark" ? (
                    <Moon aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  ) : (
                    <Sun aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  )}
                  <span className="flex-1">{t("shell2.theme")}</span>
                  <span className="text-muted-foreground">
                    {theme === "dark"
                      ? t("shell2.themeDarkValue")
                      : t("shell2.themeLightValue")}
                  </span>
                </button>
                <div className="mx-3 my-1.5 border-t border-border" aria-hidden="true" />
                <Link
                  to="/app/connect"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <Database aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  {t("shell2.accountData")}
                </Link>
                <Link
                  to="/privacy"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <ShieldCheck aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  {t("shell2.privacy")}
                </Link>
                <Link
                  to="/terms"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <ShieldCheck aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  {t("shell2.terms")}
                </Link>
              </div>
            ) : null}
          </div>

          <div className="relative" data-home-menu>
            <button
              type="button"
              aria-haspopup="menu"
              aria-expanded={openMenu === "account"}
              aria-label={t("shell2.account")}
              title={t("shell2.account")}
              onClick={() =>
                setOpenMenu(openMenu === "account" ? undefined : "account")
              }
              className="flex size-11 items-center justify-center rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <span
                aria-hidden="true"
                className="flex size-9 items-center justify-center rounded-full bg-primary text-sm font-bold text-primary-foreground"
              >
                {initials}
              </span>
            </button>
            {openMenu === "account" ? (
              <div
                role="menu"
                aria-label={t("shell2.account")}
                className="app-panel absolute right-0 top-[calc(100%+0.5rem)] z-40 w-72 max-w-[calc(100vw-1.5rem)] border border-border bg-background p-2 shadow-2xl"
              >
                <div className="px-3 py-2">
                  <p className="truncate text-sm font-semibold">{displayName}</p>
                  <p className="truncate text-sm text-muted-foreground">
                    {user.email}
                  </p>
                </div>
                <div className="mx-3 my-1.5 border-t border-border" aria-hidden="true" />
                <Link
                  to="/app/connect"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <UserRound aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  {t("shell2.profile")}
                </Link>
                <div
                  role="menuitem"
                  aria-disabled="true"
                  className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-sm font-medium text-muted-foreground"
                >
                  <Sparkles aria-hidden="true" className="size-5 shrink-0" />
                  <span className="flex-1">{t("shell2.plan")}</span>
                  <span className="rounded-full bg-secondary px-2 py-0.5 text-xs font-semibold text-foreground">
                    {t("shell2.planFree")}
                  </span>
                  <span className="text-xs">{t("shell2.premiumSoon")}</span>
                </div>
                <div className="mx-3 my-1.5 border-t border-border" aria-hidden="true" />
                <button
                  type="button"
                  role="menuitem"
                  disabled={signOutMutation.isPending}
                  aria-busy={signOutMutation.isPending}
                  onClick={() => signOutMutation.mutate()}
                  className={menuItemClass}
                >
                  {signOutMutation.isPending ? (
                    <Loader2 aria-hidden="true" className="size-5 shrink-0 animate-spin text-muted-foreground" />
                  ) : (
                    <LogOut aria-hidden="true" className="size-5 shrink-0 text-muted-foreground" />
                  )}
                  {t("home.signOut")}
                </button>
              </div>
            ) : null}
          </div>
        </div>
      </header>

      <main className="rise-in mx-auto w-full max-w-6xl flex-1 pb-24 pt-5 sm:pb-0 sm:pt-8">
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

        {tab === "collections" || tab === "downloaded" ? (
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
              <select
                id={`${ids}-sort`}
                value={sort}
                onChange={(e) => setSort(e.target.value as SortMode)}
                className="min-h-11 min-w-0 rounded-full border border-input bg-background px-3 text-sm font-medium text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <option value="recent">{t("notebooks.sortRecent")}</option>
                <option value="title">{t("notebooks.sortTitle")}</option>
              </select>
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
                  {tab === "shared" && !search.trim()
                    ? t("notebooks.sharedEmptyTitle")
                    : t("notebooks.noMatchTitle")}
                </h2>
                <p className="mt-1 text-sm text-muted-foreground">
                  {tab === "shared" && !search.trim()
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
                  className={cn(
                    "mt-2",
                    view === "grid"
                      ? "grid grid-cols-[minmax(0,1fr)] gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4"
                      : "space-y-2",
                  )}
                >
                  {visible.map((notebook) => (
                    <li key={notebook.id} className="min-w-0">{notebookCard(notebook)}</li>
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
            className="glass-strong app-panel fixed inset-x-3 bottom-24 z-40 px-4 py-3 text-sm font-medium sm:hidden"
          >
            {soonMessage}
          </p>
        ) : null}
        <nav
          aria-label={t("notebooks.newNotebook")}
          className="glass pill-nav fixed inset-x-3 bottom-3 z-40 flex items-center gap-1.5 p-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] sm:hidden"
        >
          {(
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
                setSoonMessage(soonMessage === message ? undefined : message)
              }
              className="relative flex size-12 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <Icon aria-hidden="true" className="size-5" />
              <span className="absolute -right-0.5 -top-0.5 rounded-full bg-primary px-1.5 py-px text-[9px] font-bold uppercase text-primary-foreground">
                {t("notebooks.comingSoon")}
              </span>
            </button>
          ))}
          <button
            type="button"
            aria-label={t("notebooks.quickNote")}
            disabled={quickNoteMutation.isPending}
            aria-busy={quickNoteMutation.isPending}
            onClick={() => quickNoteMutation.mutate()}
            className="flex size-12 shrink-0 items-center justify-center rounded-full bg-secondary text-secondary-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
          >
            {quickNoteMutation.isPending ? (
              <Loader2 aria-hidden="true" className="size-5 animate-spin" />
            ) : (
              <NotebookPen aria-hidden="true" className="size-5" />
            )}
          </button>
          <Button
            type="button"
            className="min-h-12 flex-1 rounded-full"
            onClick={() => {
              setTab("all");
              setCreating(true);
              window.scrollTo({
                top: 0,
                behavior: window.matchMedia(
                  "(prefers-reduced-motion: reduce)",
                ).matches
                  ? "auto"
                  : "smooth",
              });
              requestAnimationFrame(() => newTitleRef.current?.focus());
            }}
          >
            <Plus aria-hidden="true" />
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
