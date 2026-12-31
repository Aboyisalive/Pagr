// SPDX-License-Identifier: AGPL-3.0-only
import {
  BookOpenText,
  FileText,
  Highlighter,
  Link2,
  NotebookPen,
  Sparkles,
  Video,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

/*
 * Pinned product tour: the section is tall, its stage sticks, and
 * scroll progress walks through four steps — add sources, ask,
 * verify citations, study and save. Steps are also buttons that
 * scroll to their slice. Panel content is real text, not an image.
 *
 * Mobile (<lg) stacks the steps above the panel inside the sticky
 * stage, so the whole stack is compacted to fit one phone viewport
 * (measured 910px tall at 390x844 before: the panel bottom and its
 * progress dots sat below the fold, under the floating ask pill,
 * and the title under the sticky header). Desktop keeps the roomy
 * two-column sizing.
 */
export function PinnedTour() {
  const { t } = useTranslation();
  const sectionRef = useRef<HTMLElement>(null);
  const [step, setStep] = useState(0);

  const steps = [
    { title: t("landing.tour.step1Title"), body: t("landing.tour.step1Body") },
    { title: t("landing.tour.step2Title"), body: t("landing.tour.step2Body") },
    { title: t("landing.tour.step3Title"), body: t("landing.tour.step3Body") },
    { title: t("landing.tour.step4Title"), body: t("landing.tour.step4Body") },
  ];

  useEffect(() => {
    let raf = 0;
    const onScroll = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        const el = sectionRef.current;
        if (!el) return;
        const rect = el.getBoundingClientRect();
        const total = rect.height - window.innerHeight;
        const progress =
          total > 0 ? Math.min(1, Math.max(0, -rect.top / total)) : 0;
        setStep(
          Math.min(steps.length - 1, Math.floor(progress * steps.length)),
        );
      });
    };
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("scroll", onScroll);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const goTo = (index: number) => {
    const el = sectionRef.current;
    if (!el) return;
    const total = el.offsetHeight - window.innerHeight;
    const top = el.offsetTop + (total * (index + 0.5)) / steps.length;
    window.scrollTo({ top, behavior: "smooth" });
  };

  return (
    <section
      ref={sectionRef}
      id="how"
      className="relative"
      style={{ height: "340vh" }}
    >
      <div className="sticky top-0 flex min-h-dvh items-center">
        <div className="mx-auto grid w-full max-w-6xl items-center gap-4 px-4 py-6 sm:px-6 lg:grid-cols-[1fr_1.25fr] lg:gap-10 lg:py-16">
          <div className="min-w-0">
            <h2 className="text-2xl font-bold tracking-tight sm:text-4xl lg:text-5xl">
              {t("landing.tour.title")}
            </h2>
            <ol className="mt-3 space-y-1.5 lg:mt-8 lg:space-y-2">
              {steps.map((s, i) => (
                <li key={s.title}>
                  <button
                    type="button"
                    onClick={() => goTo(i)}
                    aria-current={step === i ? "step" : undefined}
                    className={`w-full rounded-2xl border px-3.5 py-2.5 text-left transition-all duration-500 lg:px-4 lg:py-3.5 ${
                      step === i
                        ? "glass-strong border-border opacity-100"
                        : "border-transparent opacity-45 hover:opacity-80"
                    }`}
                  >
                    <span className="flex items-baseline gap-3">
                      <span className="font-mono text-xs text-primary">
                        0{i + 1}
                      </span>
                      <span className="min-w-0 font-semibold">{s.title}</span>
                    </span>
                    {step === i && (
                      <span className="mt-1 block pl-9 text-sm text-muted-foreground lg:mt-1.5">
                        {s.body}
                      </span>
                    )}
                  </button>
                </li>
              ))}
            </ol>
          </div>

          <div
            className="glass-strong relative min-h-[15rem] min-w-0 overflow-hidden rounded-3xl px-4 pb-10 pt-4 sm:min-h-[18rem] sm:px-6 sm:pb-12 sm:pt-6 lg:min-h-[22rem] lg:p-7"
            aria-live="off"
          >
            {step === 0 && (
              <div key="s0" className="tour-panel">
                <h3 className="flex items-center gap-2 font-semibold">
                  <FileText className="size-5 text-primary" />{" "}
                  {t("landing.preview.sources")}
                </h3>
                <ul className="mt-3 space-y-2 text-sm lg:mt-5 lg:space-y-3">
                  <li className="glass flex items-center gap-3 rounded-xl px-3 py-2.5 lg:px-4 lg:py-3.5">
                    <FileText className="size-4 shrink-0" />{" "}
                    {t("landing.preview.source1")}
                    <span className="ml-auto shrink-0 font-mono text-xs text-muted-foreground">
                      {t("landing.tour.ready")}
                    </span>
                  </li>
                  <li className="glass flex items-center gap-3 rounded-xl px-3 py-2.5 lg:px-4 lg:py-3.5">
                    <Video className="size-4 shrink-0" />{" "}
                    {t("landing.preview.source2")}
                    <span className="ml-auto shrink-0 font-mono text-xs text-muted-foreground">
                      {t("landing.tour.ready")}
                    </span>
                  </li>
                  <li className="glass flex items-center gap-3 rounded-xl px-3 py-2.5 lg:px-4 lg:py-3.5">
                    <Link2 className="size-4 shrink-0" />{" "}
                    {t("landing.preview.source3")}
                    <span className="ml-auto shrink-0 font-mono text-xs text-muted-foreground">
                      {t("landing.tour.ready")}
                    </span>
                  </li>
                </ul>
              </div>
            )}
            {step === 1 && (
              <div key="s1" className="tour-panel">
                <h3 className="flex items-center gap-2 font-semibold">
                  <BookOpenText className="size-5 text-primary" />{" "}
                  {t("landing.preview.chat")}
                </h3>
                <p className="mt-3 rounded-xl bg-secondary/70 px-3.5 py-2.5 font-medium lg:mt-5 lg:px-4 lg:py-3.5">
                  {t("landing.preview.question")}
                </p>
                <p className="mt-3 leading-relaxed text-muted-foreground lg:mt-4">
                  {t("landing.preview.answer")}{" "}
                  <span className="citation-chip">1</span>{" "}
                  <span className="citation-chip">2</span>
                </p>
                <p className="mt-3 font-mono text-xs text-muted-foreground lg:mt-5">
                  {t("landing.ask.log3")}
                </p>
              </div>
            )}
            {step === 2 && (
              <div key="s2" className="tour-panel">
                <h3 className="flex items-center gap-2 font-semibold">
                  <Highlighter className="size-5 text-primary" />{" "}
                  {t("landing.tour.verifyTitle")}
                </h3>
                <p className="mt-3 leading-relaxed text-muted-foreground lg:mt-5">
                  {t("landing.tour.verifyBefore")}{" "}
                  <mark className="highlight-mark">
                    {t("landing.preview.noteHighlight")}
                  </mark>{" "}
                  {t("landing.tour.verifyAfter")}
                </p>
                <p className="mt-3 inline-flex rounded-full border border-border bg-secondary/70 px-3 py-1.5 font-mono text-xs lg:mt-5">
                  {t("landing.carousel.citedChip1")}
                </p>
              </div>
            )}
            {step === 3 && (
              <div key="s3" className="tour-panel">
                <h3 className="flex items-center gap-2 font-semibold">
                  <NotebookPen className="size-5 text-primary" />{" "}
                  {t("landing.preview.notes")}
                </h3>
                <p className="mt-3 leading-relaxed text-muted-foreground lg:mt-5">
                  <mark className="highlight-mark">
                    {t("landing.preview.noteHighlight")}
                  </mark>
                </p>
                <div className="mt-3 flex flex-wrap gap-2 lg:mt-5">
                  {[
                    t("landing.carousel.studyChip1"),
                    t("landing.carousel.studyChip2"),
                    t("landing.carousel.studyChip3"),
                  ].map((chip) => (
                    <span
                      key={chip}
                      className="inline-flex items-center gap-1.5 rounded-full bg-primary px-3.5 py-1.5 text-sm font-semibold text-primary-foreground"
                    >
                      <Sparkles className="size-3.5" /> {chip}
                    </span>
                  ))}
                </div>
              </div>
            )}
            <div
              className="absolute bottom-4 left-4 right-4 flex gap-1.5 sm:bottom-5 sm:left-5 sm:right-5"
              aria-hidden="true"
            >
              {steps.map((s, i) => (
                <span
                  key={s.title}
                  className={`h-1 flex-1 rounded-full transition-colors duration-500 ${i <= step ? "bg-primary" : "bg-border"}`}
                />
              ))}
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
