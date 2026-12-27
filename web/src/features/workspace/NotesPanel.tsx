// SPDX-License-Identifier: AGPL-3.0-only
import Placeholder from "@tiptap/extension-placeholder";
import { EditorContent, useEditor, type Editor } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  ArrowLeft,
  Bold,
  Heading2,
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
import { cn } from "@/lib/utils";

type SaveState = "idle" | "saving" | "saved" | "failed";

function ToolbarButton({
  label,
  active,
  disabled,
  onClick,
  children,
}: {
  label: string;
  active?: boolean;
  disabled?: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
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
  const [title, setTitle] = useState(note.title);
  const [saveState, setSaveState] = useState<SaveState>("idle");
  const [savedAt, setSavedAt] = useState<string | undefined>();
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleteError, setDeleteError] = useState<string | undefined>();

  // Latest unsaved payload; flushed on switch/unmount so autosave
  // never loses the last keystrokes to the debounce.
  const pendingRef = useRef<{
    title: string;
    content: Record<string, unknown>;
    plain_text: string;
  } | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  const noteIdRef = useRef(note.id);
  noteIdRef.current = note.id;
  const titleRef = useRef(note.title);

  async function flush() {
    const pending = pendingRef.current;
    if (!pending) return;
    pendingRef.current = null;
    setSaveState("saving");
    try {
      await updateNote(noteIdRef.current, pending);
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

  function schedule(next: {
    title: string;
    content: Record<string, unknown>;
    plain_text: string;
  }) {
    pendingRef.current = next;
    setSaveState("saving");
    clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => void flushRef.current(), 600);
  }

  const editor: Editor | null = useEditor({
    extensions: [
      StarterKit,
      Placeholder.configure({ placeholder: t("workspace.notePlaceholder") }),
    ],
    content: note.content,
    editorProps: {
      attributes: {
        class: "note-editor",
        "aria-label": t("workspace.notes"),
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

  // Flush pending edits when leaving this note / unmounting.
  useEffect(
    () => () => {
      clearTimeout(timerRef.current);
      void flushRef.current();
    },
    [],
  );

  const deleteMutation = useMutation({
    mutationFn: () => deleteNote(note.id),
    onSuccess: async () => {
      pendingRef.current = null;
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
        <p className="min-w-0 flex-1 truncate text-xs text-muted-foreground" aria-live="polite">
          {saveState === "saving"
            ? t("workspace.saving")
            : saveState === "saved" && savedAt
              ? t("workspace.savedAt", { time: savedAt })
              : saveState === "failed"
                ? t("workspace.noteSaveFailed")
                : ""}
        </p>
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
            content: (editor?.getJSON() ?? note.content) as Record<
              string,
              unknown
            >,
            plain_text: editor?.getText() ?? note.plain_text,
          });
        }}
        className="w-full bg-transparent px-1 pb-1 pt-2 text-lg font-bold tracking-tight text-foreground placeholder:text-muted-foreground focus-visible:outline-none"
      />

      <div
        role="toolbar"
        aria-label={t("workspace.notes")}
        className="glass sticky top-0 z-10 flex items-center gap-0.5 overflow-x-auto rounded-full px-1.5 py-1"
      >
        <ToolbarButton
          label={t("workspace.formatBold")}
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
  const visible = (notes.data ?? []).filter(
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
              <span
                title={t("workspace.onDeviceHint")}
                className="rounded-full bg-secondary px-2 py-0.5 text-[11px] font-semibold normal-case tracking-normal text-secondary-foreground"
              >
                {t("workspace.onDevice")}
              </span>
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
