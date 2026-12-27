// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { useUiStore } from "@/store/ui";

/**
 * On-device setup entry (F8). The device check and download manager
 * land with F9; choosing this path is recorded now so the launch
 * choice and Connect page agree.
 */
export function OnDevicePanel() {
  const { t } = useTranslation();
  const modelPath = useUiStore((s) => s.modelPath);
  const setModelPath = useUiStore((s) => s.setModelPath);
  const downloaded = useUiStore((s) => s.onDeviceDownloaded);
  return (
    <div className="mt-4 flex flex-wrap items-center gap-3">
      <Button
        type="button"
        variant={modelPath === "on-device" ? "secondary" : "default"}
        onClick={() => setModelPath("on-device")}
      >
        {downloaded ? t("ondevice.ready") : t("launch.onDeviceAction")}
      </Button>
      {modelPath === "on-device" ? (
        <span className="text-sm font-medium">{t("connect2.inUse")}</span>
      ) : null}
    </div>
  );
}
