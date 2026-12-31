// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { Logo } from "@/components/Logo";
import { Button } from "@/components/ui/button";

/**
 * Catch-all 404 (Phase 0.8): unknown routes used to redirect to the
 * landing page, which hid broken links and confused signed-in users
 * who typed a bad notebook URL. A real page says so plainly and
 * offers both ways back in.
 */
export function NotFoundPage() {
  const { t } = useTranslation();
  return (
    <main className="app-shell flex min-h-dvh flex-col items-center justify-center gap-4 px-4 py-10 text-center">
      <Logo />
      <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
        {t("notFound.title")}
      </h1>
      <p className="max-w-md text-sm text-muted-foreground">
        {t("notFound.body")}
      </p>
      <nav
        aria-label={t("notFound.title")}
        className="flex flex-wrap items-center justify-center gap-2"
      >
        <Button asChild>
          <Link to="/app">{t("notFound.notebooks")}</Link>
        </Button>
        <Button asChild variant="outline">
          <Link to="/">{t("notFound.home")}</Link>
        </Button>
      </nav>
    </main>
  );
}
