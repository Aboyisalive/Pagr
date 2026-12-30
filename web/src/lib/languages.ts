// SPDX-License-Identifier: AGPL-3.0-only

/**
 * Phase 10 launch languages, shared by generation and chat
 * overrides. Codes are stored; names are shown and used in prompts
 * ("Write in {language}", citation markers unchanged). Mirrors
 * backend/internal/languages.
 */
export const LANGUAGES = [
  { code: "en", name: "English" },
  { code: "fr", name: "French" },
  { code: "es", name: "Spanish" },
  { code: "pt", name: "Portuguese" },
  { code: "de", name: "German" },
  { code: "ar", name: "Arabic" },
  { code: "hi", name: "Hindi" },
  { code: "zh", name: "Chinese" },
  { code: "yo", name: "Yoruba" },
  { code: "ig", name: "Igbo" },
  { code: "ha", name: "Hausa" },
] as const;

export type LanguageCode = (typeof LANGUAGES)[number]["code"];

/** Display/prompt name for a stored code; unknown values pass through. */
export function languageName(code: string | undefined): string {
  if (!code) return "English";
  return LANGUAGES.find((l) => l.code === code)?.name ?? code;
}

/** A stored notebook language as a launch code, defaulting to en. */
export function languageCode(code: string | undefined): LanguageCode {
  return LANGUAGES.some((l) => l.code === code)
    ? (code as LanguageCode)
    : "en";
}
