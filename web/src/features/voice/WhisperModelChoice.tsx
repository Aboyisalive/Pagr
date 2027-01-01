// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

import {
  WHISPER_MODELS,
  whisperDownloadMb,
  type WhisperModelChoice as Choice,
} from "./whisper";

/**
 * Accurate (whisper-base, default) vs Fast (whisper-tiny), with the
 * one-time download size stated for both paths and for this
 * device, before any microphone opens. Shared by the voice sheet
 * and chat dictation; the choice itself is persisted by callers
 * through whisper.ts.
 */
export function WhisperModelChoice({
  value,
  onChange,
  idPrefix,
  disabled = false,
}: {
  value: Choice;
  onChange: (choice: Choice) => void;
  idPrefix: string;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  const options = [
    {
      choice: "accurate" as const,
      label: t("voice.modelAccurate"),
      hint: t("voice.modelAccurateHint"),
    },
    {
      choice: "fast" as const,
      label: t("voice.modelFast"),
      hint: t("voice.modelFastHint"),
    },
  ];
  return (
    <fieldset disabled={disabled}>
      <legend className="text-sm font-medium">{t("voice.modelChoice")}</legend>
      <div className="mt-2 grid gap-2 sm:grid-cols-2">
        {options.map(({ choice, label, hint }) => (
          <label
            key={choice}
            className={cn(
              "cursor-pointer rounded-xl border p-3",
              value === choice ? "border-primary bg-secondary" : "border-input",
              disabled && "cursor-not-allowed opacity-60",
            )}
          >
            <span className="flex items-center gap-2 text-sm font-semibold">
              <input
                type="radio"
                name={`${idPrefix}-whisper-model`}
                value={choice}
                checked={value === choice}
                onChange={() => onChange(choice)}
                className="size-4 shrink-0 accent-[var(--primary)]"
              />
              {label}
              <span className="text-xs font-normal text-muted-foreground">
                {WHISPER_MODELS[choice].wasmMb}–
                {WHISPER_MODELS[choice].webgpuMb} MB
              </span>
            </span>
            <span className="mt-1 block text-xs text-muted-foreground">
              {hint}{" "}
              {t("voice.modelThisDevice", {
                size: whisperDownloadMb(choice),
              })}
            </span>
          </label>
        ))}
      </div>
    </fieldset>
  );
}
