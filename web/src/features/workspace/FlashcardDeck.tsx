// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Download,
  Loader2,
  Pencil,
  RotateCcw,
  Shuffle,
  Trash2,
  X,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { Citation } from "@/lib/api/chat";
import {
  deleteStudyItem,
  flashcardsToCsv,
  listStudyItems,
  reviewStudyItem,
  studyItemsQueryKey,
  updateStudyItem,
  type StudyItem,
} from "@/lib/api/study";
import { cn } from "@/lib/utils";

/**
 * Flashcard deck (Stage 2B): flip, know / don't know with per-user
 * progress saved server-side, shuffle, resume at the first card
 * not yet known, edit/delete cards, Anki-friendly CSV export.
 * Recipients study; edit/delete answer 403 for them and the error
 * is shown plainly.
 */
export function FlashcardDeck({
  outputId,
  title,
  onOpenCitation,
}: {
  outputId: string;
  title: string;
  onOpenCitation: (citation: Citation) => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const itemsQuery = useQuery({
    queryKey: studyItemsQueryKey(outputId),
    queryFn: () => listStudyItems(outputId),
  });
  const [order, setOrder] = useState<string[] | undefined>();
  const [index, setIndex] = useState(0);
  const [flipped, setFlipped] = useState(false);
  const [editing, setEditing] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [actionError, setActionError] = useState<string | undefined>();
  const resumedRef = useRef(false);

  const items = useMemo(() => itemsQuery.data ?? [], [itemsQuery.data]);
  const ordered = useMemo(() => {
    if (!order) return items;
    const byId = new Map(items.map((item) => [item.id, item]));
    const shuffled = order
      .map((id) => byId.get(id))
      .filter((item): item is StudyItem => Boolean(item));
    return shuffled.length === items.length ? shuffled : items;
  }, [items, order]);
  const current = ordered[Math.min(index, Math.max(ordered.length - 1, 0))];
  const knownCount = items.filter((item) => item.known === true).length;

  // Resume: first card not yet known, once per deck open.
  useEffect(() => {
    if (resumedRef.current || items.length === 0) return;
    resumedRef.current = true;
    const first = items.findIndex((item) => item.known !== true);
    setIndex(first === -1 ? 0 : first);
  }, [items]);

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: studyItemsQueryKey(outputId) });

  const reviewMutation = useMutation({
    mutationFn: (input: { item: StudyItem; known: boolean }) =>
      reviewStudyItem(input.item.id, input.known),
    onSuccess: async () => {
      setActionError(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("workspace.deckActionFailed")),
  });

  const updateMutation = useMutation({
    mutationFn: (input: { id: string; prompt: string; answer: string }) =>
      updateStudyItem(input.id, {
        prompt: input.prompt,
        answer: input.answer,
      }),
    onSuccess: async () => {
      setEditing(false);
      setActionError(undefined);
      await invalidate();
    },
    onError: () => setActionError(t("workspace.deckActionFailed")),
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteStudyItem(id),
    onSuccess: async () => {
      setConfirmDelete(false);
      setFlipped(false);
      setIndex((i) => Math.max(0, Math.min(i, ordered.length - 2)));
      await invalidate();
    },
    onError: () => setActionError(t("workspace.deckActionFailed")),
  });

  function go(next: number) {
    setIndex(Math.max(0, Math.min(next, ordered.length - 1)));
    setFlipped(false);
    setEditing(false);
    setConfirmDelete(false);
  }

  function mark(known: boolean) {
    if (!current) return;
    reviewMutation.mutate({ item: current, known });
    if (index < ordered.length - 1) go(index + 1);
    else setFlipped(false);
  }

  function shuffle() {
    const ids = items.map((item) => item.id);
    for (let i = ids.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [ids[i], ids[j]] = [ids[j], ids[i]];
    }
    setOrder(ids);
    setIndex(0);
    setFlipped(false);
  }

  function exportCsv() {
    const blob = new Blob([flashcardsToCsv(items, title)], {
      type: "text/csv;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `${title.replace(/[^\w-]+/g, "-").toLowerCase() || "flashcards"}.csv`;
    link.click();
    URL.revokeObjectURL(url);
  }

  if (itemsQuery.isPending) {
    return (
      <p
        aria-busy="true"
        className="flex items-center gap-2 py-4 text-sm text-muted-foreground"
      >
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        {t("workspace.deckLoading")}
      </p>
    );
  }
  if (itemsQuery.isError) {
    return (
      <div className="glass app-panel space-y-3 p-4">
        <p role="alert" className="text-sm">
          {t("workspace.deckLoadFailed")}
        </p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => void itemsQuery.refetch()}
        >
          {t("shell.retry")}
        </Button>
      </div>
    );
  }
  if (!current) {
    return (
      <div className="glass app-panel p-5 text-center">
        <p className="text-sm text-muted-foreground">
          {t("workspace.deckEmpty")}
        </p>
      </div>
    );
  }

  const allKnown = knownCount === items.length && items.length > 0;

  return (
    <div
      className="space-y-3"
      onKeyDown={(event) => {
        if (editing) return;
        if (event.key === "ArrowRight") go(index + 1);
        if (event.key === "ArrowLeft") go(index - 1);
      }}
    >
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span aria-live="polite">
          {t("workspace.cardPosition", {
            current: index + 1,
            total: ordered.length,
          })}
        </span>
        <span aria-hidden="true">·</span>
        <span>
          {t("workspace.deckProgress", {
            known: knownCount,
            total: items.length,
          })}
        </span>
        <span className="flex-1" />
        <Button type="button" variant="ghost" size="sm" onClick={shuffle}>
          <Shuffle aria-hidden="true" />
          {t("workspace.shuffleDeck")}
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={exportCsv}>
          <Download aria-hidden="true" />
          {t("workspace.exportCsv")}
        </Button>
      </div>
      <div
        className="h-1.5 overflow-hidden rounded-full bg-secondary"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={items.length}
        aria-valuenow={knownCount}
        aria-label={t("workspace.deckProgress", {
          known: knownCount,
          total: items.length,
        })}
      >
        <div
          className="h-full bg-primary transition-[width]"
          style={{
            width: `${items.length ? (knownCount / items.length) * 100 : 0}%`,
          }}
        />
      </div>

      {allKnown ? (
        <p className="rounded-xl bg-secondary px-3 py-2.5 text-sm text-secondary-foreground">
          <strong>{t("workspace.deckCompleteTitle")}.</strong>{" "}
          {t("workspace.deckCompleteBody", {
            known: knownCount,
            total: items.length,
          })}
        </p>
      ) : null}
      {actionError ? (
        <p role="alert" className="text-sm text-destructive-text">
          {actionError}
        </p>
      ) : null}

      {editing ? (
        <EditCardForm
          key={current.id}
          item={current}
          saving={updateMutation.isPending}
          onCancel={() => setEditing(false)}
          onSave={(prompt, answer) =>
            updateMutation.mutate({ id: current.id, prompt, answer })
          }
        />
      ) : (
        <button
          type="button"
          aria-pressed={flipped}
          aria-label={`${t("workspace.flipCard")}: ${flipped ? t("workspace.cardBack") : t("workspace.cardFront")}`}
          onClick={() => setFlipped((value) => !value)}
          className={cn(
            "glass app-panel flex min-h-44 w-full flex-col items-center justify-center gap-3 p-6 text-center",
            flipped && "bg-secondary",
          )}
        >
          <span className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
            {flipped ? t("workspace.cardBack") : t("workspace.cardFront")}
            {current.known === true ? (
              <Check aria-hidden="true" className="ml-1 inline size-3.5" />
            ) : null}
          </span>
          <span className="text-lg font-medium leading-relaxed">
            {flipped ? current.answer : current.prompt}
          </span>
          {flipped && current.citations.length > 0 ? (
            <span className="flex flex-wrap justify-center gap-1">
              {current.citations.map((citation) => (
                <span
                  key={citation.n}
                  role="button"
                  tabIndex={0}
                  className="citation-chip"
                  aria-label={t("workspace.citationLabel", {
                    n: citation.n,
                    title: citation.source_title,
                  })}
                  onClick={(event) => {
                    event.stopPropagation();
                    onOpenCitation(citation);
                  }}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      event.stopPropagation();
                      onOpenCitation(citation);
                    }
                  }}
                >
                  {citation.n}
                </span>
              ))}
            </span>
          ) : null}
        </button>
      )}

      <div className="flex items-center gap-2">
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="shrink-0"
          aria-label={t("workspace.previousCard")}
          disabled={index === 0}
          onClick={() => go(index - 1)}
        >
          <ChevronLeft aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="secondary"
          className="min-w-0 flex-1"
          disabled={reviewMutation.isPending}
          onClick={() => mark(false)}
        >
          <X aria-hidden="true" />
          {t("workspace.dontKnow")}
        </Button>
        <Button
          type="button"
          className="min-w-0 flex-1"
          disabled={reviewMutation.isPending}
          onClick={() => mark(true)}
        >
          <Check aria-hidden="true" />
          {t("workspace.knowIt")}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="shrink-0"
          aria-label={t("workspace.nextCard")}
          disabled={index >= ordered.length - 1}
          onClick={() => go(index + 1)}
        >
          <ChevronRight aria-hidden="true" />
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => {
            setEditing((value) => !value);
            setConfirmDelete(false);
          }}
        >
          <Pencil aria-hidden="true" />
          {t("workspace.editCard")}
        </Button>
        {confirmDelete ? (
          <>
            <span className="text-xs font-medium">
              {t("workspace.deleteCardConfirm")}
            </span>
            <Button
              type="button"
              size="sm"
              disabled={deleteMutation.isPending}
              onClick={() => deleteMutation.mutate(current.id)}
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
            size="sm"
            onClick={() => setConfirmDelete(true)}
          >
            <Trash2 aria-hidden="true" />
            {t("workspace.deleteCard")}
          </Button>
        )}
        <span className="flex-1" />
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => go(0)}
        >
          <RotateCcw aria-hidden="true" />
          {t("workspace.studyAgain")}
        </Button>
      </div>
    </div>
  );
}

function EditCardForm({
  item,
  saving,
  onCancel,
  onSave,
}: {
  item: StudyItem;
  saving: boolean;
  onCancel: () => void;
  onSave: (prompt: string, answer: string) => void;
}) {
  const { t } = useTranslation();
  const [prompt, setPrompt] = useState(item.prompt);
  const [answer, setAnswer] = useState(item.answer);
  return (
    <form
      className="glass app-panel space-y-3 p-4"
      onSubmit={(event) => {
        event.preventDefault();
        onSave(prompt.trim(), answer.trim());
      }}
    >
      <div>
        <label
          htmlFor={`card-prompt-${item.id}`}
          className="text-xs font-semibold text-muted-foreground"
        >
          {t("workspace.cardPromptLabel")}
        </label>
        <Input
          id={`card-prompt-${item.id}`}
          value={prompt}
          onChange={(event) => setPrompt(event.target.value)}
          maxLength={1000}
          required
          className="mt-1"
        />
      </div>
      <div>
        <label
          htmlFor={`card-answer-${item.id}`}
          className="text-xs font-semibold text-muted-foreground"
        >
          {t("workspace.cardAnswerLabel")}
        </label>
        <Input
          id={`card-answer-${item.id}`}
          value={answer}
          onChange={(event) => setAnswer(event.target.value)}
          maxLength={2000}
          required
          className="mt-1"
        />
      </div>
      <div className="flex gap-2">
        <Button
          type="submit"
          size="sm"
          disabled={saving || !prompt.trim() || !answer.trim()}
          aria-busy={saving}
        >
          {saving ? (
            <Loader2 aria-hidden="true" className="animate-spin" />
          ) : null}
          {t("workspace.saveCard")}
        </Button>
        <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
          {t("workspace.cancel")}
        </Button>
      </div>
    </form>
  );
}
