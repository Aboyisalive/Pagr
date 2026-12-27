// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Loader2, LogOut, NotebookPen } from "lucide-react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";

import { Logo } from "@/components/Logo";
import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { meQueryKey, signOut } from "@/lib/api/auth";
import type { User } from "@/lib/api/client";

/* Protected app-shell home placeholder (notebook list is F2). */
export function HomePage({ user }: { user: User }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: () => {
      queryClient.removeQueries({ queryKey: meQueryKey });
      navigate("/sign-in", { replace: true });
    },
  });

  const displayName = user.display_name || user.email;

  return (
    <div className="mx-auto flex min-h-dvh w-full max-w-3xl flex-col px-4 py-6">
      <header className="flex items-center justify-between gap-2">
        <Logo />
        <div className="flex items-center gap-1">
          <ThemeToggle />
          <Button
            type="button"
            variant="outline"
            onClick={() => signOutMutation.mutate()}
            disabled={signOutMutation.isPending}
            aria-busy={signOutMutation.isPending}
          >
            {signOutMutation.isPending ? (
              <Loader2 aria-hidden="true" className="animate-spin" />
            ) : (
              <LogOut aria-hidden="true" />
            )}
            {signOutMutation.isPending
              ? t("home.signingOut")
              : t("home.signOut")}
          </Button>
        </div>
      </header>

      <main className="mt-10 space-y-6">
        <div>
          <h1 className="text-2xl font-bold tracking-tight sm:text-3xl">
            {t("home.welcome", { name: displayName })}
          </h1>
          <p className="mt-1.5 text-sm text-muted-foreground">
            {t("home.signedInAs", { email: user.email })}
          </p>
        </div>

        {signOutMutation.isError ? (
          <p
            role="alert"
            aria-live="polite"
            className="rounded-md bg-destructive px-3.5 py-3 text-sm font-medium text-destructive-foreground"
          >
            {t("home.signOutFailed")}
          </p>
        ) : null}

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <NotebookPen aria-hidden="true" className="size-5" />
              {t("home.notebooksTitle")}
            </CardTitle>
            <CardDescription>{t("home.notebooksPlaceholder")}</CardDescription>
          </CardHeader>
          <CardContent />
        </Card>
      </main>
    </div>
  );
}
