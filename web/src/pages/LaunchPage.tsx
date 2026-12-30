// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CheckCircle2, Cloud, Cpu } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useNavigate } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { Button } from "@/components/ui/button";
import {
  connectionsQueryKey,
  listConnections,
  usableConnection,
} from "@/lib/api/connections";
import {
  probeDevice,
  type DeviceVerdict,
} from "@/features/ondevice/deviceCheck";
import { dismissLaunch, useUiStore } from "@/store/ui";

/**
 * Launch choice (plan F8): shown on first launch and whenever there
 * is no working AI connection. First choice only — on this device
 * vs bring your own AI; the BYO sign-in/API-key steps live on
 * Connect a model. "Decide later" goes to the notebook list with
 * its banner.
 */
export function LaunchPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const setLaunchSeen = useUiStore((s) => s.setLaunchSeen);
  const setModelPath = useUiStore((s) => s.setModelPath);
  const onDeviceDownloaded = useUiStore((s) => s.onDeviceDownloaded);
  const localEndpoint = useUiStore((s) => s.localEndpoint);
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);

  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const [verdict, setVerdict] = useState<DeviceVerdict | undefined>();
  useEffect(() => {
    let live = true;
    probeDevice()
      .then((v) => {
        if (live) setVerdict(v);
      })
      .catch(() => {
        if (live)
          setVerdict({ classification: "unsupported", reason: "unknown" });
      });
    return () => {
      live = false;
    };
  }, []);
  const unsupported =
    verdict?.classification === "unsupported" && !onDeviceDownloaded;
  const hasConnection = Boolean(
    usableConnection(connections.data, {
      connectionId: selectedConnectionId,
      model: selectedModel,
    }),
  );
  const hasWorkingPath =
    hasConnection || onDeviceDownloaded || Boolean(localEndpoint);

  useEffect(() => {
    setLaunchSeen();
  }, [setLaunchSeen]);

  return (
    <AppShell>
      <main className="rise-in mx-auto w-full max-w-3xl flex-1 pt-8 sm:pt-12">
        <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
          {t("launch.title")}{" "}
          <span className="serif-accent">{t("launch.titleAccent")}</span>
        </h1>
        <p className="mt-2 max-w-xl text-sm text-muted-foreground">
          {t("launch.subtitle")}
        </p>

        {hasWorkingPath ? (
          <p
            role="status"
            className="glass app-panel mt-6 flex flex-wrap items-center gap-3 p-5 text-sm font-medium"
          >
            <CheckCircle2 aria-hidden="true" className="size-4 shrink-0" />
            <span className="min-w-0 flex-1">
              {t("launch.alreadyConnected")}
            </span>
            <Button asChild>
              <Link to="/app">{t("launch.goToNotebooks")}</Link>
            </Button>
          </p>
        ) : null}

        <div className="mt-6 grid gap-4 sm:grid-cols-2">
          <section
            aria-label={t("launch.onDeviceTitle")}
            className="glass-strong app-panel flex flex-col p-5"
          >
            <Cpu aria-hidden="true" className="size-6" />
            <h2 className="mt-3 text-lg font-semibold">
              {t("launch.onDeviceTitle")}
            </h2>
            <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
              {t("launch.onDeviceBody")}
            </p>
            <p role="status" className="mt-2 flex-1 text-sm font-medium">
              {!verdict
                ? t("launch.deviceChecking")
                : verdict.classification === "good"
                  ? t("launch.deviceGood")
                  : verdict.reason === "wasm"
                    ? t("launch.deviceWasm")
                    : verdict.classification === "limited"
                      ? t("launch.deviceLimited")
                      : t("launch.deviceUnsupported")}
            </p>
            <Button
              type="button"
              className="mt-4 self-start"
              disabled={unsupported}
              onClick={() => {
                setModelPath("on-device");
                navigate("/app/connect#on-device");
              }}
            >
              {onDeviceDownloaded
                ? t("launch.onDeviceReady")
                : verdict?.classification === "limited"
                  ? t("launch.onDeviceLimitedAction")
                  : t("launch.onDeviceAction")}
              <ArrowRight aria-hidden="true" />
            </Button>
          </section>

          <section
            aria-label={t("launch.byoTitle")}
            className="glass app-panel flex flex-col p-5"
          >
            <Cloud aria-hidden="true" className="size-6" />
            <h2 className="mt-3 text-lg font-semibold">
              {t("launch.byoTitle")}
            </h2>
            <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
              {t("launch.byoBody")}
            </p>
            <div className="mt-4 flex flex-1 flex-col justify-end gap-2">
              <Button
                asChild
                className="min-h-11 w-full sm:w-auto sm:self-start"
              >
                <Link to="/app/connect#byo">
                  {t("launch.byoAction")}
                  <ArrowRight aria-hidden="true" />
                </Link>
              </Button>
            </div>
          </section>
        </div>

        <p className="mt-6">
          <Button
            type="button"
            variant="ghost"
            onClick={() => {
              dismissLaunch();
              navigate("/app");
            }}
          >
            {t("launch.decideLater")}
          </Button>
        </p>
      </main>
    </AppShell>
  );
}
