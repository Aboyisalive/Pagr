// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

/*
 * PaGR logo mark (assets/logo-icon.png, copied to web/public) plus
 * wordmark text. The mark carries its own dark background, so it sits
 * as an app-icon tile in both themes.
 */
export function Logo({ className }: { className?: string }) {
  const { t } = useTranslation();
  return (
    <span className={cn("inline-flex items-center gap-2.5", className)}>
      <img
        src="/logo-icon.png"
        alt=""
        aria-hidden="true"
        width={36}
        height={36}
        className="size-9 rounded-lg object-cover"
      />
      <span className="text-xl font-bold tracking-tight text-foreground">
        {t("app.name")}
      </span>
    </span>
  );
}
