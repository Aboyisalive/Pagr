// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { KeyRound, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { Button } from "@/components/ui/button";
import {
  fetchRecoveryCodeStatus,
  recoveryCodeStatusQueryKey,
} from "@/lib/api/auth";

const DISMISS_KEY = "pagr.recoveryCodesBanner.dismissed";

function initiallyDismissed(): boolean {
  try {
    return sessionStorage.getItem(DISMISS_KEY) === "1";
  } catch {
    return false;
  }
}

/**
 * Stage 0.4 prompt for existing users with no recovery codes (e.g.
 * pre-0.4 alpha accounts, or a set that has been fully used): a
 * dismissible banner on the notebooks home linking to account
 * settings, where a set can be generated with the current password.
 * Dismissal lasts for the browser session; the account page keeps
 * showing the prompt until codes exist. A status-fetch failure
 * hides the banner rather than nagging on a guess.
 */
export function RecoveryCodesBanner() {
  const { t } = useTranslation();
  const [dismissed, setDismissed] = useState(initiallyDismissed);
  const status = useQuery({
    queryKey: recoveryCodeStatusQueryKey,
    queryFn: fetchRecoveryCodeStatus,
    retry: false,
  });

  if (dismissed || status.data?.remaining !== 0) {
    return null;
  }

  function dismiss() {
    setDismissed(true);
    try {
      sessionStorage.setItem(DISMISS_KEY, "1");
    } catch {
      // Session storage unavailable: dismissal lasts for this mount.
    }
  }

  return (
    <div
      role="status"
      className="glass app-panel mb-5 grid grid-cols-[auto_minmax(0,1fr)_auto] items-start gap-x-3 gap-y-3 p-4 sm:flex sm:items-center"
    >
      <KeyRound aria-hidden="true" className="mt-0.5 size-5 shrink-0" />
      <p className="min-w-0 text-sm leading-relaxed sm:flex-1">
        {t("account.recoveryNone")}
      </p>
      <Link
        to="/app/account"
        className="col-span-full row-start-2 inline-flex min-h-11 items-center justify-center whitespace-nowrap rounded-md bg-secondary px-3.5 text-sm font-semibold text-foreground underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:col-auto sm:row-auto sm:shrink-0"
      >
        {t("recovery.bannerAction")}
      </Link>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        aria-label={t("recovery.bannerDismiss")}
        onClick={dismiss}
        className="col-start-3 row-start-1 shrink-0 sm:col-auto sm:row-auto"
      >
        <X aria-hidden="true" />
      </Button>
    </div>
  );
}
