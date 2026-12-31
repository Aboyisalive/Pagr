// SPDX-License-Identifier: AGPL-3.0-only
import { ShieldCheck, Sparkles } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { FloatingHeader } from "@/components/app/FloatingHeader";
import { AccountSettings } from "@/features/account/AccountSettings";
import type { User } from "@/lib/api/client";
import { SHOW_PREMIUM_SOON } from "@/lib/featureFlags";

/**
 * Account page: profile, plan, and account data (export / delete).
 * This used to live at the bottom of the Connect page, which made
 * "Your account data" and "Profile" in the header menus land on the
 * model-connection flow. It has its own route now.
 */
export function AccountPage({ user }: { user: User }) {
  const { t } = useTranslation();
  const displayName = user.display_name?.trim() || user.email;

  return (
    <AppShell wide hideHeader>
      <FloatingHeader user={user} />
      <main className="rise-in mx-auto w-full max-w-3xl flex-1 pt-5 sm:pt-8">
        <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
          {t("shell2.account")}
        </h1>
        <p className="mt-2 text-sm text-muted-foreground">
          {t("account.pageSubtitle")}
        </p>

        <section
          aria-label={t("shell2.profile")}
          className="glass app-panel mt-6 p-5"
        >
          <h2 className="font-semibold">{t("shell2.profile")}</h2>
          <dl className="mt-4 space-y-3 text-sm">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <dt className="text-muted-foreground">{t("account.name")}</dt>
              <dd className="font-medium">{displayName}</dd>
            </div>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <dt className="text-muted-foreground">{t("account.email")}</dt>
              <dd className="font-medium">{user.email}</dd>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <dt className="flex items-center gap-2 text-muted-foreground">
                <Sparkles aria-hidden="true" className="size-4" />
                {t("shell2.plan")}
              </dt>
              <dd className="flex items-center gap-2">
                <span className="rounded-full bg-secondary px-2 py-0.5 text-xs font-semibold text-foreground">
                  {t("shell2.planFree")}
                </span>
                {SHOW_PREMIUM_SOON ? (
                  <span className="text-xs text-muted-foreground">
                    {t("shell2.premiumSoon")}
                  </span>
                ) : null}
              </dd>
            </div>
          </dl>
        </section>

        <AccountSettings />

        <nav
          aria-label="Legal"
          className="mt-6 flex flex-wrap gap-x-5 gap-y-2 text-sm"
        >
          <Link
            className="inline-flex min-h-11 items-center gap-2 underline-offset-4 hover:underline"
            to="/privacy"
          >
            <ShieldCheck aria-hidden="true" className="size-4" />
            {t("shell2.privacy")}
          </Link>
          <Link
            className="inline-flex min-h-11 items-center gap-2 underline-offset-4 hover:underline"
            to="/terms"
          >
            <ShieldCheck aria-hidden="true" className="size-4" />
            {t("shell2.terms")}
          </Link>
        </nav>
      </main>
    </AppShell>
  );
}
