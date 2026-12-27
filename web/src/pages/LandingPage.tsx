// SPDX-License-Identifier: AGPL-3.0-only
import {
  ArrowRight,
  BookOpenText,
  BrainCircuit,
  FileText,
  Highlighter,
  Link2,
  NotebookPen,
  Quote,
  ShieldCheck,
  Sparkles,
  Video,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { FeatureCarousel } from "@/components/FeatureCarousel";
import { FlipSection } from "@/components/FlipSection";
import { Logo } from "@/components/Logo";
import { SpotlightCard } from "@/components/SpotlightCard";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";

/*
 * Landing page. Structure follows the Gemini Notebook site Col chose
 * as the base (hero → product view → feature sections → how it works
 * → why → CTA), with the Raycast vibe he asked for: near-black crimson
 * background, refracted frosted glass panels over a crimson glow,
 * spotlight glow cards where cards live, and vertical page-flip
 * scroll reveals between sections. Adapted, not copied.
 */
export function LandingPage() {
  const { t } = useTranslation();

  const features = [
    { icon: Quote, title: t("landing.features.citedTitle"), body: t("landing.features.citedBody") },
    { icon: BrainCircuit, title: t("landing.features.modelTitle"), body: t("landing.features.modelBody") },
    { icon: Highlighter, title: t("landing.features.highlightTitle"), body: t("landing.features.highlightBody") },
    { icon: NotebookPen, title: t("landing.features.notesTitle"), body: t("landing.features.notesBody") },
    { icon: Sparkles, title: t("landing.features.studyTitle"), body: t("landing.features.studyBody") },
    { icon: ShieldCheck, title: t("landing.features.privateTitle"), body: t("landing.features.privateBody") },
  ];

  const steps = [
    { icon: FileText, title: t("landing.how.step1Title"), body: t("landing.how.step1Body") },
    { icon: BookOpenText, title: t("landing.how.step2Title"), body: t("landing.how.step2Body") },
    { icon: Sparkles, title: t("landing.how.step3Title"), body: t("landing.how.step3Body") },
  ];

  return (
    <div className="landing relative min-h-dvh overflow-x-clip">
      <div className="landing-glow" aria-hidden="true" />

      <header className="relative z-10 mx-auto flex w-full max-w-6xl items-center justify-between gap-3 px-4 py-5 sm:px-6">
        <Logo />
        <nav aria-label={t("landing.navLabel")} className="flex items-center gap-1.5 sm:gap-3">
          <a href="#features" className="hidden min-h-11 items-center px-2 text-sm text-muted-foreground hover:text-foreground sm:inline-flex">
            {t("landing.navFeatures")}
          </a>
          <a href="#how" className="hidden min-h-11 items-center px-2 text-sm text-muted-foreground hover:text-foreground sm:inline-flex">
            {t("landing.navHow")}
          </a>
          <ThemeToggle />
          <Button asChild variant="ghost" className="min-h-11">
            <Link to="/sign-in">{t("auth.signIn")}</Link>
          </Button>
          <Button asChild className="min-h-11">
            <Link to="/sign-up">{t("landing.ctaPrimary")}</Link>
          </Button>
        </nav>
      </header>

      <main className="relative z-10">
        {/* Hero — Gemini Notebook base: outcome headline, product view, action */}
        <section className="mx-auto w-full max-w-6xl px-4 pb-14 pt-10 text-center sm:px-6 sm:pt-16">
          <p className="glass mx-auto inline-flex items-center gap-2 rounded-full px-3.5 py-1.5 text-xs font-medium text-muted-foreground">
            <Sparkles aria-hidden="true" className="size-3.5" />
            {t("landing.eyebrow")}
          </p>
          <h1 className="mx-auto mt-6 max-w-3xl text-4xl font-bold leading-[1.05] tracking-tight sm:text-6xl">
            {t("landing.heroTitle")}
          </h1>
          <p className="mx-auto mt-5 max-w-2xl text-base leading-relaxed text-muted-foreground sm:text-lg">
            {t("landing.heroBody")}
          </p>
          <div className="mt-8 flex flex-col items-center justify-center gap-3 sm:flex-row">
            <Button asChild size="lg" className="min-h-12 w-full px-7 text-base sm:w-auto">
              <Link to="/sign-up">
                {t("landing.ctaPrimary")}
                <ArrowRight aria-hidden="true" />
              </Link>
            </Button>
            <Button asChild size="lg" variant="outline" className="glass min-h-12 w-full px-7 text-base sm:w-auto">
              <a href="#how">{t("landing.ctaSecondary")}</a>
            </Button>
          </div>
          <p className="mt-4 text-sm text-muted-foreground">{t("landing.heroNote")}</p>

          {/* Product view: sources / chat / notes glass workspace */}
          <div className="glass-strong mx-auto mt-12 max-w-5xl rounded-3xl p-3 text-left shadow-2xl sm:p-4" aria-label={t("landing.previewLabel")}>
            <div className="grid gap-3 md:grid-cols-[1fr_1.4fr_1fr]">
              <div className="glass rounded-2xl p-4">
                <h2 className="flex items-center gap-2 text-sm font-semibold">
                  <FileText aria-hidden="true" className="size-4" /> {t("landing.preview.sources")}
                </h2>
                <ul className="mt-3 space-y-2 text-sm text-muted-foreground">
                  <li className="rounded-lg bg-secondary/60 px-3 py-2">{t("landing.preview.source1")}</li>
                  <li className="flex items-center gap-2 rounded-lg bg-secondary/60 px-3 py-2">
                    <Video aria-hidden="true" className="size-4 shrink-0" /> {t("landing.preview.source2")}
                  </li>
                  <li className="flex items-center gap-2 rounded-lg bg-secondary/60 px-3 py-2">
                    <Link2 aria-hidden="true" className="size-4 shrink-0" /> {t("landing.preview.source3")}
                  </li>
                </ul>
              </div>
              <div className="glass rounded-2xl p-4">
                <h2 className="flex items-center gap-2 text-sm font-semibold">
                  <BookOpenText aria-hidden="true" className="size-4" /> {t("landing.preview.chat")}
                </h2>
                <p className="mt-3 rounded-lg bg-secondary/60 px-3 py-2 text-sm">{t("landing.preview.question")}</p>
                <p className="mt-3 text-sm leading-relaxed text-muted-foreground">
                  {t("landing.preview.answer")}{" "}
                  <span className="citation-chip">1</span> <span className="citation-chip">2</span>
                </p>
              </div>
              <div className="glass rounded-2xl p-4">
                <h2 className="flex items-center gap-2 text-sm font-semibold">
                  <NotebookPen aria-hidden="true" className="size-4" /> {t("landing.preview.notes")}
                </h2>
                <p className="mt-3 text-sm leading-relaxed text-muted-foreground">
                  <mark className="highlight-mark">{t("landing.preview.noteHighlight")}</mark>{" "}
                  {t("landing.preview.noteBody")}
                </p>
              </div>
            </div>
          </div>
        </section>

        {/* Features — spotlight glow cards */}
        <FlipSection id="features" className="mx-auto w-full max-w-6xl px-4 py-14 sm:px-6">
          <h2 className="max-w-2xl text-3xl font-bold tracking-tight sm:text-4xl">{t("landing.featuresTitle")}</h2>
          <p className="mt-3 max-w-2xl text-muted-foreground">{t("landing.featuresBody")}</p>
          <div className="mt-8 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {features.map(({ icon: Icon, title, body }) => (
              <SpotlightCard key={title} className="rounded-2xl p-5">
                <Icon aria-hidden="true" className="size-6" />
                <h3 className="mt-4 text-base font-semibold">{title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{body}</p>
              </SpotlightCard>
            ))}
          </div>
        </FlipSection>

        {/* Feature carousel — section 04 from the Gemini Notebook base */}
        <FlipSection className="mx-auto w-full max-w-6xl px-4 py-14 sm:px-6">
          <FeatureCarousel />
        </FlipSection>

        {/* How it works */}
        <FlipSection id="how" className="mx-auto w-full max-w-6xl px-4 py-14 sm:px-6">
          <div className="glass-strong rounded-3xl p-6 sm:p-10">
            <h2 className="text-3xl font-bold tracking-tight sm:text-4xl">{t("landing.howTitle")}</h2>
            <ol className="mt-8 grid gap-6 md:grid-cols-3">
              {steps.map(({ icon: Icon, title, body }, i) => (
                <li key={title}>
                  <span className="citation-chip" aria-hidden="true">{i + 1}</span>
                  <h3 className="mt-3 flex items-center gap-2 font-semibold">
                    <Icon aria-hidden="true" className="size-5" /> {title}
                  </h3>
                  <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{body}</p>
                </li>
              ))}
            </ol>
          </div>
        </FlipSection>

        {/* Why PaGR */}
        <FlipSection className="mx-auto w-full max-w-6xl px-4 py-14 sm:px-6">
          <div className="grid items-center gap-8 md:grid-cols-2">
            <div>
              <h2 className="text-3xl font-bold tracking-tight sm:text-4xl">{t("landing.whyTitle")}</h2>
              <p className="mt-4 leading-relaxed text-muted-foreground">{t("landing.whyBody")}</p>
              <p className="mt-4 leading-relaxed text-muted-foreground">{t("landing.whyBody2")}</p>
            </div>
            <SpotlightCard className="rounded-3xl p-6">
              <img src="/logo-icon.png" alt="" aria-hidden="true" width={72} height={72} className="size-[72px] rounded-2xl object-cover" />
              <p className="mt-5 text-lg font-semibold leading-snug">{t("landing.whyCardTitle")}</p>
              <p className="mt-2 text-sm leading-relaxed text-muted-foreground">{t("landing.whyCardBody")}</p>
            </SpotlightCard>
          </div>
        </FlipSection>

        {/* CTA */}
        <FlipSection className="mx-auto w-full max-w-6xl px-4 pb-20 pt-6 sm:px-6">
          <div className="glass-strong rounded-3xl px-6 py-12 text-center sm:px-10">
            <h2 className="mx-auto max-w-2xl text-3xl font-bold tracking-tight sm:text-4xl">{t("landing.ctaTitle")}</h2>
            <p className="mx-auto mt-3 max-w-xl text-muted-foreground">{t("landing.ctaBody")}</p>
            <Button asChild size="lg" className="mt-7 min-h-12 px-8 text-base">
              <Link to="/sign-up">
                {t("landing.ctaPrimary")} <ArrowRight aria-hidden="true" />
              </Link>
            </Button>
          </div>
        </FlipSection>
      </main>

      <footer className="relative z-10 border-t border-border/60">
        <div className="mx-auto flex w-full max-w-6xl flex-col items-center justify-between gap-3 px-4 py-6 text-sm text-muted-foreground sm:flex-row sm:px-6">
          <Logo />
          <p>{t("landing.footerNote")}</p>
        </div>
      </footer>
    </div>
  );
}
