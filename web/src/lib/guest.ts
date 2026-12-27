// SPDX-License-Identifier: AGPL-3.0-only
// TEMPORARY (testing only): "Start free" enters the app as a guest
// without signing in. Remove this module, its use in App.tsx and
// the LandingPage links to restore the sign-up flow.
const KEY = "pagr-guest-testing";

export function enableGuestTesting(): void {
  try {
    sessionStorage.setItem(KEY, "1");
  } catch {
    // Storage unavailable; the app gate will fall back to sign-in.
  }
}

export function guestTestingEnabled(): boolean {
  try {
    return sessionStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function disableGuestTesting(): void {
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // Nothing to clear.
  }
}
