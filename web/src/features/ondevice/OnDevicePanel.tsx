// SPDX-License-Identifier: AGPL-3.0-only
import {
  AlertCircle,
  CheckCircle2,
  Download,
  Loader2,
  Smartphone,
  Trash2,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import {
  ONDEVICE_MODELS,
  WASM_FALLBACK_MODEL,
  isWasmModelId,
  onDeviceModel,
} from "@/config/ondevice-models";
import { Button } from "@/components/ui/button";
import { useOnline } from "@/lib/useOnline";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

import { probeDevice, type DeviceVerdict } from "./deviceCheck";
import {
  cancelEngineLoad,
  deleteModelCached,
  hasModelCached,
  loadEngine,
  streamOnDevice,
} from "./engine";

type PanelState =
  | "checking"
  | "idle"
  | "downloading"
  | "warming"
  | "ready"
  | "failed"
  | "unsupported";

/**
 * Device check + download manager (plan F9). Size is shown up front,
 * Wi-Fi recommended, progress with cancel, remove any time. After the
 * download a one-sentence warm-up confirms the model actually runs
 * on this device before we call it ready.
 */
export function OnDevicePanel() {
  const { t } = useTranslation();
  const online = useOnline();
  const modelPath = useUiStore((s) => s.modelPath);
  const setModelPath = useUiStore((s) => s.setModelPath);
  const storedModelId = useUiStore((s) => s.onDeviceModelId);
  const downloaded = useUiStore((s) => s.onDeviceDownloaded);
  const setOnDevice = useUiStore((s) => s.setOnDevice);
  const clearOnDevice = useUiStore((s) => s.clearOnDevice);

  const [verdict, setVerdict] = useState<DeviceVerdict | undefined>();
  const [selectedId, setSelectedId] = useState<string>(
    storedModelId ?? ONDEVICE_MODELS[1]!.id,
  );
  const [state, setState] = useState<PanelState>("checking");
  const [progress, setProgress] = useState(0);
  const mounted = useRef(true);
  const cancelled = useRef(false);

  const selected = onDeviceModel(selectedId);
  const isReady = downloaded && storedModelId === selectedId;

  const check = useCallback(async () => {
    setState("checking");
    const result = await probeDevice();
    if (!mounted.current) return;
    setVerdict(result);
    if (result.classification === "unsupported") {
      setState("unsupported");
      return;
    }
    // The verdict decides what can run here: without WebGPU only the
    // processor fallback is offered, even if a WebGPU model was
    // downloaded in another browser; with WebGPU, a downloaded
    // fallback model is offered an upgrade to the recommended tier.
    const wasm = result.reason === "wasm";
    const effectiveId = wasm
      ? WASM_FALLBACK_MODEL.id
      : storedModelId && !isWasmModelId(storedModelId)
        ? storedModelId
        : (result.model?.id ?? selectedId);
    setSelectedId(effectiveId);
    // Trust the cache, not just our flag: site data may have been
    // cleared since the download.
    const cached = await hasModelCached(effectiveId);
    if (!mounted.current) return;
    const readyHere = downloaded && storedModelId === effectiveId && cached;
    if (downloaded && storedModelId === effectiveId && !cached) {
      clearOnDevice();
    }
    setState(readyHere ? "ready" : "idle");
  }, [clearOnDevice, downloaded, selectedId, storedModelId]);

  useEffect(() => {
    mounted.current = true;
    void check();
    return () => {
      mounted.current = false;
    };
    // Run once when the panel opens (plan: check on screen open).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function download() {
    cancelled.current = false;
    setState("downloading");
    setProgress(0);
    try {
      // Ask for persistent storage, but never block the download on
      // it: Firefox shows a permission prompt for persist(), and
      // awaiting it stalls setup at 0% until the user answers
      // (measured in Zen/Firefox on Linux).
      void navigator.storage?.persist?.().catch(() => false);
      await loadEngine(selectedId, (report) => {
        if (mounted.current) setProgress(report.progress);
      });
      if (!mounted.current) return;
      setState("warming");
      const controller = new AbortController();
      await streamOnDevice(
        selectedId,
        [{ role: "user", content: "Say hello in one short sentence." }],
        { maxTokens: 24, signal: controller.signal, onToken: () => {} },
      );
      if (!mounted.current) return;
      setOnDevice(selectedId, true);
      setModelPath("on-device");
      setState("ready");
    } catch {
      // A cancelled download is the user's choice, not a failure.
      if (mounted.current && !cancelled.current) setState("failed");
    }
  }

  async function remove() {
    setState("checking");
    try {
      await deleteModelCached(selectedId);
    } catch {
      /* cache may already be gone */
    }
    clearOnDevice();
    if (mounted.current) setState("idle");
  }

  const sizeLabel = (mb: number) =>
    mb >= 1000
      ? t("ondevice.sizeGb", { size: (mb / 1000).toFixed(1) })
      : t("ondevice.sizeMb", { size: mb });

  if (state === "checking") {
    return (
      <p
        aria-busy="true"
        className="mt-4 flex items-center gap-2 text-sm text-muted-foreground"
      >
        <Loader2 aria-hidden="true" className="size-4 animate-spin" />
        {t("ondevice.checking")}
      </p>
    );
  }

  if (state === "unsupported") {
    return (
      <div className="mt-4 space-y-2">
        <p
          role="status"
          className="flex items-start gap-2.5 text-sm font-medium"
        >
          <Smartphone aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {verdict?.reason === "storage"
            ? t("ondevice.storageLow")
            : t("ondevice.unsupported")}
        </p>
        <p className="text-sm text-muted-foreground">
          {t("ondevice.unsupportedHint")}
        </p>
        <Button type="button" variant="outline" onClick={() => void check()}>
          {t("ondevice.checkDevice")}
        </Button>
      </div>
    );
  }

  const ready = isReady || state === "ready";
  const wasm = verdict?.reason === "wasm";
  const models = wasm ? [WASM_FALLBACK_MODEL] : ONDEVICE_MODELS;

  return (
    <div className="mt-4 space-y-4">
      <p role="status" className="flex items-start gap-2.5 text-sm">
        {ready ? (
          <CheckCircle2 aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
        ) : (
          <Smartphone aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
        )}
        <span>
          {ready
            ? `${t("ondevice.ready")} · ${t("ondevice.chosenModel", { model: selected.name })}`
            : wasm
              ? t("ondevice.wasmLimited", {
                  size: sizeLabel(WASM_FALLBACK_MODEL.approxDownloadMB),
                })
              : verdict?.classification === "limited"
                ? t("ondevice.limited")
                : t("ondevice.good")}
          {modelPath === "on-device" && ready
            ? ` · ${t("connect2.inUse")}`
            : ""}
        </span>
      </p>

      <fieldset>
        <legend className="sr-only">{t("ondevice.title")}</legend>
        <div className={cn("grid gap-2", !wasm && "sm:grid-cols-3")}>
          {models.map((model) => {
            const active = model.id === selectedId;
            return (
              <button
                key={model.id}
                type="button"
                aria-pressed={active}
                disabled={state === "downloading" || state === "warming"}
                onClick={() => {
                  setSelectedId(model.id);
                  setState(
                    downloaded && storedModelId === model.id ? "ready" : "idle",
                  );
                }}
                className={cn(
                  "min-h-11 rounded-2xl border px-3 py-2.5 text-left transition-colors disabled:opacity-60",
                  active
                    ? "border-primary bg-primary text-primary-foreground"
                    : "border-input bg-transparent hover:bg-muted",
                )}
              >
                <span className="block text-sm font-semibold">
                  {model.runtime === "wasm"
                    ? t("ondevice.modelCpu")
                    : model.tier === "S"
                      ? t("ondevice.modelSmall")
                      : model.tier === "M"
                        ? t("ondevice.modelMedium")
                        : t("ondevice.modelLarge")}
                </span>
                <span
                  className={cn(
                    "mt-0.5 block text-xs",
                    active
                      ? "text-primary-foreground/85"
                      : "text-muted-foreground",
                  )}
                >
                  {model.name} · {sizeLabel(model.approxDownloadMB)}
                </span>
              </button>
            );
          })}
        </div>
      </fieldset>

      {state === "downloading" || state === "warming" ? (
        <div className="space-y-2">
          <div
            role="progressbar"
            aria-label={t("ondevice.downloading", {
              percent: Math.round(progress * 100),
            })}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(progress * 100)}
            className="h-2 overflow-hidden rounded-full bg-secondary"
          >
            <div
              className="h-full rounded-full bg-primary transition-[width]"
              style={{ width: `${Math.round(progress * 100)}%` }}
            />
          </div>
          <p aria-live="polite" className="text-sm text-muted-foreground">
            {state === "warming"
              ? t("ondevice.warmup")
              : t("ondevice.downloading", {
                  percent: Math.round(progress * 100),
                })}
          </p>
          <Button
            type="button"
            variant="ghost"
            onClick={() => {
              cancelled.current = true;
              cancelEngineLoad();
              setState("idle");
            }}
          >
            {t("ondevice.cancel")}
          </Button>
        </div>
      ) : ready ? (
        <div className="flex flex-wrap gap-2">
          {modelPath !== "on-device" ? (
            <Button type="button" onClick={() => setModelPath("on-device")}>
              {t("connect2.useThisPath")}
            </Button>
          ) : null}
          <Button type="button" variant="ghost" onClick={() => void remove()}>
            <Trash2 aria-hidden="true" />
            {t("ondevice.remove")}
          </Button>
        </div>
      ) : (
        <div className="space-y-2">
          {state === "failed" ? (
            <p
              role="alert"
              className="flex items-start gap-2.5 text-sm text-destructive-text"
            >
              <AlertCircle
                aria-hidden="true"
                className="mt-0.5 size-4 shrink-0"
              />
              {t("ondevice.failed")}
            </p>
          ) : null}
          <Button
            type="button"
            disabled={!online}
            onClick={() => void download()}
          >
            <Download aria-hidden="true" />
            {state === "failed"
              ? t("ondevice.retry")
              : t("ondevice.download", {
                  size: sizeLabel(selected.approxDownloadMB),
                })}
          </Button>
          <p className="text-sm text-muted-foreground">
            {!online
              ? t("connect2.offlineNote")
              : wasm
                ? t("ondevice.wasmDownloadNote")
                : t("ondevice.downloadNote")}
          </p>
        </div>
      )}
    </div>
  );
}
