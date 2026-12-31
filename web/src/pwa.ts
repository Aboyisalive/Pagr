// SPDX-License-Identifier: AGPL-3.0-only
import { registerSW } from "virtual:pwa-register";

/**
 * Keep long-lived tabs on the deployed shell.
 *
 * registerType "autoUpdate" only checks for a new service worker on
 * page load, so a tab left open across a deploy keeps rendering the
 * old precached shell (alpha bug: fixed connected-card pills still
 * showed as tall ovals the next morning). Poll for updates hourly
 * and whenever the tab becomes visible again; the new worker skips
 * waiting, claims clients, and we reload once onto the fresh shell.
 * The first install also fires controllerchange, so only reload
 * when a previous worker already controlled this page.
 */
export function registerPwaUpdates(): void {
  if (!("serviceWorker" in navigator)) return;
  const hadController = Boolean(navigator.serviceWorker.controller);
  let reloading = false;
  navigator.serviceWorker.addEventListener("controllerchange", () => {
    if (!hadController || reloading) return;
    reloading = true;
    window.location.reload();
  });
  registerSW({
    immediate: true,
    onRegisteredSW(_swUrl, registration) {
      if (!registration) return;
      const check = () => {
        void registration.update().catch(() => undefined);
      };
      window.setInterval(check, 60 * 60 * 1000);
      document.addEventListener("visibilitychange", () => {
        if (document.visibilityState === "visible") check();
      });
      window.addEventListener("focus", check);
    },
  });
}
