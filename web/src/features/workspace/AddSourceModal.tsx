// SPDX-License-Identifier: AGPL-3.0-only
import { useQueryClient } from "@tanstack/react-query";
import {
  CheckCircle2,
  FileUp,
  Link2,
  Loader2,
  MonitorPlay,
  Type,
  UploadCloud,
  X,
} from "lucide-react";
import {
  useId,
  useRef,
  useState,
  type DragEvent,
  type FormEvent,
} from "react";
import { useTranslation } from "react-i18next";
import { createPortal } from "react-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  addSource,
  sourcesQueryKey,
  type SourceType,
} from "@/lib/api/sources";
import { cachePdf } from "@/lib/pdfCache";
import { useModalDialog } from "@/lib/useModalDialog";
import { DOCUMENT_EXTENSIONS, UPLOAD_ACCEPT } from "./documentFormats";
import { cn } from "@/lib/utils";

type AddTab = "upload" | "link" | "text";

interface FileStatus {
  name: string;
  state: "adding" | "added" | "failed" | "skipped";
}

/**
 * Add-source modal: drag-drop / multi-file document upload (PDF,
 * Word, LibreOffice, Markdown, text, HTML, EPUB, XPS), website or
 * YouTube link, and pasted text — all through the existing
 * sources API. Shows how many sources the notebook already has
 * and per-file progress while uploading.
 */

function uploadKind(file: File): "pdf" | "document" | undefined {
  const name = file.name.toLowerCase();
  if (file.type === "application/pdf" || name.endsWith(".pdf")) return "pdf";
  if (DOCUMENT_EXTENSIONS.some((ext) => name.endsWith(ext))) return "document";
  return undefined;
}
export function AddSourceModal({
  notebookId,
  sourceCount,
  onClose,
}: {
  notebookId: string;
  sourceCount: number;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const ids = useId();
  const closeRef = useRef<HTMLButtonElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);

  const [tab, setTab] = useState<AddTab>("upload");
  const [linkKind, setLinkKind] = useState<"url" | "youtube">("url");
  const [title, setTitle] = useState("");
  const [url, setUrl] = useState("");
  const [text, setText] = useState("");
  const [dragOver, setDragOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | undefined>();
  const [fileStatuses, setFileStatuses] = useState<FileStatus[]>([]);
  const [addedCount, setAddedCount] = useState(0);

  // Trap Tab, close on Escape, lock background scroll, and return
  // focus to the opener on close. Keyed on open only, so a parent
  // re-render with a fresh onClose cannot steal focus back to the
  // close button while the user is typing a link or pasted text.
  const { dialogRef } = useModalDialog({
    open: true,
    onEscape: onClose,
    initialFocusRef: closeRef,
  });

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: sourcesQueryKey(notebookId) });

  async function uploadFiles(files: File[]) {
    if (busy) return;
    const maxBytes = 25 * 1024 * 1024;
    const entries = files.map((file) => ({ file, kind: uploadKind(file) }));
    const uploads = entries.filter(
      (entry): entry is { file: File; kind: "pdf" | "document" } =>
        entry.kind !== undefined && entry.file.size > 0 && entry.file.size <= maxBytes,
    );
    const skipped = entries.filter((entry) => !uploads.includes(entry as never));
    setFileStatuses([
      ...uploads.map(({ file }) => ({ name: file.name, state: "adding" as const })),
      ...skipped.map(({ file }) => ({ name: file.name, state: "skipped" as const })),
    ]);
    if (uploads.length === 0) {
      setError(t("workspace.onlyPdf"));
      return;
    }
    setError(skipped.length > 0 ? t("workspace.onlyPdf") : undefined);
    setBusy(true);
    let added = 0;
    for (const { file, kind } of uploads) {
      try {
        const source = await addSource(notebookId, {
          type: kind,
          title: uploads.length === 1 ? title : undefined,
          file,
        });
        if (kind === "pdf") void cachePdf(source.id, file);
        added += 1;
        setFileStatuses((prev) =>
          prev.map((s) =>
            s.name === file.name ? { ...s, state: "added" } : s,
          ),
        );
      } catch {
        setFileStatuses((prev) =>
          prev.map((s) =>
            s.name === file.name ? { ...s, state: "failed" } : s,
          ),
        );
      }
    }
    setAddedCount((n) => n + added);
    setBusy(false);
    await invalidate();
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    setDragOver(false);
    void uploadFiles([...event.dataTransfer.files]);
  }

  async function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (tab === "upload") {
      const files = fileRef.current?.files;
      if (!files || files.length === 0) {
        setError(t("workspace.fileRequired"));
        return;
      }
      await uploadFiles([...files]);
      return;
    }
    const type: SourceType = tab === "text" ? "text" : linkKind;
    if (tab === "link" && !url.trim()) return setError(t("workspace.urlRequired"));
    if (tab === "text" && !text.trim()) return setError(t("workspace.textRequired"));
    setError(undefined);
    setBusy(true);
    try {
      await addSource(notebookId, { type, title, url, text });
      setAddedCount((n) => n + 1);
      setUrl("");
      setText("");
      setTitle("");
      await invalidate();
    } catch {
      setError(t("workspace.addFailed"));
    } finally {
      setBusy(false);
    }
  }

  const tabs: { value: AddTab; label: string; icon: typeof FileUp }[] = [
    { value: "upload", label: t("workspace.tabUpload"), icon: FileUp },
    { value: "link", label: t("workspace.tabLink"), icon: Link2 },
    { value: "text", label: t("workspace.tabText"), icon: Type },
  ];

  // Portal: panels use backdrop-filter, which would otherwise
  // trap this fixed overlay inside the sources column.
  return createPortal(
    <div
      className="app-scope fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
      onPointerDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        aria-labelledby={`${ids}-title`}
        className="app-panel max-h-[92dvh] w-full max-w-lg overflow-y-auto border border-[var(--glass-border)] bg-card p-5 text-card-foreground shadow-2xl sm:p-6"
      >
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <h2 id={`${ids}-title`} className="text-lg font-semibold">
              {t("workspace.addSources")}
            </h2>
            <p className="mt-0.5 text-sm text-muted-foreground" aria-live="polite">
              {t("workspace.sourceCountInNotebook", {
                count: sourceCount + addedCount,
              })}
            </p>
          </div>
          <Button
            ref={closeRef}
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("workspace.closeAddSource")}
            onClick={onClose}
          >
            <X aria-hidden="true" />
          </Button>
        </div>

        <div
          role="tablist"
          aria-label={t("workspace.addSources")}
          className="mt-4 flex flex-wrap gap-1"
        >
          {tabs.map(({ value, label, icon: Icon }) => (
            <button
              key={value}
              type="button"
              role="tab"
              aria-selected={tab === value}
              onClick={() => {
                setTab(value);
                setError(undefined);
              }}
              className={cn(
                "inline-flex min-h-11 items-center gap-1.5 rounded-full px-3.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                tab === value
                  ? "bg-primary text-primary-foreground"
                  : "bg-secondary text-secondary-foreground hover:text-foreground",
              )}
            >
              <Icon aria-hidden="true" className="size-4" />
              {label}
            </button>
          ))}
        </div>

        <form onSubmit={(e) => void onSubmit(e)} className="mt-4 space-y-4">
          {tab === "upload" ? (
            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragOver(true);
              }}
              onDragLeave={() => setDragOver(false)}
              onDrop={onDrop}
              className={cn(
                "rounded-2xl border-2 border-dashed bg-background/60 p-6 text-center transition-colors",
                dragOver
                  ? "border-primary bg-muted"
                  : "border-[var(--glass-border)]",
              )}
            >
              <UploadCloud
                aria-hidden="true"
                className="mx-auto size-8 text-muted-foreground"
              />
              <p className="mt-2 font-semibold">{t("workspace.dropTitle")}</p>
              <p className="mt-0.5 text-sm text-muted-foreground">
                {t("workspace.dropBody")}
              </p>
              <label
                htmlFor={`${ids}-file`}
                className="mt-4 inline-flex min-h-11 cursor-pointer items-center rounded-full bg-secondary px-4 text-sm font-semibold text-secondary-foreground transition-colors hover:text-foreground focus-within:ring-2 focus-within:ring-ring"
              >
                {t("workspace.chooseFiles")}
              </label>
              <input
                ref={fileRef}
                id={`${ids}-file`}
                type="file"
                accept={UPLOAD_ACCEPT}
                multiple
                className="sr-only"
                aria-label={t("workspace.fileLabel")}
                onChange={(e) => {
                  const files = e.target.files ? [...e.target.files] : [];
                  e.target.value = "";
                  if (files.length > 0) void uploadFiles(files);
                }}
              />
            </div>
          ) : null}

          {tab === "link" ? (
            <div className="space-y-3">
              <div
                role="group"
                aria-label={t("workspace.tabLink")}
                className="flex flex-wrap gap-1"
              >
                {(
                  [
                    ["url", t("workspace.linkKindWebsite"), Link2],
                    ["youtube", t("workspace.linkKindYoutube"), MonitorPlay],
                  ] as const
                ).map(([value, label, Icon]) => (
                  <button
                    key={value}
                    type="button"
                    aria-pressed={linkKind === value}
                    onClick={() => setLinkKind(value)}
                    className={cn(
                      "inline-flex min-h-11 items-center gap-1.5 rounded-full px-3.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                      linkKind === value
                        ? "bg-primary text-primary-foreground"
                        : "bg-secondary text-secondary-foreground hover:text-foreground",
                    )}
                  >
                    <Icon aria-hidden="true" className="size-4" />
                    {label}
                  </button>
                ))}
              </div>
              <div className="space-y-2">
                <Label htmlFor={`${ids}-url`}>
                  {linkKind === "youtube"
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
            </div>
          ) : null}

          {tab === "text" ? (
            <div className="space-y-2">
              <Label htmlFor={`${ids}-text`}>{t("workspace.textLabel")}</Label>
              <textarea
                id={`${ids}-text`}
                value={text}
                onChange={(e) => setText(e.target.value)}
                placeholder={t("workspace.textPlaceholder")}
                rows={7}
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

          {fileStatuses.length > 0 ? (
            <ul className="max-h-40 space-y-1.5 overflow-y-auto" aria-live="polite">
              {fileStatuses.map((status) => (
                <li
                  key={status.name}
                  className="flex items-center gap-2 rounded-xl bg-secondary px-3 py-2 text-sm text-secondary-foreground"
                >
                  {status.state === "adding" ? (
                    <Loader2 aria-hidden="true" className="size-4 shrink-0 animate-spin" />
                  ) : status.state === "added" ? (
                    <CheckCircle2 aria-hidden="true" className="size-4 shrink-0" />
                  ) : (
                    <X aria-hidden="true" className="size-4 shrink-0" />
                  )}
                  <span className="min-w-0 truncate">
                    {status.state === "adding"
                      ? t("workspace.uploadingFile", { name: status.name })
                      : status.state === "added"
                        ? t("workspace.addedFile", { name: status.name })
                        : status.state === "skipped"
                          ? t("workspace.skippedFile", { name: status.name })
                          : t("workspace.failedFile", { name: status.name })}
                  </span>
                </li>
              ))}
            </ul>
          ) : null}

          {error ? (
            <p role="alert" className="text-sm text-destructive-text">
              {error}
            </p>
          ) : null}

          <div className="flex flex-wrap gap-2">
            {tab !== "upload" ? (
              <Button type="submit" disabled={busy} aria-busy={busy}>
                {busy ? (
                  <Loader2 aria-hidden="true" className="animate-spin" />
                ) : null}
                {busy ? t("workspace.adding") : t("workspace.add")}
              </Button>
            ) : null}
            <Button type="button" variant="ghost" onClick={onClose}>
              {addedCount > 0 ? t("workspace.done") : t("workspace.cancel")}
            </Button>
          </div>
        </form>
      </div>
    </div>,
    document.body,
  );
}
