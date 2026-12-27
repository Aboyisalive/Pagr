// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Navigate, Route, Routes } from "react-router-dom";
import type { ReactNode } from "react";

import { Logo } from "@/components/Logo";
import { Button } from "@/components/ui/button";
import { AuthForm } from "@/features/auth/AuthForm";
import { fetchMe, meQueryKey } from "@/lib/api/auth";
import { guestTestingEnabled } from "@/lib/guest";
import { ApiProblemError, type User } from "@/lib/api/client";
import { NotebookListPage } from "@/pages/NotebookListPage";
import { ConnectPage } from "@/pages/ConnectPage";
import { WorkspacePage } from "@/pages/WorkspacePage";
import { LandingPage } from "@/pages/LandingPage";
import { LaunchPage } from "@/pages/LaunchPage";
import { OAuthReturnPage } from "@/pages/OAuthReturnPage";

/** Gate for signed-in screens: resolves the session via GET /api/v1/me. */
function Protected({ children }: { children: (user: User) => ReactNode }) {
  const { t } = useTranslation();
  // TEMPORARY (testing only): guest entry via "Start free".
  const guest = guestTestingEnabled();
  const me = useQuery({
    queryKey: meQueryKey,
    queryFn: fetchMe,
    enabled: !guest,
    retry: (failureCount, error) =>
      !(error instanceof ApiProblemError && error.status === 401) &&
      failureCount < 2,
  });

  if (guest) {
    return (
      <>
        {children({
          id: "00000000-0000-0000-0000-000000000000",
          email: "guest@pagr.local",
          display_name: "Guest",
          ui_language: "en",
          created_at: new Date(0).toISOString(),
          updated_at: new Date(0).toISOString(),
        })}
      </>
    );
  }

  if (me.isPending) {
    return (
      <main
        className="app-shell flex min-h-dvh flex-col items-center justify-center gap-4 px-4"
        aria-busy="true"
      >
        <Logo />
        <p className="flex items-center gap-2 text-sm text-muted-foreground">
          <Loader2 aria-hidden="true" className="size-4 animate-spin" />
          {t("shell.loading")}
        </p>
      </main>
    );
  }

  if (me.isError) {
    if (me.error instanceof ApiProblemError && me.error.status === 401) {
      return <Navigate to="/sign-in" replace />;
    }
    return (
      <main className="app-shell flex min-h-dvh flex-col items-center justify-center gap-4 px-4 text-center">
        <Logo />
        <p role="alert" className="text-sm text-muted-foreground">
          {t("shell.loadFailed")}
        </p>
        <Button type="button" onClick={() => void me.refetch()}>
          {t("shell.retry")}
        </Button>
      </main>
    );
  }

  return <>{children(me.data)}</>;
}

export default function App() {
  return (
    <Routes>
      <Route path="/" element={<LandingPage />} />
      <Route
        path="/app"
        element={
          <Protected>{(user) => <NotebookListPage user={user} />}</Protected>
        }
      />
      <Route
        path="/app/start"
        element={<Protected>{() => <LaunchPage />}</Protected>}
      />
      <Route
        path="/settings/connections/:provider"
        element={<Protected>{() => <OAuthReturnPage />}</Protected>}
      />
      <Route
        path="/app/connect"
        element={<Protected>{() => <ConnectPage />}</Protected>}
      />
      <Route
        path="/app/notebooks/:id"
        element={<Protected>{() => <WorkspacePage />}</Protected>}
      />
      <Route path="/sign-in" element={<AuthForm mode="sign-in" />} />
      <Route path="/sign-up" element={<AuthForm mode="sign-up" />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
