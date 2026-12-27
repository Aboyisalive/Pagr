// SPDX-License-Identifier: AGPL-3.0-only
import {
  BrainCircuit,
  ChevronLeft,
  ChevronRight,
  Highlighter,
  Pause,
  Play,
  Quote,
  Sparkles,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

/*
 * Feature carousel — the section-04 slot from the Gemini Notebook
 * landing Col chose: one large showcase panel cycling through the
 * headline features, with a selectable feature list beside it,
 * arrows and dots. Auto-advances, pauses on hover/focus/touch and
 * under prefers-reduced-motion; arrow keys work when focused.
 */
const SLIDE_MS = 5200;

export function FeatureCarousel() {
  const { t } = useTranslation();
  const slides = [
    { icon: Quote, key: "cited" },
    { icon: Highlighter, key: "highlight" },
    { icon: Sparkles, key: "study" },
    { icon: BrainCircuit, key: "model" },
  ] as const;
  const [index, setIndex] = useState(0);
  const [paused, setPaused] = useState(false);
  const [reduced] = useState(
    () =>
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  const timer = useRef<number | undefined>(undefined);

  const go = useCallback(
    (next: number) => setIndex(((next % slides.length) + slides.length) % slides.length),
    [slides.length],
  );

  useEffect(() => {
    if (paused || reduced) return;
    timer.current = window.setTimeout(() => go(index + 1), SLIDE_MS);
    return () => window.clearTimeout(timer.current);
  }, [index, paused, reduced, go]);

  const active = slides[index];
  const ActiveIcon = active.icon;

  return (
    <div
      role="region"
      aria-roledescription="carousel"
      aria-label={t("landing.carousel.label")}
      className="glass-strong overflow-hidden rounded-3xl"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={() => setPaused(false)}
      onKeyDown={(e) => {
        if (e.key === "ArrowRight") go(index + 1);
        if (e.key === "ArrowLeft") go(index - 1);
      }}
    >
      <div className="grid md:grid-cols-[1fr_1.25fr]">
        {/* Feature list / tabs */}
        <div className="order-2 flex flex-col justify-center gap-2 p-5 sm:p-8 md:order-1">
          <p className="text-xs font-semibold uppercase tracking-[0.18em] text-muted-foreground">
            {t("landing.carousel.eyebrow")}
          </p>
          <div role="tablist" aria-label={t("landing.carousel.label")} className="mt-2 flex flex-col gap-2">
            {slides.map(({ icon: Icon, key }, i) => (
              <button
                key={key}
                role="tab"
                aria-selected={i === index}
                onClick={() => go(i)}
                className={cn(
                  "carousel-tab min-h-11 rounded-2xl px-4 py-3 text-left transition-colors",
                  i === index ? "glass text-foreground" : "text-muted-foreground hover:text-foreground",
                )}
              >
                <span className="flex items-center gap-2.5 font-semibold">
                  <Icon aria-hidden="true" className="size-5 shrink-0" />
                  {t(`landing.carousel.${key}Title`)}
                </span>
                {i === index && (
                  <span className="mt-1.5 block text-sm leading-relaxed text-muted-foreground">
                    {t(`landing.carousel.${key}Body`)}
                  </span>
                )}
                {i === index && !paused && !reduced && (
                  <span key={index} className="carousel-progress" aria-hidden="true" />
                )}
              </button>
            ))}
          </div>
          <div className="mt-3 flex items-center gap-2">
            <button
              type="button"
              aria-label={t("landing.carousel.prev")}
              onClick={() => go(index - 1)}
              className="glass inline-flex size-11 items-center justify-center rounded-full"
            >
              <ChevronLeft aria-hidden="true" className="size-5" />
            </button>
            <button
              type="button"
              aria-label={t("landing.carousel.next")}
              onClick={() => go(index + 1)}
              className="glass inline-flex size-11 items-center justify-center rounded-full"
            >
              <ChevronRight aria-hidden="true" className="size-5" />
            </button>
            <button
              type="button"
              aria-label={paused ? t("landing.carousel.play") : t("landing.carousel.pause")}
              onClick={() => setPaused((p) => !p)}
              className="glass inline-flex size-11 items-center justify-center rounded-full"
            >
              {paused ? <Play aria-hidden="true" className="size-5" /> : <Pause aria-hidden="true" className="size-5" />}
            </button>
            <div className="ml-2 flex gap-1.5" aria-hidden="true">
              {slides.map(({ key }, i) => (
                <span
                  key={key}
                  className={cn(
                    "h-1.5 rounded-full transition-all",
                    i === index ? "w-6 bg-primary" : "w-1.5 bg-muted-foreground/40",
                  )}
                />
              ))}
            </div>
          </div>
        </div>

        {/* Showcase panel */}
        <div className="carousel-stage order-1 md:order-2" aria-live="off">
          <div key={active.key} className="carousel-slide">
            <div className="glass mx-auto w-full max-w-md rounded-3xl p-6 text-left shadow-2xl">
              <ActiveIcon aria-hidden="true" className="size-8" />
              <p className="mt-4 text-xl font-bold leading-snug">
                {t(`landing.carousel.${active.key}PanelTitle`)}
              </p>
              <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
                {t(`landing.carousel.${active.key}PanelBody`)}{" "}
                {active.key === "cited" && (
                  <>
                    <span className="citation-chip">1</span> <span className="citation-chip">2</span>
                  </>
                )}
                {active.key === "highlight" && (
                  <mark className="highlight-mark">{t("landing.preview.noteHighlight")}</mark>
                )}
              </p>
              <div className="mt-5 flex flex-wrap gap-2">
                {[1, 2, 3].map((n) => (
                  <span key={n} className="glass rounded-full px-3 py-1.5 text-xs font-medium">
                    {t(`landing.carousel.${active.key}Chip${n}`)}
                  </span>
                ))}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
