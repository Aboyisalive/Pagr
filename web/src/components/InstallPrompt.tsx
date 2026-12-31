// SPDX-License-Identifier: AGPL-3.0-only
import { X } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";

/**
 * PWA install prompt (Phase 0.8), mounted in-flow on the notebooks
 * home (/app) only — never on the landing or sign-in screens.
 *
 * Chromium fires `beforeinstallprompt`; we capture it, suppress the
 * browser's own mini-infobar, and offer our own Install button.
 * iOS Safari never fires that event, so there we show the manual
 * Share → Add to Home Screen hint instead. Already-installed
 * (standalone) users never see either.
 *
 * Dismissal is persisted so the card does not nag on every visit.
 * Storage can throw (private mode, quota), so every access is
 * guarded and simply falls back to session-only dismissal.
 */
const DISMISSED_KEY = "pagr.installPrompt.dismissed";

/** The (still non-standardised) Chromium install-prompt event. */
interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

function readDismissed(): boolean {
  try {
    return window.localStorage.getItem(DISMISSED_KEY) === "1";
  } catch {
    return false;
  }
}

function persistDismissed() {
  try {
    window.localStorage.setItem(DISMISSED_KEY, "1");
  } catch {
    // Private mode etc.: dismissal lasts this session only.
  }
}

function isStandalone(): boolean {
  if (typeof window.matchMedia === "function") {
    try {
      if (window.matchMedia("(display-mode: standalone)").matches) {
        return true;
      }
    } catch {
      // Fall through to the iOS navigator flag below.
    }
  }
  // iOS Safari does not support the display-mode media query in an
  // installed web app; navigator.standalone is its equivalent.
  return (
    (navigator as Navigator & { standalone?: boolean }).standalone === true
  );
}

function isIosSafari(): boolean {
  const ua = navigator.userAgent;
  // iPadOS 13+ reports a Macintosh UA; touch points are the tell
  // (same detection as features/ondevice/deviceCheck).
  const isIos =
    /iPhone|iPad|iPod/.test(ua) ||
    (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  if (!isIos) return false;
  // Chrome/Firefox/Edge on iOS all use the Safari engine but none of
  // them can be "added to the home screen" from their own UI the
  // same way; only Safari gets the hint. This mirrors the Safari
  // check in features/ondevice/wasmWorker.
  return /Safari/.test(ua) && !/Chrome|Chromium|CriOS|FxiOS|EdgiOS/.test(ua);
}

export function InstallPrompt() {
  const { t } = useTranslation();
  const [deferred, setDeferred] = useState<BeforeInstallPromptEvent | null>(
    null,
  );
  const [dismissed, setDismissed] = useState(readDismissed);
  const [standalone] = useState(isStandalone);

  useEffect(() => {
    const onBeforeInstallPrompt = (event: Event) => {
      // Suppress Chrome's mini-infobar: we show our own card, and
      // the captured event can only be prompted once.
      event.preventDefault();
      if (!readDismissed() && !isStandalone()) {
        setDeferred(event as BeforeInstallPromptEvent);
      }
    };
    const onAppInstalled = () => {
      // The prompt is consumed; hide for this session. Standalone
      // detection hides it for good on the next launch.
      setDeferred(null);
    };
    window.addEventListener("beforeinstallprompt", onBeforeInstallPrompt);
    window.addEventListener("appinstalled", onAppInstalled);
    return () => {
      window.removeEventListener("beforeinstallprompt", onBeforeInstallPrompt);
      window.removeEventListener("appinstalled", onAppInstalled);
    };
  }, []);

  if (standalone || dismissed) return null;

  const dismiss = () => {
    persistDismissed();
    setDismissed(true);
    setDeferred(null);
  };

  const install = async () => {
    if (!deferred) return;
    try {
      await deferred.prompt();
      // Resolves once the user answers the native dialog. Either
      // outcome consumes the event, so the card clears either way
      // (@see appinstalled for the accepted path).
      await deferred.userChoice;
    } catch {
      // prompt() rejects if the event was already consumed; a dead
      // Install button would be worse than hiding the card.
    }
    setDeferred(null);
  };

  if (!deferred && !isIosSafari()) return null;

  return (
    <section
      aria-label={t("install.title")}
      className="glass app-panel mb-6 mt-5 flex flex-wrap items-center gap-3 p-4 sm:p-5"
    >
      <div className="min-w-0 flex-1 basis-56">
        <h2 className="font-semibold">{t("install.title")}</h2>
        <p className="mt-0.5 text-sm text-muted-foreground">
          {deferred ? t("install.body") : t("install.iosBody")}
        </p>
      </div>
      {deferred ? (
        <Button type="button" onClick={() => void install()}>
          {t("install.install")}
        </Button>
      ) : null}
      <Button
        type="button"
        variant="ghost"
        size="icon"
        aria-label={t("install.dismiss")}
        onClick={dismiss}
      >
        <X aria-hidden="true" />
      </Button>
    </section>
  );
}
