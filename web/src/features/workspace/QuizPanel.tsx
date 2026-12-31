// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Loader2, RotateCcw, X } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { Citation } from "@/lib/api/chat";
import type { ProviderConnection } from "@/lib/api/connections";
import {
  listStudyAttempts,
  listStudyItems,
  overrideStudyAttempt,
  studyAttemptsQueryKey,
  studyItemsQueryKey,
  submitStudyAttempts,
  type StudyAttempt,
  type StudyItem,
} from "@/lib/api/study";
import { cn } from "@/lib/utils";

/**
 * Quiz taking (Stage 2C): multiple choice + short answer, scored
 * server-side with cited explanations, attempt history, and the
 * "I was right" override for short answers. Short-answer grading
 * runs on the caller's connected model; without one, answers come
 * back ungraded for self-check.
 */
export function QuizPanel({
  outputId,
  usable,
  onOpenCitation,
}: {
  outputId: string;
  usable?: { connection: ProviderConnection; model: string };
  onOpenCitation: (citation: Citation) => void;
}) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const itemsQuery = useQuery({
    queryKey: studyItemsQueryKey(outputId),
    queryFn: () => listStudyItems(outputId),
  });
  const attemptsQuery = useQuery({
    queryKey: studyAttemptsQueryKey(outputId),
    queryFn: () => listStudyAttempts(outputId),
  });
  const [phase, setPhase] = useState<"intro" | "taking" | "results">("intro");
  const [choices, setChoices] = useState<Record<string, number>>({});
  const [texts, setTexts] = useState<Record<string, string>>({});
  const [results, setResults] = useState<StudyAttempt[]>([]);
  const [actionError, setActionError] = useState<string | undefined>();

  const items = useMemo(() => itemsQuery.data ?? [], [itemsQuery.data]);
  const attempts = useMemo(
    () => attemptsQuery.data ?? [],
    [attemptsQuery.data],
  );
  const answeredCount = items.filter((item) =>
    item.type === "multiple_choice"
      ? choices[item.id] !== undefined
      : (texts[item.id] ?? "").trim() !== "",
  ).length;

  // Last score: the newest attempt per item.
  const lastByItem = useMemo(() => {
    const map = new Map<string, StudyAttempt>();
    for (const attempt of attempts) {
      if (!map.has(attempt.item_id)) map.set(attempt.item_id, attempt);
    }
    return map;
  }, [attempts]);
  const lastCorrect = [...lastByItem.values()].filter(
    (attempt) => attempt.correct === true,
  ).length;

  const submitMutation = useMutation({
    mutationFn: () =>
      submitStudyAttempts({
        outputId,
        usable,
        answers: items.map((item) =>
          item.type === "multiple_choice"
            ? { item_id: item.id, choice_index: choices[item.id] }
            : { item_id: item.id, answer_text: (texts[item.id] ?? "").trim() },
        ),
      }),
    onSuccess: async (graded) => {
      setResults(graded);
      setPhase("results");
      setActionError(undefined);
      await queryClient.invalidateQueries({
        queryKey: studyAttemptsQueryKey(outputId),
      });
    },
    onError: () => setActionError(t("workspace.quizSubmitFailed")),
  });

  const overrideMutation = useMutation({
    mutationFn: (attemptId: string) => overrideStudyAttempt(attemptId, true),
    onSuccess: async (updated) => {
      setResults((prev) =>
        prev.map((attempt) => (attempt.id === updated.id ? updated : attempt)),
      );
      await queryClient.invalidateQueries({
        queryKey: studyAttemptsQueryKey(outputId),
      });
    },
    onError: () => setActionError(t("workspace.quizSubmitFailed")),
  });

  if (itemsQuery.isPending) {
    return (
      <p
        aria-busy="true"
        className="flex items-center gap-2 py-4 text-sm text-muted-foreground"
      >
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        {t("workspace.quizLoading")}
      </p>
    );
  }
  if (itemsQuery.isError) {
    return (
      <div className="glass app-panel space-y-3 p-4">
        <p role="alert" className="text-sm">
          {t("workspace.quizLoadFailed")}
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
  if (items.length === 0) {
    return (
      <div className="glass app-panel p-5 text-center">
        <p className="text-sm text-muted-foreground">
          {t("workspace.quizEmpty")}
        </p>
      </div>
    );
  }

  const resultByItem = new Map(results.map((r) => [r.item_id, r]));
  const score = results.filter((r) => r.correct === true).length;
  const ungraded = results.filter((r) => r.correct === null).length;

  return (
    <div className="space-y-4">
      {actionError ? (
        <p role="alert" className="text-sm text-destructive-text">
          {actionError}
        </p>
      ) : null}

      {phase === "intro" ? (
        <div className="glass app-panel space-y-3 p-4">
          <p className="text-sm leading-relaxed">
            {t("workspace.quizIntroBody", { count: items.length })}
          </p>
          {attempts.length > 0 ? (
            <p className="text-sm text-muted-foreground">
              {t("workspace.quizLastScore", {
                correct: lastCorrect,
                total: items.length,
              })}
            </p>
          ) : null}
          <Button type="button" onClick={() => setPhase("taking")}>
            {t("workspace.quizStart")}
          </Button>
        </div>
      ) : null}

      {phase !== "intro" ? (
        <>
          {phase === "results" ? (
            <div className="glass app-panel space-y-1 p-4" aria-live="polite">
              <p className="text-lg font-semibold">
                {t("workspace.quizScore", {
                  correct: score,
                  total: items.length,
                })}
              </p>
              {ungraded > 0 ? (
                <p className="text-sm text-muted-foreground">
                  {t("workspace.quizUngradedNote", { count: ungraded })}
                </p>
              ) : null}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground" aria-live="polite">
              {t("workspace.quizAnswered", {
                answered: answeredCount,
                total: items.length,
              })}
            </p>
          )}

          <ol className="space-y-3">
            {items.map((item, index) => (
              <QuizQuestion
                key={item.id}
                item={item}
                index={index}
                total={items.length}
                phase={phase}
                choice={choices[item.id]}
                text={texts[item.id] ?? ""}
                result={resultByItem.get(item.id)}
                onChoice={(value) =>
                  setChoices((prev) => ({ ...prev, [item.id]: value }))
                }
                onText={(value) =>
                  setTexts((prev) => ({ ...prev, [item.id]: value }))
                }
                onOverride={(attemptId) => overrideMutation.mutate(attemptId)}
                overriding={overrideMutation.isPending}
                onOpenCitation={onOpenCitation}
              />
            ))}
          </ol>

          {phase === "taking" ? (
            <Button
              type="button"
              disabled={
                answeredCount < items.length || submitMutation.isPending
              }
              aria-busy={submitMutation.isPending}
              onClick={() => submitMutation.mutate()}
            >
              {submitMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : null}
              {submitMutation.isPending
                ? t("workspace.quizSubmitting")
                : t("workspace.quizSubmit")}
            </Button>
          ) : (
            <Button
              type="button"
              variant="secondary"
              onClick={() => {
                setChoices({});
                setTexts({});
                setResults([]);
                setPhase("taking");
              }}
            >
              <RotateCcw aria-hidden="true" />
              {t("workspace.quizRetake")}
            </Button>
          )}
        </>
      ) : null}

      <section aria-label={t("workspace.quizHistory")} className="space-y-2">
        <h3 className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
          {t("workspace.quizHistory")}
        </h3>
        {attempts.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t("workspace.quizHistoryEmpty")}
          </p>
        ) : (
          <ul className="space-y-1.5">
            {attempts.slice(0, 20).map((attempt) => {
              const item = items.find((i) => i.id === attempt.item_id);
              return (
                <li
                  key={attempt.id}
                  className="flex items-center gap-2 text-sm"
                >
                  {attempt.correct === true ? (
                    <Check
                      aria-hidden="true"
                      className="size-4 shrink-0 text-primary"
                    />
                  ) : attempt.correct === false ? (
                    <X
                      aria-hidden="true"
                      className="size-4 shrink-0 text-destructive-text"
                    />
                  ) : (
                    <span
                      aria-hidden="true"
                      className="size-4 shrink-0 text-center text-muted-foreground"
                    >
                      ?
                    </span>
                  )}
                  <span className="min-w-0 flex-1 truncate">
                    {item?.prompt ?? attempt.item_id}
                  </span>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {new Date(attempt.created_at).toLocaleDateString([], {
                      month: "short",
                      day: "numeric",
                    })}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </div>
  );
}

function QuizQuestion({
  item,
  index,
  total,
  phase,
  choice,
  text,
  result,
  onChoice,
  onText,
  onOverride,
  overriding,
  onOpenCitation,
}: {
  item: StudyItem;
  index: number;
  total: number;
  phase: "taking" | "results";
  choice?: number;
  text: string;
  result?: StudyAttempt;
  onChoice: (value: number) => void;
  onText: (value: string) => void;
  onOverride: (attemptId: string) => void;
  overriding: boolean;
  onOpenCitation: (citation: Citation) => void;
}) {
  const { t } = useTranslation();
  const done = phase === "results";
  return (
    <li className="glass app-panel space-y-3 p-4">
      <p className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
        {t("workspace.quizQuestion", { current: index + 1, total })}
      </p>
      <p className="font-medium leading-relaxed">{item.prompt}</p>

      {item.type === "multiple_choice" ? (
        <div role="radiogroup" aria-label={item.prompt} className="space-y-1.5">
          {item.choices.map((option, optionIndex) => {
            const selected = choice === optionIndex;
            const isCorrect = item.correct_index === optionIndex;
            return (
              <button
                key={optionIndex}
                type="button"
                role="radio"
                aria-checked={selected}
                disabled={done}
                onClick={() => onChoice(optionIndex)}
                className={cn(
                  "flex w-full items-center gap-2 rounded-xl border px-3 py-2.5 text-left text-sm transition-colors",
                  selected
                    ? "border-primary bg-secondary"
                    : "border-border hover:bg-muted",
                  done && isCorrect && "border-primary bg-secondary",
                  done &&
                    selected &&
                    !isCorrect &&
                    "border-destructive bg-destructive/10",
                )}
              >
                <span className="flex-1">{option}</span>
                {done && isCorrect ? (
                  <Check aria-hidden="true" className="size-4 shrink-0" />
                ) : done && selected ? (
                  <X aria-hidden="true" className="size-4 shrink-0" />
                ) : null}
              </button>
            );
          })}
        </div>
      ) : (
        <div>
          <label
            htmlFor={`quiz-answer-${item.id}`}
            className="text-xs font-semibold text-muted-foreground"
          >
            {t("workspace.quizShortAnswerLabel")}
          </label>
          <Input
            id={`quiz-answer-${item.id}`}
            value={text}
            disabled={done}
            maxLength={4000}
            placeholder={t("workspace.quizShortAnswerPlaceholder")}
            onChange={(event) => onText(event.target.value)}
            className="mt-1"
          />
        </div>
      )}

      {done && result ? (
        <div className="space-y-1.5 border-t border-border pt-3 text-sm">
          <p className="font-semibold">
            {result.correct === true
              ? t("workspace.quizCorrect")
              : result.correct === false
                ? t("workspace.quizIncorrect")
                : t("workspace.quizUngraded")}
            {result.overridden ? ` · ${t("workspace.quizOverridden")}` : ""}
          </p>
          {item.type === "short_answer" ? (
            <>
              <p className="text-muted-foreground">
                {t("workspace.quizYourAnswer", {
                  answer: result.answer_text,
                })}
              </p>
              <p className="text-muted-foreground">
                {t("workspace.quizExpectedAnswer", { answer: item.answer })}
              </p>
            </>
          ) : null}
          {result.grading_note ? <p>{result.grading_note}</p> : null}
          {item.explanation && item.explanation !== result.grading_note ? (
            <p>
              <strong>{t("workspace.quizExplanation")}:</strong>{" "}
              {item.explanation}
            </p>
          ) : null}
          {item.citations.length > 0 ? (
            <p className="flex flex-wrap gap-1">
              {item.citations.map((citation) => (
                <button
                  key={citation.n}
                  type="button"
                  className="citation-chip"
                  aria-label={t("workspace.citationLabel", {
                    n: citation.n,
                    title: citation.source_title,
                  })}
                  onClick={() => onOpenCitation(citation)}
                >
                  {citation.n}
                </button>
              ))}
            </p>
          ) : null}
          {item.type === "short_answer" &&
          result.correct !== true &&
          !result.overridden ? (
            <Button
              type="button"
              size="sm"
              variant="secondary"
              disabled={overriding}
              onClick={() => onOverride(result.id)}
            >
              {t("workspace.quizIWasRight")}
            </Button>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}
