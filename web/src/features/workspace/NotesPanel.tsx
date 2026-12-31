// SPDX-License-Identifier: AGPL-3.0-only
import Placeholder from "@tiptap/extension-placeholder";
import { EditorContent, useEditor, type Editor } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Bold,
  Code,
  Heading2,
  Heading3,
  Link2,
  SquareCode,
  Italic,
  List,
  ListOrdered,
  Loader2,
  NotebookPen,
  Plus,
  Quote,
  Redo2,
  Search,
  Trash2,
  Undo2,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  createNote,
  deleteNote,
  listNotes,
  notesQueryKey,
  updateNote,
  type Note,
} from "@/lib/api/notes";
import { useOnline } from "@/lib/useOnline";
import { cn } from "@/lib/utils";

type SaveState = "idle" | "saving" | "saved" | "failed";

export interface NoteDraft {
  title: string;
  content: Record<string, unknown>;
  plain_text: string;
}

/** Offline draft key: unsaved edits survive reload/offline (Phase 8). */
export const noteDraftKey = (noteId: string) => `pagr.noteDraft.${noteId}`;

export function readNoteDraft(noteId: string): NoteDraft | undefined {
  try {
    const raw = localStorage.getItem(noteDraftKey(noteId));
    if (!raw) return undefined;
    const parsed = JSON.parse(raw) as NoteDraft;
    if (
      typeof parsed.title === "string" &&
      typeof parsed.plain_text === "string" &&
      parsed.content &&
      typeof parsed.content === "object"
    ) {
      return parsed;
    }
  } catch {
    // Corrupt draft: ignore it rather than lose the server copy.
  }
  return undefined;
}

function writeNoteDraft(noteId: string, draft: NoteDraft) {
  try {
    localStorage.setItem(noteDraftKey(noteId), JSON.stringify(draft));
  } catch {
    // Storage full/blocked: the in-memory pending payload still retries.
  }
}

function clearNoteDraft(noteId: string) {
  try {
    localStorage.removeItem(noteDraftKey(noteId));
  } catch {
    // Nothing to clear.
  }
}

function ToolbarButton({
  label,
  active,
  disabled,
  onClick,
  keyshortcuts,
  children,
}: {
  label: string;
  active?: boolean;
  disabled?: boolean;
  onClick: () => void;
  keyshortcuts?: string;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-keyshortcuts={keyshortcuts}
      aria-pressed={active}
      disabled={disabled}
      // Keep the editor selection: don't steal focus on mousedown.
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className={cn(
        "flex size-9 shrink-0 items-center justify-center rounded-full transition-colors disabled:opacity-40",
        active
          ? "bg-primary text-primary-foreground"
          : "text-muted-foreground hover:bg-muted hover:text-foreground",
      )}
    >
      {children}
    </button>
  );
}

function NoteEditor({
  notebookId,
  note,
  onBack,
}: {
  notebookId: string;
  note: Note;
  onBack: () => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const online = useOnline();
  // Restore an unsaved offline draft over the server copy, then
  // flush it (below) so nothing typed offline is lost.
  const [initialDraft] = useState<NoteDraft | undefined>(() => {
    const draft = readNoteDraft(note.id);
    return draft &&
      (draft.title !== note.title || draft.plain_text !== note.plain_text)
      ? draft
      : undefined;
  });
  const [title, setTitle] = useState(initialDraft?.title ?? note.title);
  const [saveState, setSaveState] = useState<SaveState>(
    initialDraft ? "saving" : "idle",
  );
  const [linkOpen, setLinkOpen] = useState(false);
  const [linkUrl, setLinkUrl] = useState("");
  const [linkError, setLinkError] = useState<string | undefined>();
  const linkOpenRef = useRef(setLinkOpen);
  linkOpenRef.current = setLinkOpen;
  const [savedAt, setSavedAt] = useState<string | undefined>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleteError, setDeleteError] = useState<string | undefined>();

  // Latest unsaved payload; flushed on switch/unmount so autosave
  // never loses the last keystrokes to the debounce.
  const pendingRef = useRef<NoteDraft | null>(initialDraft ?? null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const noteIdRef = useRef(note.id);
  noteIdRef.current = note.id;
  const titleRef = useRef(initialDraft?.title ?? note.title);

  async function flush() {
    const pending = pendingRef.current;
    if (!pending) return;
    pendingRef.current = null;
    setSaveState("saving");
    try {
      await updateNote(noteIdRef.current, pending);
      // Only clear the draft this flush saved; a newer edit may
      // already have replaced it while the request was in flight.
      const stored = readNoteDraft(noteIdRef.current);
      if (
        stored &&
        stored.title === pending.title &&
        stored.plain_text === pending.plain_text
      ) {
        clearNoteDraft(noteIdRef.current);
      }
      setSaveState("saved");
      setSavedAt(
        new Date().toLocaleTimeString([], {
          hour: "2-digit",
          minute: "2-digit",
        }),
      );
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
    } catch {
      // Keep the payload so the next edit (or unmount) retries it.
      pendingRef.current = pending;
      setSaveState("failed");
    }
  }
  const flushRef = useRef(flush);
  flushRef.current = flush;

  function schedule(next: NoteDraft) {
    pendingRef.current = next;
    // Persist before the debounce fires: offline/reload keeps it.
    writeNoteDraft(noteIdRef.current, next);
    setSaveState("saving");
    clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => void flushRef.current(), 1000);
  }

  const editor: Editor | null = useEditor({
    extensions: [
      StarterKit.configure({
        link: {
          openOnClick: false,
          autolink: true,
          HTMLAttributes: { rel: "noreferrer noopener" },
        },
      }),
      Placeholder.configure({ placeholder: t("workspace.notePlaceholder") }),
    ],
    content: initialDraft?.content ?? note.content,
    editorProps: {
      attributes: {
        class: "note-editor",
        role: "textbox",
        "aria-multiline": "true",
        "aria-label": t("workspace.noteBodyLabel"),
      },
      // Citation footnote links must actually work: internal links
      // route in-app, external links open in a new tab. (TipTap's
      // own openOnClick is off so editing clicks stay predictable;
      // Mod-K edits links, arrow keys move into link text.)
      handleClick: (_view, _pos, event) => {
        const anchor = (event.target as HTMLElement).closest?.("a");
        const href = anchor?.getAttribute("href");
        if (!href) return false;
        event.preventDefault();
        if (href.startsWith("/")) {
          void navigate(href);
        } else if (/^https?:\/\//.test(href)) {
          window.open(href, "_blank", "noopener,noreferrer");
        }
        return true;
      },
      handleKeyDown: (_view, event) => {
        if (
          (event.metaKey || event.ctrlKey) &&
          event.key.toLowerCase() === "k"
        ) {
          event.preventDefault();
          linkOpenRef.current(true);
          return true;
        }
        return false;
      },
    },
    onUpdate: ({ editor: ed }) => {
      schedule({
        title: titleRef.current,
        content: ed.getJSON() as Record<string, unknown>,
        plain_text: ed.getText(),
      });
    },
  });

  // Flush pending edits when leaving this note / unmounting. The
  // localStorage draft covers the case where that flush cannot land.
  useEffect(
    () => () => {
      clearTimeout(timerRef.current);
      void flushRef.current();
    },
    [],
  );

  // Restored draft: save it straight away.
  useEffect(() => {
    if (initialDraft) void flushRef.current();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Back online with a pending draft: retry without user action.
  useEffect(() => {
    if (online && pendingRef.current) void flushRef.current();
  }, [online]);

  const deleteMutation = useMutation({
    mutationFn: () => deleteNote(note.id),
    onSuccess: async () => {
      pendingRef.current = null;
      clearNoteDraft(note.id);
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
      onBack();
    },
    onError: () => setDeleteError(t("workspace.noteDeleteFailed")),
  });

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-1 px-0.5">
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={t("workspace.backToNotes")}
          onClick={() => {
            clearTimeout(timerRef.current);
            void flushRef.current().then(onBack);
          }}
        >
          <ArrowLeft aria-hidden="true" />
        </Button>
        <p
          className="min-w-0 flex-1 truncate text-xs text-muted-foreground"
          aria-live="polite"
        >
          {!online && (saveState === "saving" || saveState === "failed")
            ? t("workspace.noteOfflineDraft")
            : saveState === "saving"
              ? initialDraft && !savedAt
                ? t("workspace.noteDraftRestored")
                : t("workspace.saving")
              : saveState === "saved" && savedAt
                ? t("workspace.savedAt", { time: savedAt })
                : saveState === "saved" || saveState === "idle"
                  ? t("workspace.saved")
                  : t("workspace.noteSaveFailed")}
        </p>
        {saveState === "failed" ? (
          <Button
            type="button"
            size="sm"
            variant="secondary"
            onClick={() => void flushRef.current()}
          >
            {t("workspace.noteSaveRetry")}
          </Button>
        ) : null}
        {confirmDelete ? (
          <>
            <span className="text-xs font-medium">
              {t("workspace.deleteNoteConfirm")}
            </span>
            <Button
              type="button"
              size="sm"
              disabled={deleteMutation.isPending}
              onClick={() => deleteMutation.mutate()}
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
            aria-label={t("workspace.deleteNote", {
              title: title || t("workspace.untitledNote"),
            })}
            onClick={() => setConfirmDelete(true)}
          >
            <Trash2 aria-hidden="true" />
          </Button>
        )}
      </div>

      {deleteError ? (
        <p role="alert" className="px-1 pt-2 text-sm text-destructive-text">
          {deleteError}
        </p>
      ) : null}

      <label className="sr-only" htmlFor={`note-title-${note.id}`}>
        {t("workspace.noteTitleLabel")}
      </label>
      <input
        id={`note-title-${note.id}`}
        value={title}
        maxLength={200}
        placeholder={t("workspace.noteTitlePlaceholder")}
        onChange={(e) => {
          setTitle(e.target.value);
          titleRef.current = e.target.value;
          schedule({
            title: e.target.value,
            content: (editor?.getJSON() ??
              initialDraft?.content ??
              note.content) as Record<string, unknown>,
            plain_text:
              editor?.getText() ?? initialDraft?.plain_text ?? note.plain_text,
          });
        }}
        className="w-full bg-transparent px-1 pb-1 pt-2 text-lg font-bold tracking-tight text-foreground placeholder:text-muted-foreground focus-visible:outline-none"
      />

      {note.audio_mime_type ? (
        <audio
          controls
          preload="none"
          src={`/api/v1/notes/${encodeURIComponent(note.id)}/audio`}
          aria-label={t("voice.attachedAudio")}
          className="w-full px-1 pb-2"
        />
      ) : null}

      <div
        role="toolbar"
        aria-label={t("workspace.noteFormatting")}
        className="glass sticky top-0 z-10 flex flex-wrap items-center gap-0.5 rounded-[1.75rem] px-1.5 py-1"
      >
        <ToolbarButton
          label={t("workspace.formatBold")}
          keyshortcuts="Control+B Meta+B"
          active={editor?.isActive("bold")}
          onClick={() => editor?.chain().focus().toggleBold().run()}
        >
          <Bold aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatItalic")}
          active={editor?.isActive("italic")}
          onClick={() => editor?.chain().focus().toggleItalic().run()}
        >
          <Italic aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatHeading")}
          active={editor?.isActive("heading", { level: 2 })}
          onClick={() =>
            editor?.chain().focus().toggleHeading({ level: 2 }).run()
          }
        >
          <Heading2 aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatBulletList")}
          active={editor?.isActive("bulletList")}
          onClick={() => editor?.chain().focus().toggleBulletList().run()}
        >
          <List aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatOrderedList")}
          active={editor?.isActive("orderedList")}
          onClick={() => editor?.chain().focus().toggleOrderedList().run()}
        >
          <ListOrdered aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatQuote")}
          active={editor?.isActive("blockquote")}
          onClick={() => editor?.chain().focus().toggleBlockquote().run()}
        >
          <Quote aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatHeading3")}
          active={editor?.isActive("heading", { level: 3 })}
          onClick={() =>
            editor?.chain().focus().toggleHeading({ level: 3 }).run()
          }
        >
          <Heading3 aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatCode")}
          keyshortcuts="Control+E Meta+E"
          active={editor?.isActive("code")}
          onClick={() => editor?.chain().focus().toggleCode().run()}
        >
          <Code aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatCodeBlock")}
          active={editor?.isActive("codeBlock")}
          onClick={() => editor?.chain().focus().toggleCodeBlock().run()}
        >
          <SquareCode aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatLink")}
          keyshortcuts="Control+K Meta+K"
          active={editor?.isActive("link")}
          onClick={() => {
            setLinkUrl(
              (editor?.getAttributes("link").href as string | undefined) ?? "",
            );
            setLinkError(undefined);
            setLinkOpen((open) => !open);
          }}
        >
          <Link2 aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatUndo")}
          disabled={!editor?.can().undo()}
          onClick={() => editor?.chain().focus().undo().run()}
        >
          <Undo2 aria-hidden="true" className="size-4" />
        </ToolbarButton>
        <ToolbarButton
          label={t("workspace.formatRedo")}
          disabled={!editor?.can().redo()}
          onClick={() => editor?.chain().focus().redo().run()}
        >
          <Redo2 aria-hidden="true" className="size-4" />
        </ToolbarButton>
      </div>

      {linkOpen ? (
        <form
          className="flex flex-wrap items-center gap-2 px-1 pt-2"
          onSubmit={(e) => {
            e.preventDefault();
            const href = linkUrl.trim();
            if (!/^(https?:\/\/|\/)/.test(href)) {
              setLinkError(t("workspace.linkInvalid"));
              return;
            }
            editor
              ?.chain()
              .focus()
              .extendMarkRange("link")
              .setLink({ href })
              .run();
            setLinkOpen(false);
            setLinkError(undefined);
          }}
        >
          <label className="sr-only" htmlFor={`note-link-${note.id}`}>
            {t("workspace.linkUrlLabel")}
          </label>
          <Input
            id={`note-link-${note.id}`}
            value={linkUrl}
            onChange={(e) => setLinkUrl(e.target.value)}
            placeholder={t("workspace.linkUrlPlaceholder")}
            inputMode="url"
            autoFocus
            className="min-w-0 flex-1 rounded-full"
          />
          <Button type="submit" size="sm">
            {t("workspace.linkApply")}
          </Button>
          {editor?.isActive("link") ? (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              onClick={() => {
                editor.chain().focus().unsetLink().run();
                setLinkOpen(false);
              }}
            >
              {t("workspace.linkRemove")}
            </Button>
          ) : null}
          {linkError ? (
            <p role="alert" className="w-full text-xs text-destructive-text">
              {linkError}
            </p>
          ) : null}
        </form>
      ) : null}
      <p className="hidden px-1 pt-1.5 text-[11px] text-muted-foreground sm:block">
        {t("workspace.noteShortcutsHint")}
      </p>

      <div className="chat-scroll min-h-0 flex-1 overflow-y-auto px-1 py-3">
        <EditorContent editor={editor} />
      </div>
    </div>
  );
}

export function NotesPanel({
  notebookId,
  focusNoteId,
}: {
  notebookId: string;
  /** Note to open (e.g. just saved from chat / viewer). */
  focusNoteId?: string;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [openId, setOpenId] = useState<string | undefined>(focusNoteId);
  const [search, setSearch] = useState("");
  const [actionError, setActionError] = useState<string | undefined>();

  useEffect(() => {
    if (focusNoteId) setOpenId(focusNoteId);
  }, [focusNoteId]);

  const notes = useQuery({
    queryKey: notesQueryKey(notebookId),
    queryFn: () => listNotes(notebookId),
  });

  const createMutation = useMutation({
    mutationFn: () => createNote(notebookId),
    onSuccess: async (note) => {
      setActionError(undefined);
      await queryClient.invalidateQueries({
        queryKey: notesQueryKey(notebookId),
      });
      setOpenId(note.id);
    },
    onError: () => setActionError(t("workspace.noteCreateFailed")),
  });

  const openNote = notes.data?.find((n) => n.id === openId);
  const query = search.trim().toLowerCase();
  // Unsaved offline drafts show in the list too, not just the editor.
  const withDrafts = (notes.data ?? []).map((note) => {
    const draft = readNoteDraft(note.id);
    return draft &&
      (draft.title !== note.title || draft.plain_text !== note.plain_text)
      ? { ...note, title: draft.title, plain_text: draft.plain_text }
      : note;
  });
  const visible = withDrafts.filter(
    (n) =>
      !query ||
      n.title.toLowerCase().includes(query) ||
      n.plain_text.toLowerCase().includes(query),
  );

  return (
    <section
      aria-label={t("workspace.notes")}
      className="flex min-h-0 flex-1 flex-col"
    >
      {openNote ? (
        <NoteEditor
          key={openNote.id}
          notebookId={notebookId}
          note={openNote}
          onBack={() => setOpenId(undefined)}
        />
      ) : (
        <>
          <div className="flex items-center justify-between gap-2 px-1">
            <h2 className="flex items-center gap-2 text-sm font-semibold uppercase tracking-wide text-muted-foreground">
              {t("workspace.notes")}
            </h2>
            <Button
              type="button"
              size="sm"
              disabled={createMutation.isPending}
              onClick={() => createMutation.mutate()}
            >
              {createMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : (
                <Plus aria-hidden="true" />
              )}
              {t("workspace.newNote")}
            </Button>
          </div>

          {actionError ? (
            <p
              role="alert"
              className="mt-3 rounded-xl bg-destructive px-3 py-2 text-sm font-medium text-destructive-foreground"
            >
              {actionError}
            </p>
          ) : null}

          {(notes.data?.length ?? 0) > 0 ? (
            <div className="relative mt-3">
              <Search
                aria-hidden="true"
                className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
              />
              <label className="sr-only" htmlFor="notes-search">
                {t("workspace.searchNotes")}
              </label>
              <Input
                id="notes-search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t("workspace.searchNotes")}
                className="rounded-full pl-9"
              />
            </div>
          ) : null}

          <div className="chat-scroll mt-3 min-h-0 flex-1 overflow-y-auto pr-0.5">
            {notes.isPending ? (
              <p
                aria-busy="true"
                className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground"
              >
                <Loader2 aria-hidden="true" className="size-4 animate-spin" />
                {t("shell.loading")}
              </p>
            ) : notes.isError ? (
              <div className="glass app-panel space-y-3 p-4">
                <p role="alert" className="text-sm">
                  {t("workspace.notesLoadFailed")}
                </p>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => void notes.refetch()}
                >
                  {t("shell.retry")}
                </Button>
              </div>
            ) : notes.data.length === 0 ? (
              <div className="glass app-panel p-5 text-center">
                <NotebookPen
                  aria-hidden="true"
                  className="mx-auto size-7 text-muted-foreground"
                />
                <h3 className="mt-2 font-semibold">
                  {t("workspace.notesEmptyTitle")}
                </h3>
                <p className="mt-1 text-sm text-muted-foreground">
                  {t("workspace.notesEmptyBody")}
                </p>
              </div>
            ) : visible.length === 0 ? (
              <p className="px-1 py-4 text-sm text-muted-foreground">
                {t("workspace.noNotesMatch")}
              </p>
            ) : (
              <ul className="space-y-2 pb-2">
                {visible.map((note) => (
                  <li key={note.id}>
                    <button
                      type="button"
                      aria-label={t("workspace.openNote", {
                        title: note.title || t("workspace.untitledNote"),
                      })}
                      onClick={() => setOpenId(note.id)}
                      className="glass app-panel w-full p-3.5 text-left transition-colors hover:bg-muted"
                    >
                      <span className="block truncate text-sm font-semibold">
                        {note.title || t("workspace.untitledNote")}
                      </span>
                      {note.plain_text ? (
                        <span className="mt-1 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">
                          {note.plain_text}
                        </span>
                      ) : null}
                      <span className="mt-1.5 block text-[11px] text-muted-foreground">
                        {t("workspace.updatedAt", {
                          date: new Date(note.updated_at).toLocaleDateString(
                            [],
                            { month: "short", day: "numeric" },
                          ),
                        })}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </>
      )}
    </section>
  );
}
