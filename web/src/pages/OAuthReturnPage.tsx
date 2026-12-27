// SPDX-License-Identifier: AGPL-3.0-only
import { useQueryClient } from "@tanstack/react-query";
import { AlertCircle, Loader2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useParams, useSearchParams } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { Button } from "@/components/ui/button";
import {
  completeOAuthCallback,
  connectionsQueryKey,
  type OAuthProvider,
} from "@/lib/api/connections";
import { useUiStore } from "@/store/ui";

/**
 * OAuth return shim at /settings/connections/<provider> (plan 6.2).
 * Two deployments land here:
 *  - provider redirects straight here with code+state (the shipped
 *    callback defaults): forward them to the server callback in JSON
 *    mode, then continue to Connect a model;
 *  - server callback redirects here with ?connected=<provider> or
 *    ?connection_error=<code>: pass through to Connect a model,
 *    which shows the result.
 * The code is stripped from the URL as soon as we leave this page.
 */
export function OAuthReturnPage() {
  const { t } = useTranslation();
  const { provider } = useParams();
  const [searchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const setModelPath = useUiStore((s) => s.setModelPath);
  const [failed, setFailed] = useState(false);
  const started = useRef(false);

  const isProvider = provider === "openrouter" || provider === "chatgpt";
  const connected = searchParams.get("connected");
  const connectionError = searchParams.get("connection_error");
  const code = searchParams.get("code");
  const providerError = searchParams.get("error");

  useEffect(() => {
    if (!isProvider || connected || connectionError || started.current) {
      return;
    }
    if (!code && !providerError) return;
    started.current = true;
    const params = new URLSearchParams();
    for (const key of ["code", "state", "client_id", "scope", "error"]) {
      const value = searchParams.get(key);
      if (value) params.set(key, value);
    }
    completeOAuthCallback(provider as OAuthProvider, params)
      .then(async () => {
        setModelPath("connection");
        await queryClient.invalidateQueries({
          queryKey: connectionsQueryKey,
        });
        window.location.replace(
          `/app/connect?connected=${encodeURIComponent(provider as string)}`,
        );
      })
      .catch(() => setFailed(true));
  }, [
    isProvider,
    connected,
    connectionError,
    code,
    providerError,
    provider,
    searchParams,
    queryClient,
    setModelPath,
  ]);

  if (!isProvider) return <Navigate to="/app/connect" replace />;
  if (connected || connectionError) {
    const query = connected
      ? `connected=${encodeURIComponent(connected)}`
      : `connection_error=${encodeURIComponent(connectionError ?? "")}`;
    return <Navigate to={`/app/connect?${query}`} replace />;
  }
  if (!code && !providerError) {
    return <Navigate to="/app/connect" replace />;
  }

  return (
    <AppShell>
      <main className="rise-in mx-auto w-full max-w-xl flex-1 pt-12">
        {failed ? (
          <div className="glass app-panel space-y-3 p-5">
            <p role="alert" className="flex items-start gap-2.5 text-sm">
              <AlertCircle
                aria-hidden="true"
                className="mt-0.5 size-4 shrink-0"
              />
              {t("connect2.returnFailed")}
            </p>
            <Button asChild>
              <Link to="/app/connect">{t("connect2.backToConnect")}</Link>
            </Button>
          </div>
        ) : (
          <div aria-busy="true" className="glass app-panel space-y-2 p-5">
            <h1 className="flex items-center gap-2 text-lg font-semibold">
              <Loader2 aria-hidden="true" className="size-5 animate-spin" />
              {t("connect2.returnTitle")}
            </h1>
            <p className="text-sm text-muted-foreground">
              {t("connect2.returnBody")}
            </p>
          </div>
        )}
      </main>
    </AppShell>
  );
}
