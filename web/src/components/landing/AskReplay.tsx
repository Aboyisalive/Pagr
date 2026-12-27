// SPDX-License-Identifier: AGPL-3.0-only
import {
  Check,
  FileText,
  Link2,
  LoaderCircle,
  NotebookPen,
  Sparkles,
  Video,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

/*
 * Ask bar replay: a question types itself, then the request "runs"
 * through four stages with mono log lines, holds, and cycles to the
 * next question. Decorative — the same story is told in real text by
 * the tour below — so it is hidden from assistive tech, with a static
 * completed state under prefers-reduced-motion.
 */
export function AskReplay() {
  const { t } = useTranslation();
  const questions = [
    t("landing.ask.q1"),
    t("landing.ask.q2"),
    t("landing.ask.q3"),
  ];
  const stages = [
    t("landing.ask.stage1"),
    t("landing.ask.stage2"),
    t("landing.ask.stage3"),
    t("landing.ask.stage4"),
  ];
  const logs = [
    t("landing.ask.log1"),
    t("landing.ask.log2"),
    t("landing.ask.log3"),
    t("landing.ask.log4"),
  ];
  const chips = [
    { icon: FileText, label: t("landing.ask.chipPdf") },
    { icon: Video, label: t("landing.ask.chipLecture") },
    { icon: Link2, label: t("landing.ask.chipLink") },
    { icon: NotebookPen, label: t("landing.ask.chipNotes") },
  ];

  const [reduced] = useState(
    () =>
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  const [questionIndex, setQuestionIndex] = useState(0);
  const [typed, setTyped] = useState(reduced ? questions[0].length : 0);
  const [stage, setStage] = useState(reduced ? stages.length : -1);

  useEffect(() => {
    if (reduced) return;
    const question = questions[questionIndex];
    let timer: number;
    if (typed < question.length) {
      timer = window.setTimeout(() => setTyped(typed + 1), 42);
    } else if (stage < stages.length) {
      timer = window.setTimeout(
        () => setStage(stage + 1),
        stage === -1 ? 450 : 780,
      );
    } else {
      timer = window.setTimeout(() => {
        setQuestionIndex((questionIndex + 1) % questions.length);
        setTyped(0);
        setStage(-1);
      }, 2600);
    }
    return () => window.clearTimeout(timer);
    // questions/stages are stable per locale render; cycle on state only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [typed, stage, questionIndex, reduced]);

  const question = questions[questionIndex];

  return (
    <div
      className="glass-strong mx-auto mt-12 max-w-3xl rounded-3xl p-4 text-left sm:p-5"
      aria-hidden="true"
    >
      <div className="flex items-center gap-3 rounded-2xl border border-border bg-background/60 px-4 py-3.5">
        <Sparkles className="size-5 shrink-0 text-primary" />
        <p className="min-h-6 flex-1 truncate text-base font-medium sm:text-lg">
          {question.slice(0, typed)}
          <span className="ask-caret" />
        </p>
        <span className="hidden shrink-0 rounded-full bg-primary px-3.5 py-1.5 text-sm font-semibold text-primary-foreground sm:block">
          {t("landing.ask.button")}
        </span>
      </div>

      <div className="mt-3 flex flex-wrap gap-2">
        {chips.map(({ icon: Icon, label }) => (
          <span
            key={label}
            className="inline-flex items-center gap-1.5 rounded-full border border-border bg-secondary/70 px-3 py-1.5 text-xs font-medium text-muted-foreground"
          >
            <Icon className="size-3.5" /> {label}
          </span>
        ))}
      </div>

      <ol className="mt-4 grid gap-2 sm:grid-cols-4">
        {stages.map((label, i) => {
          const done = stage > i;
          const active = stage === i;
          return (
            <li
              key={label}
              className={`rounded-xl border px-3 py-2.5 transition-opacity duration-500 ${
                done || active
                  ? "border-border bg-secondary/60 opacity-100"
                  : "border-transparent opacity-35"
              }`}
            >
              <span className="flex items-center gap-1.5 text-xs font-semibold">
                {done ? (
                  <Check className="size-3.5 text-primary" />
                ) : active ? (
                  <LoaderCircle className="size-3.5 animate-spin text-primary" />
                ) : (
                  <span className="size-3.5 rounded-full border border-border" />
                )}
                {label}
              </span>
              <span className="mt-1 block truncate font-mono text-[11px] text-muted-foreground">
                {done || active ? logs[i] : "…"}
              </span>
            </li>
          );
        })}
      </ol>
    </div>
  );
}
