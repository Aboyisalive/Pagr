// SPDX-License-Identifier: AGPL-3.0-only
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  AlertCircle,
  Loader2,
  NotebookPen,
  Pencil,
  Plus,
  Trash2,
} from "lucide-react";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router-dom";

import { SpotlightCard } from "@/components/SpotlightCard";
import { AppShell } from "@/components/app/AppShell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { User } from "@/lib/api/client";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import { launchDismissed, useUiStore } from "@/store/ui";
import {
  createNotebook,
  deleteNotebook,
  listNotebooks,
  notebooksQueryKey,
  renameNotebook,
  type Notebook,
} from "@/lib/api/notebooks";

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

  const notebooks = useQuery({
    queryKey: notebooksQueryKey,
    queryFn: listNotebooks,
  });
  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: listConnections,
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

  const [creating, setCreating] = useState(false);
  const [newTitle, setNewTitle] = useState("");
  const [createError, setCreateError] = useState<string | undefined>();
  const newTitleRef = useRef<HTMLInputElement>(null);

  const [renamingId, setRenamingId] = useState<string | undefined>();
  const [renameTitle, setRenameTitle] = useState("");
  const [deleting, setDeleting] = useState<Notebook | undefined>();
  const [actionError, setActionError] = useState<string | undefined>();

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
      setDeleting(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("notebooks.deleteFailed")),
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

  const displayName = user.display_name || user.email;

  return (
    <AppShell>
      <main className="rise-in mx-auto w-full max-w-3xl flex-1 pt-8 sm:pt-12">
        <p className="text-sm text-muted-foreground">
          {t("home.welcome", { name: displayName })}
        </p>
        <div className="mt-1 flex flex-wrap items-end justify-between gap-3">
          <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
            {t("notebooks.title")}{" "}
            <span className="serif-accent">{t("notebooks.titleAccent")}</span>
          </h1>
          {!creating ? (
            <Button
              type="button"
              onClick={() => {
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
          <div className="glass app-panel mt-6 flex flex-wrap items-center gap-3 p-5">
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

        {creating ? (
          <form
            onSubmit={onCreate}
            className="glass-strong app-panel mt-6 space-y-4 p-5"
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
            className="mt-6 flex items-start gap-2.5 rounded-2xl bg-destructive px-4 py-3 text-sm font-medium text-destructive-foreground"
          >
            <AlertCircle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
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
          <div className="glass app-panel mt-8 space-y-3 p-5">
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
        ) : notebooks.data.length === 0 ? (
          <div className="glass app-panel mt-8 p-6 text-center">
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
        ) : (
          <ul className="mt-8 grid gap-3 sm:grid-cols-2">
            {notebooks.data.map((notebook) => (
              <li key={notebook.id}>
                <SpotlightCard className="app-panel h-full p-5">
                  {renamingId === notebook.id ? (
                    <form
                      onSubmit={(e) => {
                        e.preventDefault();
                        const title = renameTitle.trim();
                        if (title) {
                          renameMutation.mutate({ id: notebook.id, title });
                        }
                      }}
                      className="space-y-3"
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
                  ) : (
                    <>
                      <Link
                        to={`/app/notebooks/${notebook.id}`}
                        aria-label={t("notebooks.open", {
                          title: notebook.title,
                        })}
                        className="block rounded-lg"
                      >
                        <span className="flex items-start gap-3">
                          <span className="flex size-10 shrink-0 items-center justify-center rounded-full bg-primary text-primary-foreground">
                            <NotebookPen aria-hidden="true" className="size-5" />
                          </span>
                          <span className="min-w-0">
                            <span className="block truncate text-base font-semibold">
                              {notebook.title}
                            </span>
                            <span className="mt-0.5 block text-sm text-muted-foreground">
                              {t("notebooks.updated", {
                                date: formatDate(notebook.updated_at),
                              })}
                              {" · "}
                              {notebook.role === "owner"
                                ? t("notebooks.roleOwner")
                                : notebook.role === "member"
                                  ? t("notebooks.roleMember")
                                  : t("notebooks.roleRecipient")}
                            </span>
                          </span>
                        </span>
                      </Link>
                      {notebook.role === "owner" ? (
                        <div className="mt-4 flex gap-1">
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={t("notebooks.renameLabel", {
                              title: notebook.title,
                            })}
                            onClick={() => {
                              setActionError(undefined);
                              setRenameTitle(notebook.title);
                              setRenamingId(notebook.id);
                            }}
                          >
                            <Pencil aria-hidden="true" />
                            {t("notebooks.rename")}
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={t("notebooks.deleteLabel", {
                              title: notebook.title,
                            })}
                            onClick={() => {
                              setActionError(undefined);
                              setDeleting(notebook);
                            }}
                          >
                            <Trash2 aria-hidden="true" />
                            {t("notebooks.delete")}
                          </Button>
                        </div>
                      ) : null}
                    </>
                  )}
                </SpotlightCard>
              </li>
            ))}
          </ul>
        )}

        {deleting ? (
          <div
            role="alertdialog"
            aria-modal="true"
            aria-labelledby={`${ids}-delete-title`}
            aria-describedby={`${ids}-delete-body`}
            className="fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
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
                  autoFocus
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
