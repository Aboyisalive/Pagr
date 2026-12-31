// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  Database,
  Loader2,
  LogOut,
  Check,
  ChevronRight,
  Monitor,
  Moon,
  PlugZap,
  Settings,
  ShieldCheck,
  Sparkles,
  Sun,
  UserRound,
} from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate } from "react-router-dom";

import { meQueryKey, signOut } from "@/lib/api/auth";
import type { User } from "@/lib/api/client";
import { SHOW_PREMIUM_SOON } from "@/lib/featureFlags";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

/**
 * Clean floating header (Col, 2026-12-31, after Gemini Notebook):
 * no bar — coloured logo + name on the left, page controls in the
 * middle (children), settings gear and account avatar on the right
 * with solid dropdown panels. Shared by notebooks home and Connect
 * so the two never drift apart again.
 */
export function FloatingHeader({
  user,
  children,
}: {
  user: User;
  children?: ReactNode;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const onConnectPage = pathname === "/app/connect";
  const queryClient = useQueryClient();
  const [openMenu, setOpenMenu] = useState<
    "settings" | "account" | undefined
  >();
  const [themeOpen, setThemeOpen] = useState(false);
  const themeHoverOpened = useRef(false);
  const theme = useUiStore((s) => s.theme);
  const setTheme = useUiStore((s) => s.setTheme);

  useEffect(() => {
    if (openMenu !== "settings") setThemeOpen(false);
    if (!openMenu) return;
    const onPointer = (e: PointerEvent) => {
      if (!(e.target as HTMLElement).closest("[data-header-menu]")) {
        setOpenMenu(undefined);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpenMenu(undefined);
    };
    document.addEventListener("pointerdown", onPointer);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onPointer);
      document.removeEventListener("keydown", onKey);
    };
  }, [openMenu]);

  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: () => {
      queryClient.clear();
      queryClient.removeQueries({ queryKey: meQueryKey });
      navigate("/sign-in", { replace: true });
    },
  });

  const displayName = user.display_name || user.email;
  const initials =
    displayName
      .split(/[\s@._-]+/)
      .filter(Boolean)
      .slice(0, 2)
      .map((part) => part[0]?.toUpperCase())
      .join("") || "P";
  const menuItemClass =
    "flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-left text-sm font-medium transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";
  const panelClass =
    "app-panel absolute right-0 top-[calc(100%+0.5rem)] z-40 w-72 max-w-[calc(100vw-1.5rem)] border border-border bg-background p-2 shadow-2xl";

  return (
    <header className="sticky top-0 z-40 -mx-3 flex flex-wrap items-center gap-x-2 gap-y-2 bg-background/85 px-3 py-3 backdrop-blur-xl sm:-mx-5 sm:px-5">
      <Link
        to="/app"
        aria-label={t("shell2.notebooks")}
        className="order-1 flex shrink-0 items-center gap-2.5 rounded-full pr-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <img
          src="/logo-icon.png"
          alt=""
          width={299}
          height={319}
          className="size-9 shrink-0 rounded-[10px] object-cover"
        />
        <span className="text-xl font-semibold tracking-tight">
          {t("app.name")}
        </span>
      </Link>

      {children}

      <div
        className={cn(
          "order-2 ml-auto flex shrink-0 items-center gap-1",
          children && "sm:order-6",
        )}
      >
        <div className="relative" data-header-menu>
          <button
            type="button"
            aria-haspopup="menu"
            aria-expanded={openMenu === "settings"}
            aria-label={t("shell2.settings")}
            title={t("shell2.settings")}
            onClick={() =>
              setOpenMenu(openMenu === "settings" ? undefined : "settings")
            }
            className="flex size-11 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <Settings aria-hidden="true" className="size-5" />
          </button>
          {openMenu === "settings" ? (
            <div
              role="menu"
              aria-label={t("shell2.settings")}
              className={panelClass}
            >
              {onConnectPage ? null : (
                <Link
                  to="/app/connect"
                  role="menuitem"
                  onClick={() => setOpenMenu(undefined)}
                  className={menuItemClass}
                >
                  <PlugZap
                    aria-hidden="true"
                    className="size-5 shrink-0 text-muted-foreground"
                  />
                  {t("shell2.connectModel")}
                </Link>
              )}
              <div
                className="relative"
                onMouseEnter={() => {
                  if (!themeOpen) themeHoverOpened.current = true;
                  setThemeOpen(true);
                }}
                onMouseLeave={() => {
                  themeHoverOpened.current = false;
                  setThemeOpen(false);
                }}
              >
                <button
                  type="button"
                  role="menuitem"
                  aria-haspopup="menu"
                  aria-expanded={themeOpen}
                  onClick={() => {
                    // Hover already opened it: first click pins it
                    // instead of toggling it shut under the pointer.
                    if (themeOpen && themeHoverOpened.current) {
                      themeHoverOpened.current = false;
                      return;
                    }
                    setThemeOpen((open) => !open);
                  }}
                  className={menuItemClass}
                >
                  {theme === "light" ? (
                    <Sun
                      aria-hidden="true"
                      className="size-5 shrink-0 text-muted-foreground"
                    />
                  ) : theme === "system" ? (
                    <Monitor
                      aria-hidden="true"
                      className="size-5 shrink-0 text-muted-foreground"
                    />
                  ) : (
                    <Moon
                      aria-hidden="true"
                      className="size-5 shrink-0 text-muted-foreground"
                    />
                  )}
                  <span className="flex-1">{t("shell2.theme")}</span>
                  <span className="text-xs font-normal text-muted-foreground">
                    {theme === "light"
                      ? t("shell2.themeLightValue")
                      : theme === "system"
                        ? t("shell2.themeSystemValue")
                        : t("shell2.themeDarkValue")}
                  </span>
                  <ChevronRight
                    aria-hidden="true"
                    className={cn(
                      "size-4 shrink-0 text-muted-foreground transition-transform",
                      themeOpen && "rotate-90 sm:rotate-0",
                    )}
                  />
                </button>
                {themeOpen ? (
                  <div
                    role="menu"
                    aria-label={t("shell2.theme")}
                    className="z-50 mt-1 ml-3 rounded-xl border border-border bg-background p-1.5 shadow-xl sm:absolute sm:right-[calc(100%+0.25rem)] sm:top-0 sm:mt-0 sm:ml-0 sm:w-60 sm:after:absolute sm:after:left-full sm:after:top-0 sm:after:h-full sm:after:w-2 sm:after:content-['']"
                  >
                    {(
                      [
                        ["dark", Moon, t("shell2.themeDarkValue")],
                        ["light", Sun, t("shell2.themeLightValue")],
                        ["system", Monitor, t("shell2.themeSystemValue")],
                      ] as const
                    ).map(([value, Icon, label]) => (
                      <button
                        key={value}
                        type="button"
                        role="menuitemradio"
                        aria-checked={theme === value}
                        onClick={() => setTheme(value)}
                        className={menuItemClass}
                      >
                        <Icon
                          aria-hidden="true"
                          className="size-5 shrink-0 text-muted-foreground"
                        />
                        <span className="flex-1">{label}</span>
                        {theme === value ? (
                          <Check
                            aria-hidden="true"
                            className="size-4 shrink-0"
                          />
                        ) : null}
                      </button>
                    ))}
                  </div>
                ) : null}
              </div>
              <div
                className="mx-3 my-1.5 border-t border-border"
                aria-hidden="true"
              />
              <Link
                to="/app/account"
                role="menuitem"
                onClick={() => setOpenMenu(undefined)}
                className={menuItemClass}
              >
                <Database
                  aria-hidden="true"
                  className="size-5 shrink-0 text-muted-foreground"
                />
                {t("shell2.accountData")}
              </Link>
              <Link
                to="/privacy"
                role="menuitem"
                onClick={() => setOpenMenu(undefined)}
                className={menuItemClass}
              >
                <ShieldCheck
                  aria-hidden="true"
                  className="size-5 shrink-0 text-muted-foreground"
                />
                {t("shell2.privacy")}
              </Link>
              <Link
                to="/terms"
                role="menuitem"
                onClick={() => setOpenMenu(undefined)}
                className={menuItemClass}
              >
                <ShieldCheck
                  aria-hidden="true"
                  className="size-5 shrink-0 text-muted-foreground"
                />
                {t("shell2.terms")}
              </Link>
            </div>
          ) : null}
        </div>

        <div className="relative" data-header-menu>
          <button
            type="button"
            aria-haspopup="menu"
            aria-expanded={openMenu === "account"}
            aria-label={t("shell2.account")}
            title={t("shell2.account")}
            onClick={() =>
              setOpenMenu(openMenu === "account" ? undefined : "account")
            }
            className="flex size-11 items-center justify-center rounded-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <span
              aria-hidden="true"
              className="flex size-9 items-center justify-center rounded-full bg-primary text-sm font-bold text-primary-foreground"
            >
              {initials}
            </span>
          </button>
          {openMenu === "account" ? (
            <div
              role="menu"
              aria-label={t("shell2.account")}
              className={panelClass}
            >
              <div className="px-3 py-2">
                <p className="truncate text-sm font-semibold">{displayName}</p>
                <p className="truncate text-sm text-muted-foreground">
                  {user.email}
                </p>
              </div>
              <div
                className="mx-3 my-1.5 border-t border-border"
                aria-hidden="true"
              />
              <Link
                to="/app/account"
                role="menuitem"
                onClick={() => setOpenMenu(undefined)}
                className={menuItemClass}
              >
                <UserRound
                  aria-hidden="true"
                  className="size-5 shrink-0 text-muted-foreground"
                />
                {t("shell2.profile")}
              </Link>
              <div
                role="menuitem"
                aria-disabled="true"
                className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-sm font-medium text-muted-foreground"
              >
                <Sparkles aria-hidden="true" className="size-5 shrink-0" />
                <span className="flex-1">{t("shell2.plan")}</span>
                <span className="rounded-full bg-secondary px-2 py-0.5 text-xs font-semibold text-foreground">
                  {t("shell2.planFree")}
                </span>
                {SHOW_PREMIUM_SOON ? (
                  <span className="text-xs">{t("shell2.premiumSoon")}</span>
                ) : null}
              </div>
              <div
                className="mx-3 my-1.5 border-t border-border"
                aria-hidden="true"
              />
              <button
                type="button"
                role="menuitem"
                disabled={signOutMutation.isPending}
                aria-busy={signOutMutation.isPending}
                onClick={() => signOutMutation.mutate()}
                className={menuItemClass}
              >
                {signOutMutation.isPending ? (
                  <Loader2
                    aria-hidden="true"
                    className="size-5 shrink-0 animate-spin text-muted-foreground"
                  />
                ) : (
                  <LogOut
                    aria-hidden="true"
                    className="size-5 shrink-0 text-muted-foreground"
                  />
                )}
                {t("home.signOut")}
              </button>
            </div>
          ) : null}
        </div>
      </div>
    </header>
  );
}
