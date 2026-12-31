// SPDX-License-Identifier: AGPL-3.0-only
import { Copy, Download } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";

type PanelStatus = "copied" | "downloaded" | "copyFailed" | "downloadFailed";

/**
 * Display a freshly generated recovery-code set (Stage 0.4). The codes
 * are shown exactly once — the server stores only hashes — so this
 * panel offers copy-all and a .txt download, warns that each code
 * works once, and announces outcomes in an aria-live status region.
 */
export function RecoveryCodesPanel({ codes }: { codes: string[] }) {
  const { t } = useTranslation();
  const ids = useId();
  const [status, setStatus] = useState<PanelStatus | null>(null);

  const headingId = `${ids}-heading`;
  const warningId = `${ids}-warning`;

  async function copyAll() {
    try {
      if (!navigator.clipboard?.writeText) {
        throw new Error("clipboard unavailable");
      }
      await navigator.clipboard.writeText(codes.join("\n"));
      setStatus("copied");
    } catch {
      setStatus("copyFailed");
    }
  }

  function download() {
    try {
      const text = `${t("recovery.downloadWarning")}\n\n${codes.join("\n")}\n`;
      const blob = new Blob([text], { type: "text/plain" });
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = "pagr-recovery-codes.txt";
      document.body.appendChild(anchor);
      anchor.click();
      anchor.remove();
      URL.revokeObjectURL(url);
      setStatus("downloaded");
    } catch {
      setStatus("downloadFailed");
    }
  }

  const statusText =
    status === "copied"
      ? t("recovery.copied")
      : status === "downloaded"
        ? t("recovery.downloaded")
        : status === "copyFailed"
          ? t("recovery.copyFailed")
          : status === "downloadFailed"
            ? t("recovery.downloadFailed")
            : null;

  const isErrorStatus = status === "copyFailed" || status === "downloadFailed";

  return (
    <section
      aria-labelledby={headingId}
      aria-describedby={warningId}
      className="mt-4"
    >
      <h3 id={headingId} className="text-sm font-semibold">
        {t("recovery.codesLabel")}
      </h3>
      <p id={warningId} className="mt-1 text-sm text-muted-foreground">
        {t("recovery.warning")}
      </p>
      <ul
        className="mt-3 grid grid-cols-2 gap-1.5"
        aria-label={t("recovery.codesLabel")}
      >
        {codes.map((code) => (
          <li
            key={code}
            className="rounded-md bg-muted px-2 py-2 text-center font-mono text-[13px] tracking-wide sm:text-sm"
          >
            <code>{code}</code>
          </li>
        ))}
      </ul>
      <div className="mt-4 flex flex-wrap gap-2">
        <Button
          type="button"
          variant="secondary"
          onClick={() => void copyAll()}
        >
          <Copy aria-hidden="true" />
          {t("recovery.copyAll")}
        </Button>
        <Button type="button" variant="secondary" onClick={download}>
          <Download aria-hidden="true" />
          {t("recovery.download")}
        </Button>
      </div>
      {statusText ? (
        <p
          role="status"
          aria-live="polite"
          className={
            isErrorStatus
              ? "mt-2 text-sm text-destructive-text"
              : "mt-2 text-sm"
          }
        >
          {statusText}
        </p>
      ) : null}
    </section>
  );
}
