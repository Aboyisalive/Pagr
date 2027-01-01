// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Navigate, Route, Routes } from "react-router-dom";
import { Suspense, lazy, type ReactNode } from "react";

import { Logo } from "@/components/Logo";
import { Button } from "@/components/ui/button";
import { AuthForm } from "@/features/auth/AuthForm";
import { ResetPasswordForm } from "@/features/auth/ResetPasswordForm";
import { fetchMe, meQueryKey } from "@/lib/api/auth";
import { ApiProblemError, type User } from "@/lib/api/client";
import { LandingPage } from "@/pages/LandingPage";

// Route-level code splitting: the landing page must not ship the whole
// app (workspace editor, PDF viewer, connect flow) in the first bundle.
const NotebookListPage = lazy(() =>
  import("@/pages/NotebookListPage").then((m) => ({
    default: m.NotebookListPage,
  })),
);
const ConnectPage = lazy(() =>
  import("@/pages/ConnectPage").then((m) => ({ default: m.ConnectPage })),
);
const AccountPage = lazy(() =>
  import("@/pages/AccountPage").then((m) => ({ default: m.AccountPage })),
);
const WorkspacePage = lazy(() =>
  import("@/pages/WorkspacePage").then((m) => ({
    default: m.WorkspacePage,
  })),
);
const LaunchPage = lazy(() =>
  import("@/pages/LaunchPage").then((m) => ({ default: m.LaunchPage })),
);
const OAuthReturnPage = lazy(() =>
  import("@/pages/OAuthReturnPage").then((m) => ({
    default: m.OAuthReturnPage,
  })),
);
const LegalPage = lazy(() =>
  import("@/pages/LegalPage").then((m) => ({ default: m.LegalPage })),
);
const NotFoundPage = lazy(() =>
  import("@/pages/NotFoundPage").then((m) => ({ default: m.NotFoundPage })),
);

function RouteFallback() {
  const { t } = useTranslation();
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

/** Gate for signed-in screens: resolves the session via GET /api/v1/me. */
function Protected({ children }: { children: (user: User) => ReactNode }) {
  const { t } = useTranslation();
  const me = useQuery({
    queryKey: meQueryKey,
    queryFn: fetchMe,
    retry: (failureCount, error) =>
      !(error instanceof ApiProblemError && error.status === 401) &&
      failureCount < 2,
  });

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
    <Suspense fallback={<RouteFallback />}>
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
        element={<Protected>{(user) => <ConnectPage user={user} />}</Protected>}
      />
      <Route
        path="/app/account"
        element={<Protected>{(user) => <AccountPage user={user} />}</Protected>}
      />
      <Route
        path="/app/notebooks/:id"
        element={<Protected>{(user) => <WorkspacePage user={user} />}</Protected>}
      />
      <Route path="/terms" element={<LegalPage kind="terms" />} />
      <Route path="/privacy" element={<LegalPage kind="privacy" />} />
      <Route path="/sign-in" element={<AuthForm mode="sign-in" />} />
      <Route path="/sign-up" element={<AuthForm mode="sign-up" />} />
      <Route path="/reset-password" element={<ResetPasswordForm />} />
      <Route path="*" element={<NotFoundPage />} />
    </Routes>
    </Suspense>
  );
}
