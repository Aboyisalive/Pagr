// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Eye, EyeOff, Loader2 } from "lucide-react";
import { Suspense, lazy, useEffect, useId, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router-dom";
import { disableGuestTesting } from "@/lib/guest";

import { Logo } from "@/components/Logo";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { meQueryKey, signIn, signUp } from "@/lib/api/auth";
import { ApiProblemError, type User } from "@/lib/api/client";

export type AuthMode = "sign-in" | "sign-up";

// Landing tunnel, confined to the desktop visual half.
const TunnelCanvas = lazy(() =>
  import("@/components/landing/TunnelCanvas").then((m) => ({
    default: m.TunnelCanvas,
  })),
);

interface FieldErrors {
  email?: string;
  password?: string;
}

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/**
 * Shared sign-in / sign-up screen. Mobile-first: one column, full-width
 * 44px+ targets, works at 360px. Errors from the API arrive as problem
 * details and are announced via an aria-live region.
 */
export function AuthForm({ mode }: { mode: AuthMode }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const ids = useId();

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [isDesktop, setIsDesktop] = useState(false);
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(min-width: 1024px)");
    const update = () => setIsDesktop(mq.matches);
    update();
    mq.addEventListener("change", update);
    return () => mq.removeEventListener("change", update);
  }, []);

  const isSignUp = mode === "sign-up";

  const mutation = useMutation<User, Error>({
    mutationFn: () =>
      isSignUp
        ? signUp({
            email: email.trim(),
            password,
            displayName: displayName.trim() || undefined,
          })
        : signIn(email.trim(), password),
    onSuccess: (user) => {
      queryClient.setQueryData(meQueryKey, user);
      disableGuestTesting();
      navigate("/app", { replace: true });
    },
  });

  function validate(): boolean {
    const errors: FieldErrors = {};
    if (!email.trim()) {
      errors.email = t("auth.errors.emailRequired");
    } else if (!EMAIL_PATTERN.test(email.trim())) {
      errors.email = t("auth.errors.emailInvalid");
    }
    if (!password) {
      errors.password = t("auth.errors.passwordRequired");
    } else if (isSignUp && password.length < 8) {
      errors.password = t("auth.errors.passwordTooShort");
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
      : t("auth.errors.network")
    : undefined;

  const emailId = `${ids}-email`;
  const passwordId = `${ids}-password`;
  const nameId = `${ids}-display-name`;
  const emailErrorId = `${ids}-email-error`;
  const passwordErrorId = `${ids}-password-error`;
  const passwordHintId = `${ids}-password-hint`;

  return (
    <div className="landing relative min-h-dvh overflow-hidden">
      <div className="landing-glow" aria-hidden="true" />
      <div className="relative z-10 mx-auto grid min-h-dvh w-full max-w-6xl lg:grid-cols-2">
        {/* Desktop brand panel — landing design language */}
        <aside className="auth-visual relative hidden flex-col justify-between overflow-hidden p-12 lg:flex">
          {isDesktop ? (
            <Suspense fallback={null}>
              <TunnelCanvas />
            </Suspense>
          ) : null}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 bg-[radial-gradient(42rem_28rem_at_25%_15%,rgb(200_16_46/0.28),transparent_65%),radial-gradient(30rem_22rem_at_85%_85%,rgb(200_16_46/0.18),transparent_65%),radial-gradient(rgb(237_234_230/0.13)_1px,transparent_1px)] [background-size:auto,auto,22px_22px]"
          />
          <div className="relative z-10 flex items-center justify-between">
            <span aria-hidden="true">
              <Logo />
            </span>
            <span className="font-mono text-[11px] uppercase tracking-[0.2em] text-muted-foreground">
              {t("auth.panelLabel")}
            </span>
          </div>
          <div className="relative z-10">
            <p className="font-mono text-xs uppercase tracking-[0.25em] text-primary">
              {isSignUp ? t("auth.signUpKicker") : t("auth.signInKicker")}
            </p>
            <h1 className="mt-4 text-5xl font-semibold leading-[1.05] tracking-tight">
              {t("auth.headlineLead")}{" "}
              <span className="serif-accent text-primary">
                {t("auth.headlineAccent")}
              </span>
            </h1>
            <p className="mt-5 max-w-md text-base text-muted-foreground">
              {t("auth.panelBody")}
            </p>
            <ul className="mt-8 space-y-2.5 font-mono text-xs uppercase tracking-wider text-muted-foreground">
              <li>{t("auth.panelPoint1")}</li>
              <li>{t("auth.panelPoint2")}</li>
              <li>{t("auth.panelPoint3")}</li>
            </ul>
            <div className="glass-strong mt-10 max-w-md rounded-2xl p-5">
              <p className="font-mono text-[11px] uppercase tracking-[0.2em] text-muted-foreground">
                {t("auth.mockLabel")}
              </p>
              <p className="mt-2.5 text-sm leading-relaxed">
                {t("auth.mockAnswer")}{" "}
                <span className="rounded bg-primary px-1.5 py-0.5 font-mono text-[11px] font-semibold text-primary-foreground">
                  [1]
                </span>
              </p>
              <p className="mt-3 font-mono text-[11px] text-muted-foreground">
                {t("auth.mockSource")}
              </p>
            </div>
          </div>
          <p className="relative z-10 font-mono text-[11px] uppercase tracking-[0.2em] text-muted-foreground">
            {t("auth.panelFooter")}
          </p>
        </aside>

        <main className="flex flex-col px-4 py-6 sm:px-8 lg:justify-center lg:py-12 lg:pr-12">
          <header className="flex items-center justify-between lg:hidden">
            <Logo />
            <ThemeToggle />
          </header>
          <div className="hidden justify-end lg:flex">
            <ThemeToggle />
          </div>

          {/* Mobile hero */}
          <div className="mt-10 lg:hidden">
            <p className="font-mono text-[11px] uppercase tracking-[0.25em] text-primary">
              {isSignUp ? t("auth.signUpKicker") : t("auth.signInKicker")}
            </p>
            <h1 className="mt-3 text-4xl font-semibold leading-[1.05] tracking-tight">
              {t("auth.headlineLead")}{" "}
              <span className="serif-accent text-primary">
                {t("auth.headlineAccent")}
              </span>
            </h1>
          </div>

          <div className="glass-strong mt-8 rounded-3xl p-6 sm:p-8 lg:mt-6">
            <h2 className="text-2xl font-semibold tracking-tight">
              {isSignUp ? t("auth.signUpTitle") : t("auth.signInTitle")}
            </h2>
            <p className="mt-1.5 text-sm text-muted-foreground">
              {isSignUp ? t("auth.signUpSubtitle") : t("auth.signInSubtitle")}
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

              {isSignUp ? (
                <div className="space-y-2">
                  <Label htmlFor={nameId}>
                    {t("auth.displayNameOptional")}
                  </Label>
                  <Input
                    id={nameId}
                    name="displayName"
                    type="text"
                    autoComplete="name"
                    placeholder={t("auth.displayNamePlaceholder")}
                    value={displayName}
                    onChange={(event) => setDisplayName(event.target.value)}
                  />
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
                  aria-describedby={
                    fieldErrors.email ? emailErrorId : undefined
                  }
                />
                {fieldErrors.email ? (
                  <p
                    id={emailErrorId}
                    className="text-sm text-destructive-text"
                  >
                    {fieldErrors.email}
                  </p>
                ) : null}
              </div>

              <div className="space-y-2">
                <Label htmlFor={passwordId}>{t("auth.password")}</Label>
                <div className="relative">
                  <Input
                    id={passwordId}
                    name="password"
                    type={showPassword ? "text" : "password"}
                    autoComplete={
                      isSignUp ? "new-password" : "current-password"
                    }
                    placeholder={t("auth.passwordPlaceholder")}
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    aria-invalid={fieldErrors.password ? true : undefined}
                    aria-describedby={
                      [
                        fieldErrors.password ? passwordErrorId : undefined,
                        isSignUp ? passwordHintId : undefined,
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
                {isSignUp ? (
                  <p
                    id={passwordHintId}
                    className="text-sm text-muted-foreground"
                  >
                    {t("auth.passwordHint")}
                  </p>
                ) : null}
                {fieldErrors.password ? (
                  <p
                    id={passwordErrorId}
                    className="text-sm text-destructive-text"
                  >
                    {fieldErrors.password}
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
                {mutation.isPending
                  ? isSignUp
                    ? t("auth.signingUp")
                    : t("auth.signingIn")
                  : isSignUp
                    ? t("auth.signUp")
                    : t("auth.signIn")}
              </Button>
            </form>
          </div>

          <p className="mt-6 text-center text-sm text-muted-foreground lg:text-left">
          {isSignUp ? t("auth.haveAccount") : t("auth.noAccount")}{" "}
          <Link
            to={isSignUp ? "/sign-in" : "/sign-up"}
            className="inline-flex min-h-11 items-center font-semibold text-foreground underline-offset-4 hover:underline"
          >
            {isSignUp ? t("auth.signIn") : t("auth.createAccount")}
          </Link>
          </p>
        </main>
      </div>
    </div>
  );
}
