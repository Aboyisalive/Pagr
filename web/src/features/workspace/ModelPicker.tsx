// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, Cpu, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { onDeviceModel } from "@/config/ondevice-models";
import { Input } from "@/components/ui/input";
import {
  connectionsQueryKey,
  listConnectionModels,
  listConnections,
  type ProviderConnection,
} from "@/lib/api/connections";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

/**
 * Model picker (Phase 11): searchable models for the active
 * connection (free badge), plus "This device" and a local endpoint
 * when configured. The choice is remembered per notebook and also
 * becomes the device-wide default.
 */
export function ModelPicker({
  notebookId,
  usable,
}: {
  notebookId: string;
  usable?: { connection: ProviderConnection; model: string };
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [search, setSearch] = useState("");
  const onDeviceDownloaded = useUiStore((s) => s.onDeviceDownloaded);
  const onDeviceModelId = useUiStore((s) => s.onDeviceModelId);
  const localEndpoint = useUiStore((s) => s.localEndpoint);
  const modelPath = useUiStore(
    (s) => s.notebookModels[notebookId]?.path ?? s.modelPath,
  );
  const setNotebookModel = useUiStore((s) => s.setNotebookModel);
  const setSelectedModel = useUiStore((s) => s.setSelectedModel);
  const setModelPath = useUiStore((s) => s.setModelPath);

  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
    enabled: open,
  });
  const models = useQuery({
    queryKey: ["connection-models", usable?.connection.id],
    // Provider catalogues can run to hundreds of models and the
    // picker searches them client-side: take the widest API page.
    queryFn: () =>
      listConnectionModels(usable?.connection.id as string, { limit: 500 }),
    enabled: open && Boolean(usable),
    retry: false,
  });

  const currentLabel =
    modelPath === "on-device" && onDeviceDownloaded
      ? t("workspace.thisDevice")
      : modelPath === "local-endpoint" && localEndpoint
        ? localEndpoint.model
        : usable?.model;

  const visible = useMemo(() => {
    const q = search.trim().toLowerCase();
    return [...(models.data ?? [])]
      .filter(
        (m) =>
          !q ||
          m.id.toLowerCase().includes(q) ||
          m.name.toLowerCase().includes(q),
      )
      .sort((a, b) => Number(b.free) - Number(a.free))
      .slice(0, 50);
  }, [models.data, search]);

  if (!usable && !onDeviceDownloaded && !localEndpoint) return null;

  const pickConnectionModel = (connectionId: string, model: string) => {
    setNotebookModel(notebookId, { connectionId, model, path: "connection" });
    setSelectedModel(connectionId, model);
    setModelPath("connection");
    setOpen(false);
  };

  return (
    <div className="px-2 pb-2">
      <button
        type="button"
        aria-expanded={open}
        aria-label={
          currentLabel
            ? `${t("workspace.modelPickerLabel")}: ${currentLabel}`
            : t("workspace.modelPickerLabel")
        }
        onClick={() => setOpen((v) => !v)}
        className="inline-flex min-h-9 max-w-full items-center gap-1.5 rounded-full bg-secondary px-3 text-xs font-semibold text-secondary-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span className="truncate">
          {currentLabel ?? t("workspace.modelPickerLabel")}
        </span>
        <ChevronDown
          aria-hidden="true"
          className={cn(
            "size-3.5 shrink-0 transition-transform",
            open && "rotate-180",
          )}
        />
      </button>
      {open ? (
        <div className="glass app-panel mt-2 space-y-2 p-3">
          {onDeviceDownloaded ? (
            <button
              type="button"
              aria-pressed={modelPath === "on-device"}
              onClick={() => {
                setNotebookModel(notebookId, { path: "on-device" });
                setModelPath("on-device");
                setOpen(false);
              }}
              className="flex min-h-11 w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-sm font-medium transition-colors hover:bg-muted"
            >
              <Cpu aria-hidden="true" className="size-4 shrink-0" />
              {t("workspace.thisDevice")}
              {onDeviceModelId ? (
                <span className="truncate text-xs text-muted-foreground">
                  {onDeviceModel(onDeviceModelId).name}
                </span>
              ) : null}
            </button>
          ) : null}
          {localEndpoint ? (
            <button
              type="button"
              aria-pressed={modelPath === "local-endpoint"}
              onClick={() => {
                setNotebookModel(notebookId, { path: "local-endpoint" });
                setModelPath("local-endpoint");
                setOpen(false);
              }}
              className="flex min-h-11 w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-sm font-medium transition-colors hover:bg-muted"
            >
              {t("workspace.pathLocal")}
              <span className="truncate text-xs text-muted-foreground">
                {localEndpoint.model}
              </span>
            </button>
          ) : null}
          {(connections.data ?? [])
            .filter((c) => c.status === "active" && c.default_model)
            .filter((c) => c.id !== usable?.connection.id)
            .map((c) => (
              <button
                key={c.id}
                type="button"
                onClick={() =>
                  pickConnectionModel(c.id, c.default_model as string)
                }
                className="flex min-h-11 w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-sm font-medium transition-colors hover:bg-muted"
              >
                <span className="min-w-0 flex-1 truncate">
                  {c.label || c.kind}
                </span>
                <span className="truncate text-xs text-muted-foreground">
                  {c.default_model}
                </span>
              </button>
            ))}
          {usable ? (
            <>
              <div className="relative">
                <Search
                  aria-hidden="true"
                  className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
                />
                <Input
                  type="search"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder={t("workspace.searchModels")}
                  aria-label={t("workspace.searchModels")}
                  className="pl-9"
                />
              </div>
              {models.isError ? (
                <p role="alert" className="text-sm text-muted-foreground">
                  {t("workspace.modelPickerFailed")}
                </p>
              ) : visible.length === 0 && !models.isPending ? (
                <p className="text-sm text-muted-foreground">
                  {t("workspace.noModelsFound")}
                </p>
              ) : (
                <ul className="max-h-64 space-y-1 overflow-y-auto pr-1">
                  {visible.map((model) => (
                    <li key={model.id}>
                      <button
                        type="button"
                        aria-pressed={usable.model === model.id}
                        onClick={() =>
                          pickConnectionModel(usable.connection.id, model.id)
                        }
                        className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 py-2 text-left transition-colors hover:bg-muted"
                      >
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-sm font-medium">
                            {model.name}
                          </span>
                          <span className="block truncate text-xs text-muted-foreground">
                            {model.id}
                          </span>
                        </span>
                        {model.free ? (
                          <span className="shrink-0 rounded-full bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground">
                            {t("connect.free")}
                          </span>
                        ) : null}
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
