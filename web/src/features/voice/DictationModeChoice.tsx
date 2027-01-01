// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

import type {
  CloudDictationTarget,
  DictationCostKey,
  DictationMode,
} from "./dictation";
import {
  whisperDownloadMb,
  type WhisperModelChoice as Choice,
} from "./whisper";
import { WhisperModelChoice } from "./WhisperModelChoice";

const COST_KEYS: Record<DictationCostKey, string> = {
  openrouter: "voice.dictationCostOpenRouter",
  openai: "voice.dictationCostOpenAI",
  groq: "voice.dictationCostGroq",
  custom: "voice.dictationCostCustom",
};

/**
 * The three dictation modes, honestly described:
 *
 * - Cloud via the user's own connected provider (label, model and
 *   cost shown when a dictation-capable connection exists;
 *   disabled with a connect hint when none does). Pagr pays
 *   nothing and never stores the audio.
 * - Browser SpeechRecognition (free, but the audio usually goes
 *   to the browser maker's cloud; disabled where unsupported).
 * - On-device Whisper (private/offline; the one-time download
 *   size is stated and the model is only downloaded after this
 *   mode is explicitly chosen — never automatically).
 *
 * Real radio inputs in a fieldset, 44px rows, shared by the chat
 * dictation sheet and the voice capture sheet.
 */
export function DictationModeChoice({
  value,
  onChange,
  cloudTarget,
  browserSupported,
  whisperModel,
  onWhisperModelChange,
  idPrefix,
  disabled = false,
}: {
  value: DictationMode;
  onChange: (mode: DictationMode) => void;
  /** Target of the picked cloud connection; undefined = none connected. */
  cloudTarget?: CloudDictationTarget;
  browserSupported: boolean;
  whisperModel: Choice;
  onWhisperModelChange: (choice: Choice) => void;
  idPrefix: string;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  const name = `${idPrefix}-dictation-mode`;

  const options: {
    mode: DictationMode;
    label: string;
    body: string;
    unavailable?: string;
  }[] = [
    {
      mode: "cloud",
      label: t("voice.dictationModeCloud"),
      body: cloudTarget
        ? `${t("voice.dictationCloudAvailable", {
            label: cloudTarget.label,
            model: cloudTarget.model,
          })}. ${t("voice.dictationModeCloudBody")} ${t(COST_KEYS[cloudTarget.costKey])}`
        : t("voice.dictationModeCloudBody"),
      unavailable: cloudTarget
        ? undefined
        : t("voice.dictationModeCloudUnavailable"),
    },
    {
      mode: "browser",
      label: t("voice.dictationModeBrowser"),
      body: t("voice.dictationModeBrowserBody"),
      unavailable: browserSupported
        ? undefined
        : t("voice.dictationModeBrowserUnavailable"),
    },
    {
      mode: "device",
      label: t("voice.dictationModeDevice"),
      body: t("voice.dictationModeDeviceBody", {
        size: whisperDownloadMb(whisperModel),
      }),
    },
  ];

  return (
    <fieldset disabled={disabled}>
      <legend className="text-sm font-medium">
        {t("voice.dictationModeLabel")}
      </legend>
      <div className="mt-2 grid gap-2">
        {options.map(({ mode, label, body, unavailable }) => {
          const optionDisabled = Boolean(unavailable);
          return (
            <div
              key={mode}
              className={cn(
                "rounded-xl border p-3",
                value === mode && !optionDisabled
                  ? "border-primary bg-secondary"
                  : "border-input",
                optionDisabled && "opacity-60",
              )}
            >
              <label
                className={cn(
                  "flex min-h-11 cursor-pointer items-start gap-2",
                  optionDisabled && "cursor-not-allowed",
                )}
              >
                <input
                  type="radio"
                  name={name}
                  value={mode}
                  checked={value === mode}
                  disabled={optionDisabled}
                  onChange={() => onChange(mode)}
                  aria-describedby={`${idPrefix}-${mode}-hint`}
                  className="mt-0.5 size-4 shrink-0 accent-[var(--primary)]"
                />
                <span className="min-w-0 flex-1">
                  <span className="block text-sm font-semibold">{label}</span>
                  <span
                    id={`${idPrefix}-${mode}-hint`}
                    className="mt-1 block text-xs text-muted-foreground"
                  >
                    {optionDisabled ? unavailable : body}
                  </span>
                </span>
              </label>
              {mode === "device" && value === "device" ? (
                <div className="mt-3">
                  <WhisperModelChoice
                    value={whisperModel}
                    onChange={onWhisperModelChange}
                    idPrefix={`${idPrefix}-whisper`}
                  />
                </div>
              ) : null}
            </div>
          );
        })}
      </div>
    </fieldset>
  );
}
