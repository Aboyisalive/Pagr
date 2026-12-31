// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Loader2, LogOut, WifiOff } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useNavigate } from "react-router-dom";

import { Logo } from "@/components/Logo";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";
import { meQueryKey, signOut } from "@/lib/api/auth";
import { cn } from "@/lib/utils";
import { useOnline } from "@/lib/useOnline";

/**
 * Signed-in shell in the landing design language: near-black /
 * warm-paper, glass pill nav, crimson fill. No particle tunnel —
 * that stays on the landing page only.
 */
export function AppShell({
  children,
  wide = false,
  fill = false,
  hideHeader = false,
}: {
  children: ReactNode;
  wide?: boolean;
  /** Lock to viewport height (workspace: panels scroll internally). */
  fill?: boolean;
  /** Page renders its own header (notebooks home). */
  hideHeader?: boolean;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const online = useOnline();

  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: () => {
      queryClient.clear();
      queryClient.removeQueries({ queryKey: meQueryKey });
      navigate("/sign-in", { replace: true });
    },
  });

  const navClass = (
    { isActive }: { isActive: boolean },
    extra?: string,
  ) =>
    cn(
      "inline-flex min-h-11 items-center rounded-full px-3.5 text-sm font-medium transition-colors",
      extra,
      isActive
        ? "bg-primary text-primary-foreground"
        : "text-muted-foreground hover:text-foreground",
    );

  return (
    <div className="app-shell relative min-h-dvh">
      <div className="app-glow" aria-hidden="true" />
      <div
        className={cn(
          "relative z-10 mx-auto flex w-full flex-col px-3 pt-3 sm:px-5",
          fill ? "h-dvh overflow-hidden pb-3" : "min-h-dvh pb-6",
          wide ? "max-w-[1600px]" : "max-w-5xl",
        )}
      >
        {hideHeader ? null : (
        <header className="glass pill-nav sticky top-3 z-30 flex items-center gap-1 px-3 py-1.5 sm:gap-2 sm:px-4">
          <Link
            to="/app"
            aria-label={t("shell2.notebooks")}
            className="shrink-0 rounded-full"
          >
            <Logo className="[&_img]:h-7" />
          </Link>
          <nav
            aria-label={t("app.name")}
            className="ml-auto flex items-center gap-0.5 sm:gap-1"
          >
            {/* Logo already links to notebooks; hide the label on
                narrow phones so sign-out never clips. */}
            <NavLink
              to="/app"
              end
              className={(state) =>
                navClass(state, "hidden min-[480px]:inline-flex")
              }
            >
              {t("shell2.notebooks")}
            </NavLink>
            <NavLink to="/app/connect" className={navClass}>
              <span className="hidden sm:inline">
                {t("shell2.connectModel")}
              </span>
              <span className="sm:hidden">{t("connect.short")}</span>
            </NavLink>
            <ThemeToggle />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              onClick={() => signOutMutation.mutate()}
              disabled={signOutMutation.isPending}
              aria-label={t("home.signOut")}
              title={t("home.signOut")}
            >
              {signOutMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : (
                <LogOut aria-hidden="true" />
              )}
            </Button>
          </nav>
        </header>
        )}

        {!online ? (
          <p
            role="status"
            className="glass app-panel mt-3 flex items-start gap-2.5 px-4 py-3 text-sm"
          >
            <WifiOff aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            <span>
              <strong className="font-semibold">{t("shell2.offline")}.</strong>{" "}
              {t("shell2.offlineBody")}
            </span>
          </p>
        ) : null}

        {children}
      </div>
    </div>
  );
}
