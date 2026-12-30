// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
  notebookQueryKey,
  notebooksQueryKey,
  updateNotebook,
  type Notebook,
} from "@/lib/api/notebooks";
import { LANGUAGES, languageCode, type LanguageCode } from "@/lib/languages";

/**
 * Per-notebook settings (Phase 11): instructions (2000 chars, applied
 * to chat and generation prompts server-side) and the notebook
 * output language.
 */
export function NotebookSettingsPanel({ notebook }: { notebook: Notebook }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const ids = useId();
  const [instructions, setInstructions] = useState(notebook.instructions);
  const [language, setLanguage] = useState<LanguageCode>(
    languageCode(notebook.output_language),
  );
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    setInstructions(notebook.instructions);
    setLanguage(languageCode(notebook.output_language));
  }, [notebook.id, notebook.instructions, notebook.output_language]);

  const save = useMutation({
    mutationFn: () =>
      updateNotebook(notebook.id, {
        instructions: instructions.slice(0, 2000),
        output_language: language,
      }),
    onSuccess: async () => {
      setSaved(true);
      await queryClient.invalidateQueries({
        queryKey: notebookQueryKey(notebook.id),
      });
      await queryClient.invalidateQueries({ queryKey: notebooksQueryKey });
    },
  });

  return (
    <section
      aria-label={t("workspace.notebookSettings")}
      className="chat-scroll flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-1 py-2"
    >
      <div className="space-y-2">
        <Label htmlFor={`${ids}-instructions`}>
          {t("workspace.instructionsTitle")}
        </Label>
        <p className="text-sm text-muted-foreground">
          {t("workspace.instructionsBody")}
        </p>
        <textarea
          id={`${ids}-instructions`}
          value={instructions}
          maxLength={2000}
          rows={6}
          onChange={(e) => {
            setInstructions(e.target.value);
            setSaved(false);
          }}
          placeholder={t("workspace.instructionsPlaceholder")}
          className="w-full rounded-2xl border border-input bg-transparent px-3 py-2.5 text-[15px] leading-relaxed text-foreground placeholder:text-muted-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        />
        <p className="flex flex-wrap justify-between gap-2 text-xs text-muted-foreground">
          <span>{t("workspace.instructionsExamples")}</span>
          <span aria-live="polite">
            {t("workspace.instructionsCount", { count: instructions.length })}
          </span>
        </p>
      </div>
      <div className="space-y-2">
        <Label htmlFor={`${ids}-language`}>
          {t("workspace.notebookLanguage")}
        </Label>
        <p className="text-sm text-muted-foreground">
          {t("workspace.notebookLanguageBody")}
        </p>
        <select
          id={`${ids}-language`}
          value={language}
          onChange={(e) => {
            setLanguage(e.target.value as LanguageCode);
            setSaved(false);
          }}
          className="min-h-11 w-full rounded-xl border border-input bg-transparent px-3 text-sm font-medium text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {LANGUAGES.map((lang) => (
            <option key={lang.code} value={lang.code}>
              {lang.name}
            </option>
          ))}
        </select>
      </div>
      {save.isError ? (
        <p role="alert" className="text-sm text-destructive-text">
          {t("workspace.settingsSaveFailed")}
        </p>
      ) : null}
      {saved && !save.isPending ? (
        <p role="status" className="text-sm font-medium">
          {t("workspace.settingsSaved")}
        </p>
      ) : null}
      <Button
        type="button"
        disabled={save.isPending}
        aria-busy={save.isPending}
        onClick={() => save.mutate()}
        className="self-start"
      >
        {save.isPending ? (
          <Loader2 aria-hidden="true" className="animate-spin" />
        ) : null}
        {save.isPending
          ? t("workspace.savingSettings")
          : t("workspace.saveSettings")}
      </Button>
    </section>
  );
}
