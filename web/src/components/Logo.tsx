// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

/*
 * PaGR lockup, theme-matched: mono-black on light, mono-white on
 * dark (assets/logo-mono-*-transparent.png, copied to web/public).
 * The source sheet variants carry baked backgrounds, so the public
 * copies are transparent derivations that sit cleanly on either
 * landing theme.
 */
export function Logo({ className }: { className?: string }) {
  const { t } = useTranslation();
  const theme = useUiStore((state) => state.theme);
  return (
    <span className={cn("inline-flex shrink-0 items-center", className)}>
      <img
        src={theme === "dark" ? "/logo-mono-white.png" : "/logo-mono-black.png"}
        alt={t("app.name")}
        width={theme === "dark" ? 461 : 438}
        height={theme === "dark" ? 148 : 146}
        className="h-9 w-auto max-w-none shrink-0 object-contain"
      />
    </span>
  );
}
