// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation } from "@tanstack/react-query";
import { AlertCircle, Eye, EyeOff, Loader2 } from "lucide-react";
import { useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router-dom";

import { Logo } from "@/components/Logo";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { resetPassword } from "@/lib/api/auth";
import { ApiProblemError } from "@/lib/api/client";

interface FieldErrors {
  email?: string;
  code?: string;
  newPassword?: string;
}

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/**
 * Password reset with a single-use recovery code (Stage 0.4), reached
 * from the "Forgot your password?" link on sign-in. No email reset
 * exists: the code is the credential. Failures from the API are
 * uniform (the same problem detail for unknown email, wrong, malformed
 * or used codes) and are shown verbatim. Success routes to sign-in
 * with a ?password-reset=1 notice the sign-in form reads.
 */
export function ResetPasswordForm() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const ids = useId();

  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});

  const mutation = useMutation({
    mutationFn: () => resetPassword(email.trim(), code.trim(), newPassword),
    onSuccess: () => {
      navigate("/sign-in?password-reset=1", { replace: true });
    },
  });

  function validate(): boolean {
    const errors: FieldErrors = {};
    if (!email.trim()) {
      errors.email = t("auth.errors.emailRequired");
    } else if (!EMAIL_PATTERN.test(email.trim())) {
      errors.email = t("auth.errors.emailInvalid");
    }
    if (!code.trim()) {
      errors.code = t("reset.codeRequired");
    }
    if (!newPassword) {
      errors.newPassword = t("auth.errors.passwordRequired");
    } else if (newPassword.length < 8) {
      errors.newPassword = t("auth.errors.passwordTooShort");
    }
    setFieldErrors(errors);
    return Object.keys(errors).length === 0;
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending) return;
    if (validate()) {
      mutation.mutate();
    }
  }

  const formError = mutation.isError
    ? mutation.error instanceof ApiProblemError
      ? mutation.error.message
      : t("reset.network")
    : undefined;

  const emailId = `${ids}-email`;
  const codeId = `${ids}-code`;
  const passwordId = `${ids}-new-password`;
  const emailErrorId = `${ids}-email-error`;
  const codeErrorId = `${ids}-code-error`;
  const passwordErrorId = `${ids}-password-error`;
  const passwordHintId = `${ids}-password-hint`;

  return (
    <div className="landing relative min-h-dvh overflow-hidden">
      <div className="landing-glow" aria-hidden="true" />
      <main className="relative z-10 flex min-h-dvh flex-col px-4 py-6 sm:px-8 lg:items-center lg:justify-center lg:py-12">
        <header className="flex w-full max-w-md items-center justify-between lg:mb-4">
          <Logo />
          <ThemeToggle />
        </header>

        <div className="glass-strong mt-8 w-full max-w-md rounded-3xl p-6 sm:p-8 lg:mt-0">
          <h1 className="text-2xl font-semibold tracking-tight">
            {t("reset.title")}
          </h1>
          <p className="mt-1.5 text-sm text-muted-foreground">
            {t("reset.subtitle")}
          </p>

          <form onSubmit={onSubmit} noValidate className="mt-6 space-y-5">
            {formError ? (
              <div
                role="alert"
                aria-live="polite"
                className="flex items-start gap-2.5 rounded-md bg-destructive px-3.5 py-3 text-sm font-medium text-destructive-foreground"
              >
                <AlertCircle
                  aria-hidden="true"
                  className="mt-0.5 size-4 shrink-0"
                />
                <span>{formError}</span>
              </div>
            ) : null}

            <div className="space-y-2">
              <Label htmlFor={emailId}>{t("auth.email")}</Label>
              <Input
                id={emailId}
                name="email"
                type="email"
                autoComplete="email"
                inputMode="email"
                placeholder={t("auth.emailPlaceholder")}
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                aria-invalid={fieldErrors.email ? true : undefined}
                aria-describedby={fieldErrors.email ? emailErrorId : undefined}
              />
              {fieldErrors.email ? (
                <p id={emailErrorId} className="text-sm text-destructive-text">
                  {fieldErrors.email}
                </p>
              ) : null}
            </div>

            <div className="space-y-2">
              <Label htmlFor={codeId}>{t("reset.codeLabel")}</Label>
              <Input
                id={codeId}
                name="recoveryCode"
                type="text"
                autoComplete="off"
                inputMode="text"
                placeholder={t("reset.codePlaceholder")}
                value={code}
                onChange={(event) => setCode(event.target.value)}
                aria-invalid={fieldErrors.code ? true : undefined}
                aria-describedby={fieldErrors.code ? codeErrorId : undefined}
              />
              {fieldErrors.code ? (
                <p id={codeErrorId} className="text-sm text-destructive-text">
                  {fieldErrors.code}
                </p>
              ) : null}
            </div>

            <div className="space-y-2">
              <Label htmlFor={passwordId}>{t("reset.newPasswordLabel")}</Label>
              <div className="relative">
                <Input
                  id={passwordId}
                  name="newPassword"
                  type={showPassword ? "text" : "password"}
                  autoComplete="new-password"
                  placeholder={t("auth.passwordPlaceholder")}
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  aria-invalid={fieldErrors.newPassword ? true : undefined}
                  aria-describedby={
                    [
                      fieldErrors.newPassword ? passwordErrorId : undefined,
                      passwordHintId,
                    ]
                      .filter(Boolean)
                      .join(" ") || undefined
                  }
                  className="pr-12"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="absolute right-0.5 top-1/2 -translate-y-1/2"
                  onClick={() => setShowPassword((value) => !value)}
                  aria-label={
                    showPassword
                      ? t("auth.hidePassword")
                      : t("auth.showPassword")
                  }
                  aria-pressed={showPassword}
                >
                  {showPassword ? (
                    <EyeOff aria-hidden="true" />
                  ) : (
                    <Eye aria-hidden="true" />
                  )}
                </Button>
              </div>
              <p id={passwordHintId} className="text-sm text-muted-foreground">
                {t("reset.newPasswordHint")}
              </p>
              {fieldErrors.newPassword ? (
                <p
                  id={passwordErrorId}
                  className="text-sm text-destructive-text"
                >
                  {fieldErrors.newPassword}
                </p>
              ) : null}
            </div>

            <Button
              type="submit"
              size="lg"
              className="w-full"
              disabled={mutation.isPending}
              aria-busy={mutation.isPending}
            >
              {mutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : null}
              {mutation.isPending ? t("reset.submitting") : t("reset.submit")}
            </Button>
          </form>
        </div>

        <p className="mt-6 text-center text-sm text-muted-foreground lg:w-full lg:max-w-md lg:text-left">
          <Link
            to="/sign-in"
            className="inline-flex min-h-11 items-center font-semibold text-foreground underline-offset-4 hover:underline"
          >
            {t("reset.backToSignIn")}
          </Link>
        </p>
      </main>
    </div>
  );
}
