// SPDX-License-Identifier: AGPL-3.0-only
import {
  ArrowRight,
  BrainCircuit,
  ChevronDown,
  GraduationCap,
  Highlighter,
  Microscope,
  NotebookPen,
  Quote,
  ShieldCheck,
  Sparkles,
  Users,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { FeatureCarousel } from "@/components/FeatureCarousel";
import { AskReplay } from "@/components/landing/AskReplay";
import { PinnedTour } from "@/components/landing/PinnedTour";
import { SourceRing } from "@/components/landing/SourceRing";
import { TunnelCanvas } from "@/components/landing/TunnelCanvas";
import { Logo } from "@/components/Logo";
import { SpotlightCard } from "@/components/SpotlightCard";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";

/*
 * Landing page, Celer-template direction recreated as an original
 * implementation in PaGR's crimson scheme and study content: a
 * three.js light tunnel warping on scroll, an Ask bar replaying a
 * request through its stages, a pinned product tour, an editorial
 * word reveal, spotlight cards, a sources/models ring handing into
 * a strip, control cards, honest pricing, FAQ and a status-strip
 * footer. Light warm paper and near-black dark variants. The
 * previous minimal landing is snapshotted at tag
 * landing-minimal-2026-12-27.
 */
export function LandingPage() {
  const { t } = useTranslation();
  const [showPill, setShowPill] = useState(false);

  useEffect(() => {
    const onScroll = () => setShowPill(window.scrollY > 720);
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, []);

  const features = [
    {
      icon: Quote,
      title: t("landing.features.citedTitle"),
      body: t("landing.features.citedBody"),
    },
    {
      icon: BrainCircuit,
      title: t("landing.features.modelTitle"),
      body: t("landing.features.modelBody"),
    },
    {
      icon: Highlighter,
      title: t("landing.features.highlightTitle"),
      body: t("landing.features.highlightBody"),
    },
    {
      icon: NotebookPen,
      title: t("landing.features.notesTitle"),
      body: t("landing.features.notesBody"),
    },
    {
      icon: Sparkles,
      title: t("landing.features.studyTitle"),
      body: t("landing.features.studyBody"),
    },
    {
      icon: ShieldCheck,
      title: t("landing.features.privateTitle"),
      body: t("landing.features.privateBody"),
    },
  ];

  const stats = [
    {
      value: t("landing.stats.citedValue"),
      label: t("landing.stats.citedLabel"),
    },
    {
      value: t("landing.stats.meterValue"),
      label: t("landing.stats.meterLabel"),
    },
    {
      value: t("landing.stats.pathsValue"),
      label: t("landing.stats.pathsLabel"),
    },
    {
      value: t("landing.stats.openValue"),
      label: t("landing.stats.openLabel"),
    },
  ];

  const useCases = [
    {
      icon: GraduationCap,
      title: t("landing.useCases.studentTitle"),
      body: t("landing.useCases.studentBody"),
    },
    {
      icon: Microscope,
      title: t("landing.useCases.researcherTitle"),
      body: t("landing.useCases.researcherBody"),
    },
    {
      icon: Users,
      title: t("landing.useCases.teamTitle"),
      body: t("landing.useCases.teamBody"),
    },
  ];

  const control = [
    {
      title: t("landing.control.modelTitle"),
      body: t("landing.control.modelBody"),
    },
    {
      title: t("landing.control.dataTitle"),
      body: t("landing.control.dataBody"),
    },
    {
      title: t("landing.control.highlightTitle"),
      body: t("landing.control.highlightBody"),
    },
    {
      title: t("landing.control.openTitle"),
      body: t("landing.control.openBody"),
    },
  ];

  const pricing = [
    {
      title: t("landing.pricing.freeTitle"),
      price: t("landing.pricing.freePrice"),
      body: t("landing.pricing.freeBody"),
    },
    {
      title: t("landing.pricing.byoTitle"),
      price: t("landing.pricing.byoPrice"),
      body: t("landing.pricing.byoBody"),
    },
    {
      title: t("landing.pricing.hostTitle"),
      price: t("landing.pricing.hostPrice"),
      body: t("landing.pricing.hostBody"),
    },
  ];

  const faq = [
    { q: t("landing.faq.q1"), a: t("landing.faq.a1") },
    { q: t("landing.faq.q2"), a: t("landing.faq.a2") },
    { q: t("landing.faq.q3"), a: t("landing.faq.a3") },
    { q: t("landing.faq.q4"), a: t("landing.faq.a4") },
  ];

  return (
    <div className="landing relative min-h-dvh overflow-x-clip">
      <div className="landing-glow" aria-hidden="true" />
      <TunnelCanvas />

      <header className="sticky top-3 z-30 mx-auto w-[calc(100%-2rem)] max-w-6xl sm:top-4">
        <div className="glass-strong flex items-center justify-between gap-2 rounded-full py-2 pl-3 pr-1.5 sm:gap-3 sm:pl-5 sm:pr-2">
          <a
            href="/"
            aria-label={t("landing.backToTop")}
            className="inline-flex min-h-11 shrink-0 items-center rounded-full"
            onClick={(event) => {
              event.preventDefault();
              window.history.replaceState(
                null,
                "",
                window.location.pathname + window.location.search,
              );
              const reduced =
                typeof window.matchMedia === "function" &&
                window.matchMedia("(prefers-reduced-motion: reduce)").matches;
              window.scrollTo({
                top: 0,
                behavior: reduced ? "auto" : "smooth",
              });
            }}
          >
            <img
              src="/logo-icon.png"
              alt=""
              width={299}
              height={319}
              className="h-8 w-auto shrink-0 rounded-md object-contain sm:hidden"
            />
            <Logo className="hidden sm:inline-flex" />
          </a>
          <nav
            aria-label={t("landing.navLabel")}
            className="flex items-center gap-1.5 sm:gap-3"
          >
            <a
              href="#features"
              className="hidden min-h-11 items-center px-2 text-sm text-muted-foreground hover:text-foreground md:inline-flex"
            >
              {t("landing.navFeatures")}
            </a>
            <a
              href="#how"
              className="hidden min-h-11 items-center px-2 text-sm text-muted-foreground hover:text-foreground md:inline-flex"
            >
              {t("landing.navHow")}
            </a>
            <ThemeToggle />
            <Button asChild variant="ghost" className="min-h-9 rounded-full px-2.5 text-[13px] sm:min-h-11 sm:px-4 sm:text-sm">
              <Link to="/sign-in">{t("auth.signIn")}</Link>
            </Button>
            <Button asChild className="min-h-9 rounded-full px-3 text-[13px] sm:min-h-11 sm:px-4 sm:text-sm">
              <Link to="/sign-up">{t("landing.ctaPrimary")}</Link>
            </Button>
          </nav>
        </div>
      </header>
      {/* Spacer keeps the hero where it was; the button itself is
          fixed below the sticky header (same right edge as the
          max-w-6xl bar) so it stays put on scroll without ever
          overlapping the header or the bottom ask pill. */}
      <div aria-hidden="true" className="h-11" />
      <a
        href="https://github.com/Aboyisalive/Pagr"
        target="_blank"
        rel="noreferrer"
        className="glass-strong github-pin fixed shadow-lg right-[max(1rem,calc((100vw-72rem)/2))] top-20 z-30 inline-flex min-h-9 items-center gap-1.5 rounded-full px-3 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground sm:top-[5.25rem]"
      >
        <GitHubMark />
        {t("landing.sourceCode")}
      </a>

      <main className="relative z-10">
        {/* Hero: huge headline, serif accent, Ask bar replay */}
        <section className="mx-auto w-full max-w-6xl px-4 pb-16 pt-16 text-center sm:px-6 sm:pt-24">
          <p className="glass inline-flex rounded-full px-4 py-1.5 text-xs font-semibold uppercase tracking-[0.18em] text-muted-foreground">
            {t("landing.eyebrowPill")}
          </p>
          <h1 className="mx-auto mt-7 max-w-4xl text-5xl font-bold leading-[0.98] tracking-tight sm:text-7xl lg:text-8xl">
            {t("landing.heroTitlePre")}{" "}
            <em className="serif-accent text-primary">
              {t("landing.heroTitleAccent")}
            </em>
          </h1>
          <p className="mx-auto mt-6 max-w-2xl text-base leading-relaxed text-muted-foreground sm:text-lg">
            {t("landing.heroBody")}
          </p>
          <AskReplay />
          <div className="mt-9 flex flex-col items-center justify-center gap-3 sm:flex-row">
            <Button
              asChild
              size="lg"
              className="min-h-12 w-full rounded-full px-7 text-base sm:w-auto"
            >
              <Link to="/sign-up">
                {t("landing.ctaPrimary")}
                <ArrowRight aria-hidden="true" />
              </Link>
            </Button>
            <Button
              asChild
              size="lg"
              variant="outline"
              className="glass min-h-12 w-full rounded-full px-7 text-base sm:w-auto"
            >
              <a href="#how">{t("landing.ctaSecondary")}</a>
            </Button>
          </div>

          <dl className="mx-auto mt-16 grid max-w-4xl grid-cols-2 gap-px overflow-hidden rounded-3xl border border-border bg-border lg:grid-cols-4">
            {stats.map(({ value, label }) => (
              <div key={label} className="glass flex flex-col px-4 py-6">
                <dt className="order-2 mt-1 block text-xs font-medium uppercase tracking-wider text-muted-foreground">
                  {label}
                </dt>
                <dd className="order-1 text-3xl font-bold tracking-tight">
                  {value}
                </dd>
              </div>
            ))}
          </dl>
        </section>

        {/* Pinned product tour */}
        <PinnedTour />

        {/* Editorial word reveal */}
        <EditorialStatement text={t("landing.statement")} />

        {/* Features — spotlight glow cards */}
        <section
          id="features"
          className="mx-auto w-full max-w-6xl px-4 py-20 sm:px-6 sm:py-24"
        >
          <h2 className="max-w-2xl text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.featuresTitle")}
          </h2>
          <div className="mt-10 grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
            {features.map(({ icon: Icon, title, body }) => (
              <SpotlightCard key={title} className="rounded-3xl p-6">
                <Icon aria-hidden="true" className="size-6 text-primary" />
                <h3 className="mt-4 text-base font-semibold">{title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
                  {body}
                </p>
              </SpotlightCard>
            ))}
          </div>
        </section>

        {/* Feature carousel */}
        <section className="mx-auto w-full max-w-6xl px-4 py-10 sm:px-6">
          <FeatureCarousel />
        </section>

        {/* Use cases */}
        <section className="mx-auto w-full max-w-6xl px-4 py-20 sm:px-6 sm:py-24">
          <h2 className="text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.useCasesTitle")}
          </h2>
          <div className="mt-10 grid gap-5 md:grid-cols-3">
            {useCases.map(({ icon: Icon, title, body }) => (
              <SpotlightCard key={title} className="rounded-3xl p-7">
                <Icon aria-hidden="true" className="size-7 text-primary" />
                <h3 className="mt-5 text-lg font-semibold">{title}</h3>
                <p className="mt-2 leading-relaxed text-muted-foreground">
                  {body}
                </p>
              </SpotlightCard>
            ))}
          </div>
        </section>

        {/* Sources / models ring into strip */}
        <section className="mx-auto w-full max-w-6xl px-4 py-20 text-center sm:px-6 sm:py-24">
          <h2 className="text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.ringTitle")}
          </h2>
          <p className="mx-auto mt-4 max-w-xl text-muted-foreground">
            {t("landing.ringBody")}
          </p>
          <div className="mt-12">
            <SourceRing />
          </div>
        </section>

        {/* Control cards */}
        <section className="mx-auto w-full max-w-6xl px-4 py-20 sm:px-6 sm:py-24">
          <h2 className="text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.controlTitle")}
          </h2>
          <div className="mt-10 grid gap-5 sm:grid-cols-2">
            {control.map(({ title, body }) => (
              <SpotlightCard key={title} className="rounded-3xl p-7">
                <ShieldCheck
                  aria-hidden="true"
                  className="size-6 text-primary"
                />
                <h3 className="mt-4 font-semibold">{title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
                  {body}
                </p>
              </SpotlightCard>
            ))}
          </div>
        </section>

        {/* Pricing */}
        <section className="mx-auto w-full max-w-6xl px-4 py-20 sm:px-6 sm:py-24">
          <h2 className="text-center text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.pricingTitle")}
          </h2>
          <div className="mt-10 grid gap-5 md:grid-cols-3">
            {pricing.map(({ title, price, body }, i) => (
              <SpotlightCard
                key={title}
                className={`rounded-3xl p-7 ${i === 1 ? "ring-2 ring-primary" : ""}`}
              >
                <h3 className="text-sm font-semibold uppercase tracking-wider text-muted-foreground">
                  {title}
                </h3>
                <p className="mt-3 text-3xl font-bold tracking-tight">
                  {price}
                </p>
                <p className="mt-3 text-sm leading-relaxed text-muted-foreground">
                  {body}
                </p>
              </SpotlightCard>
            ))}
          </div>
        </section>

        {/* FAQ */}
        <section className="mx-auto w-full max-w-3xl px-4 py-20 sm:px-6 sm:py-24">
          <h2 className="text-center text-3xl font-bold tracking-tight sm:text-5xl">
            {t("landing.faqTitle")}
          </h2>
          <div className="mt-10 space-y-3">
            {faq.map(({ q, a }) => (
              <details key={q} className="glass group rounded-2xl px-5 py-4">
                <summary className="flex min-h-11 cursor-pointer list-none items-center justify-between gap-3 font-semibold [&::-webkit-details-marker]:hidden">
                  {q}
                  <ChevronDown
                    aria-hidden="true"
                    className="size-5 shrink-0 transition-transform group-open:rotate-180"
                  />
                </summary>
                <p className="pb-2 pt-1 leading-relaxed text-muted-foreground">
                  {a}
                </p>
              </details>
            ))}
          </div>
        </section>

        {/* Final CTA */}
        <section className="mx-auto w-full max-w-6xl px-4 pb-24 pt-6 sm:px-6">
          <div className="glass-strong rounded-[2rem] px-6 py-16 text-center sm:px-10">
            <img
              src="/logo-icon.png"
              alt=""
              aria-hidden="true"
              width={72}
              height={72}
              className="mx-auto size-[72px] rounded-2xl object-cover"
            />
            <h2 className="mx-auto mt-6 max-w-2xl text-3xl font-bold tracking-tight sm:text-5xl">
              {t("landing.ctaTitle")}
            </h2>
            <Button
              asChild
              size="lg"
              className="mt-8 min-h-12 rounded-full px-8 text-base"
            >
              <Link to="/sign-up">
                {t("landing.ctaPrimary")} <ArrowRight aria-hidden="true" />
              </Link>
            </Button>
            <div className="mt-4">
              <a
                href="https://github.com/Aboyisalive/Pagr"
                target="_blank"
                rel="noreferrer"
                className="glass inline-flex min-h-9 items-center gap-1.5 rounded-full px-3 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
              >
                <GitHubMark />
                {t("landing.sourceCode")}
              </a>
            </div>
          </div>
        </section>
      </main>

      <footer className="relative z-10 border-t border-border/60 pb-24">
        <div className="mx-auto flex w-full max-w-6xl flex-col items-center justify-between gap-3 px-4 py-6 text-sm text-muted-foreground sm:flex-row sm:px-6">
          <Logo />
          <p>{t("landing.footerNote")}</p>
          <nav aria-label="Legal" className="flex gap-4">
            <Link className="underline" to="/terms">
              Terms
            </Link>
            <Link className="underline" to="/privacy">
              Privacy
            </Link>
          </nav>
        </div>
        <div className="border-t border-border/60">
          <p className="mx-auto flex w-full max-w-6xl items-center gap-2 px-4 py-3 font-mono text-xs text-muted-foreground sm:px-6">
            <span
              className="size-2 rounded-full bg-primary"
              aria-hidden="true"
            />
            {t("landing.statusStrip")}
          </p>
        </div>
      </footer>

      {/* Sticky ask pill */}
      {showPill && (
        <Link
          to="/sign-up"
          className="ask-pill glass-strong fixed bottom-5 left-1/2 z-40 flex min-h-12 -translate-x-1/2 items-center gap-2 whitespace-nowrap rounded-full py-2 pl-5 pr-2 font-semibold shadow-2xl"
        >
          {t("landing.ask.pill")}
          <span className="flex size-9 items-center justify-center rounded-full bg-primary text-primary-foreground">
            <ArrowRight aria-hidden="true" className="size-4" />
          </span>
        </Link>
      )}
    </div>
  );
}

/* Editorial statement whose words light up as it scrolls through. */
function EditorialStatement({ text }: { text: string }) {
  const ref = useRef<HTMLElement>(null);
  const [progress, setProgress] = useState(0);
  const words = text.split(" ");

  useEffect(() => {
    // Ease toward the scroll target each frame so words light up
    // smoothly instead of stepping with wheel ticks.
    let raf = 0;
    let current = 0;
    const reduced =
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const tick = () => {
      const el = ref.current;
      if (el) {
        const rect = el.getBoundingClientRect();
        const p =
          (window.innerHeight * 0.85 - rect.top) / (window.innerHeight * 0.7);
        const target = Math.min(1, Math.max(0, p));
        current = reduced ? target : current + (target - current) * 0.09;
        if (Math.abs(target - current) < 0.001) current = target;
        setProgress((prev) =>
          Math.abs(prev - current) > 0.0005 ? current : prev,
        );
      }
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, []);

  return (
    <section
      ref={ref}
      className="mx-auto w-full max-w-5xl px-4 py-24 sm:px-6 sm:py-32"
    >
      <p className="text-3xl font-bold leading-snug tracking-tight sm:text-5xl">
        {words.map((word, i) => (
          <span
            key={`${word}-${i}`}
            className="transition-opacity duration-500 ease-out"
            style={{ opacity: progress * words.length > i ? 1 : 0.16 }}
          >
            {word}{" "}
          </span>
        ))}
      </p>
    </section>
  );
}

/* GitHub mark (lucide no longer ships brand icons). */
function GitHubMark() {
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      className="size-3.5 fill-current"
    >
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z" />
    </svg>
  );
}
