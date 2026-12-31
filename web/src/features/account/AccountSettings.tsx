// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, KeyRound, Loader2, Trash2, X } from "lucide-react";
import { useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router-dom";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  deleteAccount,
  exportAccountData,
  fetchRecoveryCodeStatus,
  generateRecoveryCodes,
  recoveryCodeStatusQueryKey,
  type AccountExport,
} from "@/lib/api/auth";
import { RecoveryCodesPanel } from "@/features/auth/RecoveryCodesPanel";
import { ApiProblemError } from "@/lib/api/client";
import { useModalDialog } from "@/lib/useModalDialog";

type DeleteErrorKind = "required" | "wrong" | "failed" | undefined;
type RecoveryErrorKind = "required" | "wrong" | "failed" | undefined;

/** Download the export JSON as pagr-export.json in the browser. */
function downloadExport(data: AccountExport) {
  const blob = new Blob([JSON.stringify(data, null, 2)], {
    type: "application/json",
  });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = "pagr-export.json";
  document.body.appendChild(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}

/**
 * Account data settings (Phase 12; recovery codes Stage 0.4): export
 * and deletion, hosted on
 * the Connect page beside the other account-level setting
 * (auto-summarize). Deletion asks for the current password plus an
 * explicit confirmation checkbox before anything is sent; a wrong
 * password (401) shows an error and deletes nothing. Success clears
 * the session cache and routes to sign-in (the server also clears
 * the session cookie).
 *
 * The dialog is portalled and gets its focus trap, Escape handling,
 * scroll lock, and focus return from the shared useModalDialog hook.
 */
export function AccountSettings() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const ids = useId();

  const [confirmOpen, setConfirmOpen] = useState(false);
  const [password, setPassword] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [deleteError, setDeleteError] = useState<DeleteErrorKind>(undefined);
  const [exportDone, setExportDone] = useState(false);
  const [exportFailed, setExportFailed] = useState(false);
  const [recoveryPassword, setRecoveryPassword] = useState("");
  const [recoveryError, setRecoveryError] =
    useState<RecoveryErrorKind>(undefined);
  const [generatedCodes, setGeneratedCodes] = useState<string[] | null>(null);

  const triggerRef = useRef<HTMLButtonElement>(null);
  const passwordRef = useRef<HTMLInputElement>(null);

  const { dialogRef, suppressReturnFocus } = useModalDialog({
    open: confirmOpen,
    onEscape: () => closeDialog(),
    initialFocusRef: passwordRef,
    returnFocusTo: () => triggerRef.current,
  });

  const titleId = `${ids}-delete-title`;
  const bodyId = `${ids}-delete-body`;
  const passwordId = `${ids}-password`;
  const confirmId = `${ids}-confirm`;
  const errorId = `${ids}-error`;
  const recoveryPasswordId = `${ids}-recovery-password`;
  const recoveryErrorId = `${ids}-recovery-error`;

  const exportMutation = useMutation({
    mutationFn: exportAccountData,
    onSuccess: (data) => {
      try {
        downloadExport(data);
        setExportDone(true);
      } catch {
        setExportDone(false);
        setExportFailed(true);
      }
    },
    onError: () => setExportFailed(true),
  });

  // Stage 0.4: remaining unused recovery codes. A status failure is
  // shown in the section only; it must never block export/delete.
  const recoveryStatus = useQuery({
    queryKey: recoveryCodeStatusQueryKey,
    queryFn: fetchRecoveryCodeStatus,
    retry: false,
  });
  const remaining =
    typeof recoveryStatus.data?.remaining === "number"
      ? recoveryStatus.data.remaining
      : undefined;

  const generateMutation = useMutation({
    mutationFn: (currentPassword: string) =>
      generateRecoveryCodes(currentPassword),
    onSuccess: ({ recoveryCodes }) => {
      setGeneratedCodes(recoveryCodes);
      setRecoveryPassword("");
      setRecoveryError(undefined);
      void queryClient.invalidateQueries({
        queryKey: recoveryCodeStatusQueryKey,
      });
    },
    onError: (error) => {
      setRecoveryError(
        error instanceof ApiProblemError && error.status === 401
          ? "wrong"
          : "failed",
      );
    },
  });

  function onGenerate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (generateMutation.isPending) return;
    if (!recoveryPassword) {
      setRecoveryError("required");
      return;
    }
    setRecoveryError(undefined);
    generateMutation.mutate(recoveryPassword);
  }

  const recoveryErrorText =
    recoveryError === "required"
      ? t("account.recoveryPasswordRequired")
      : recoveryError === "wrong"
        ? t("account.recoveryWrongPassword")
        : recoveryError === "failed"
          ? t("account.recoveryGenerateFailed")
          : undefined;

  const deleteMutation = useMutation({
    mutationFn: (currentPassword: string) => deleteAccount(currentPassword),
    onSuccess: () => {
      // Routing to sign-in owns focus next; do not return it to the
      // delete trigger on the page being left behind.
      suppressReturnFocus();
      queryClient.clear();
      navigate("/sign-in", { replace: true });
    },
    onError: (error) => {
      setDeleteError(
        error instanceof ApiProblemError && error.status === 401
          ? "wrong"
          : "failed",
      );
      passwordRef.current?.focus();
      passwordRef.current?.select();
    },
  });

  function openDialog() {
    setPassword("");
    setConfirmed(false);
    setDeleteError(undefined);
    setConfirmOpen(true);
  }

  function closeDialog() {
    if (deleteMutation.isPending) return;
    setConfirmOpen(false);
    setDeleteError(undefined);
    // useModalDialog returns focus to the trigger as it closes.
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (deleteMutation.isPending) return;
    if (!password) {
      setDeleteError("required");
      passwordRef.current?.focus();
      return;
    }
    if (!confirmed) return;
    setDeleteError(undefined);
    deleteMutation.mutate(password);
  }

  const deleteErrorText =
    deleteError === "required"
      ? t("account.passwordRequired")
      : deleteError === "wrong"
        ? t("account.wrongPassword")
        : deleteError === "failed"
          ? t("account.deleteFailed")
          : undefined;

  return (
    <section
      aria-label={t("account.title")}
      className="glass app-panel mt-6 p-5"
    >
      <h2 className="font-semibold">{t("account.title")}</h2>

      <div className="mt-5">
        <h3 className="text-sm font-semibold">{t("account.recoveryTitle")}</h3>
        <p className="mt-1 max-w-xl text-sm leading-relaxed text-muted-foreground">
          {t("account.recoveryBody")}
        </p>
        {recoveryStatus.isPending ? (
          <p role="status" className="mt-2 text-sm text-muted-foreground">
            {t("account.recoveryLoading")}
          </p>
        ) : remaining === undefined ? (
          <p role="alert" className="mt-2 text-sm text-destructive-text">
            {t("account.recoveryLoadFailed")}
          </p>
        ) : remaining === 0 ? (
          <p role="status" className="mt-2 text-sm font-medium">
            {t("account.recoveryNone")}
          </p>
        ) : (
          <p role="status" className="mt-2 text-sm">
            {t("recovery.remaining", { count: remaining })}
          </p>
        )}
        {remaining !== undefined && remaining > 0 ? (
          <p className="mt-1 max-w-xl text-sm leading-relaxed text-muted-foreground">
            {t("account.recoveryWarnReplace")}
          </p>
        ) : null}
        <form onSubmit={onGenerate} className="mt-3 space-y-3" noValidate>
          <div className="space-y-2">
            <Label htmlFor={recoveryPasswordId}>
              {t("account.recoveryPasswordLabel")}
            </Label>
            <Input
              id={recoveryPasswordId}
              type="password"
              autoComplete="current-password"
              value={recoveryPassword}
              onChange={(event) => {
                setRecoveryPassword(event.target.value);
                if (recoveryError === "required") {
                  setRecoveryError(undefined);
                }
              }}
              aria-invalid={recoveryError ? true : undefined}
              aria-describedby={recoveryError ? recoveryErrorId : undefined}
              className="max-w-sm"
            />
          </div>
          <Button
            type="submit"
            variant="secondary"
            disabled={generateMutation.isPending}
            aria-busy={generateMutation.isPending}
          >
            {generateMutation.isPending ? (
              <Loader2 aria-hidden="true" className="animate-spin" />
            ) : (
              <KeyRound aria-hidden="true" />
            )}
            {generateMutation.isPending
              ? t("account.recoveryGenerating")
              : remaining !== undefined && remaining > 0
                ? t("account.recoveryRegenerate")
                : t("account.recoveryGenerate")}
          </Button>
          {recoveryErrorText ? (
            <p
              id={recoveryErrorId}
              role="alert"
              className="text-sm text-destructive-text"
            >
              {recoveryErrorText}
            </p>
          ) : null}
        </form>
        {generatedCodes ? (
          <>
            <p role="status" className="mt-3 text-sm font-medium">
              {t("account.recoveryGenerated")}
            </p>
            <RecoveryCodesPanel codes={generatedCodes} />
          </>
        ) : null}
      </div>

      <div className="mt-6 border-t border-[var(--glass-border)] pt-5">
        <h3 className="text-sm font-semibold">{t("account.exportTitle")}</h3>
        <p className="mt-1 max-w-xl text-sm leading-relaxed text-muted-foreground">
          {t("account.exportBody")}
        </p>
        <Button
          type="button"
          variant="secondary"
          className="mt-3"
          disabled={exportMutation.isPending}
          aria-busy={exportMutation.isPending}
          onClick={() => {
            setExportDone(false);
            setExportFailed(false);
            exportMutation.mutate();
          }}
        >
          {exportMutation.isPending ? (
            <Loader2 aria-hidden="true" className="animate-spin" />
          ) : (
            <Download aria-hidden="true" />
          )}
          {exportMutation.isPending
            ? t("account.exporting")
            : t("account.exportAction")}
        </Button>
        {exportFailed ? (
          <p role="alert" className="mt-2 text-sm text-destructive-text">
            {t("account.exportFailed")}
          </p>
        ) : null}
        {exportDone ? (
          <p role="status" className="mt-2 text-sm">
            {t("account.exportDone")}
          </p>
        ) : null}
      </div>

      <div className="mt-6 border-t border-[var(--glass-border)] pt-5">
        <h3 className="text-sm font-semibold text-destructive-text">
          {t("account.deleteTitle")}
        </h3>
        <p className="mt-1 max-w-xl text-sm leading-relaxed text-muted-foreground">
          {t("account.deleteBody")}
        </p>
        <Button
          ref={triggerRef}
          type="button"
          className="mt-3"
          onClick={openDialog}
        >
          <Trash2 aria-hidden="true" />
          {t("account.deleteAction")}
        </Button>
      </div>

      {confirmOpen
        ? createPortal(
            <div
              className="app-scope fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
              onPointerDown={(event) => {
                if (event.target === event.currentTarget) closeDialog();
              }}
            >
              <div
                ref={dialogRef}
                role="alertdialog"
                aria-modal="true"
                tabIndex={-1}
                aria-labelledby={titleId}
                aria-describedby={bodyId}
                className="glass-strong app-panel w-full max-w-md p-5"
              >
                <div className="flex items-start gap-2">
                  <h2
                    id={titleId}
                    className="min-w-0 flex-1 text-lg font-semibold"
                  >
                    {t("account.dialogTitle")}
                  </h2>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("account.close")}
                    disabled={deleteMutation.isPending}
                    onClick={closeDialog}
                  >
                    <X aria-hidden="true" />
                  </Button>
                </div>
                <p
                  id={bodyId}
                  className="mt-2 text-sm leading-relaxed text-muted-foreground"
                >
                  {t("account.dialogBody")}
                </p>
                <form onSubmit={onSubmit} className="mt-4 space-y-4" noValidate>
                  <div className="space-y-2">
                    <Label htmlFor={passwordId}>
                      {t("account.passwordLabel")}
                    </Label>
                    <Input
                      ref={passwordRef}
                      id={passwordId}
                      type="password"
                      autoComplete="current-password"
                      value={password}
                      onChange={(event) => {
                        setPassword(event.target.value);
                        if (deleteError === "required") {
                          setDeleteError(undefined);
                        }
                      }}
                      aria-invalid={deleteError ? true : undefined}
                      aria-describedby={deleteError ? errorId : undefined}
                    />
                  </div>
                  <div className="flex items-start gap-2.5">
                    <input
                      id={confirmId}
                      type="checkbox"
                      checked={confirmed}
                      onChange={(event) => setConfirmed(event.target.checked)}
                      disabled={deleteMutation.isPending}
                      className="mt-0.5 size-5 shrink-0 accent-[var(--primary)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                    />
                    <Label
                      htmlFor={confirmId}
                      className="text-sm font-normal leading-relaxed"
                    >
                      {t("account.confirmLabel")}
                    </Label>
                  </div>
                  {deleteErrorText ? (
                    <p
                      id={errorId}
                      role="alert"
                      className="text-sm text-destructive-text"
                    >
                      {deleteErrorText}
                    </p>
                  ) : null}
                  <div className="flex flex-wrap gap-2">
                    <Button
                      type="submit"
                      disabled={
                        deleteMutation.isPending || !password || !confirmed
                      }
                      aria-busy={deleteMutation.isPending}
                    >
                      {deleteMutation.isPending ? (
                        <Loader2 aria-hidden="true" className="animate-spin" />
                      ) : (
                        <Trash2 aria-hidden="true" />
                      )}
                      {deleteMutation.isPending
                        ? t("account.confirming")
                        : t("account.deleteConfirm")}
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      disabled={deleteMutation.isPending}
                      onClick={closeDialog}
                    >
                      {t("account.cancel")}
                    </Button>
                  </div>
                </form>
              </div>
            </div>,
            document.body,
          )
        : null}
    </section>
  );
}
