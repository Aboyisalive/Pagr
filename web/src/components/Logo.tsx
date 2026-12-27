// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

/*
 * Placeholder logo + PaGR wordmark (final assets come later).
 * Crimson fill with off-white letter, per the brand contrast rule.
 */
export function Logo({ className }: { className?: string }) {
  const { t } = useTranslation();
  return (
    <span className={cn("inline-flex items-center gap-2.5", className)}>
      <span
        aria-hidden="true"
        className="flex size-9 items-center justify-center rounded-lg bg-primary text-lg font-bold text-primary-foreground"
      >
        P
      </span>
      <span className="text-xl font-bold tracking-tight text-foreground">
        {t("app.name")}
      </span>
    </span>
  );
}
