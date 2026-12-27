// SPDX-License-Identifier: AGPL-3.0-only
import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  AlertCircle,
  CheckCircle2,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  PlugZap,
  Search,
  Trash2,
} from "lucide-react";
import { useId, useMemo, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiProblemError } from "@/lib/api/client";
import {
  connectionsQueryKey,
  createOpenRouterConnection,
  deleteConnection,
  listConnections,
  testConnection,
  usableConnection,
  type ProviderConnection,
  type ProviderModel,
} from "@/lib/api/connections";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

interface PickerState {
  connectionId: string;
  models: ProviderModel[];
  /** Present only during first setup, while the pasted key is in memory. */
  apiKey?: string;
}

export function ConnectPage() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const ids = useId();
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);
  const setSelectedModel = useUiStore((s) => s.setSelectedModel);
  const clearSelectedModel = useUiStore((s) => s.clearSelectedModel);

  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: listConnections,
  });
  const usable = usableConnection(connections.data, {
    connectionId: selectedConnectionId,
    model: selectedModel,
  });

  const [apiKey, setApiKey] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [error, setError] = useState<string | undefined>();
  const [picker, setPicker] = useState<PickerState | undefined>();
  const [modelSearch, setModelSearch] = useState("");
  const [savedModel, setSavedModel] = useState<string | undefined>();

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: connectionsQueryKey });

  const connectMutation = useMutation({
    mutationFn: async (key: string): Promise<PickerState> => {
      const connection = await createOpenRouterConnection({ apiKey: key });
      try {
        const result = await testConnection(connection.id);
        if (!result.ok) throw new Error("test failed");
        return {
          connectionId: connection.id,
          models: result.models,
          apiKey: key,
        };
      } catch (err) {
        // A key that does not test clean should not linger as a
        // broken connection.
        await deleteConnection(connection.id).catch(() => undefined);
        throw err;
      }
    },
    onSuccess: async (state) => {
      setError(undefined);
      setSavedModel(undefined);
      setPicker(state);
      await invalidate();
    },
    onError: (err) => {
      setError(
        err instanceof ApiProblemError && err.status === 400
          ? t("connect.createFailed")
          : t("connect.testFailed"),
      );
      void invalidate();
    },
  });

  const pickMutation = useMutation({
    mutationFn: async (model: ProviderModel) => {
      if (!picker) throw new Error("no picker");
      if (picker.apiKey) {
        // No PATCH endpoint exists for default_model, so set it the
        // only way the API allows: recreate with the default, then
        // remove the provisional connection. The key never leaves
        // memory except to the API that already stored it.
        const created = await createOpenRouterConnection({
          apiKey: picker.apiKey,
          defaultModel: model.id,
        });
        await deleteConnection(picker.connectionId).catch(() => undefined);
        return { connectionId: created.id, model: model.id };
      }
      return { connectionId: picker.connectionId, model: model.id };
    },
    onSuccess: async ({ connectionId, model }) => {
      setSelectedModel(connectionId, model);
      setSavedModel(model);
      setPicker(undefined);
      setApiKey("");
      await invalidate();
    },
    onError: () => setError(t("connect.modelSaveFailed")),
  });

  const testExistingMutation = useMutation({
    mutationFn: async (connection: ProviderConnection) => {
      const result = await testConnection(connection.id);
      return { connectionId: connection.id, models: result.models };
    },
    onSuccess: (state) => {
      setError(undefined);
      setSavedModel(undefined);
      setPicker(state);
    },
    onError: () => setError(t("connect.testFailed")),
  });

  const disconnectMutation = useMutation({
    mutationFn: (id: string) => deleteConnection(id),
    onSuccess: async (_data, id) => {
      if (id === selectedConnectionId) clearSelectedModel();
      await invalidate();
    },
    onError: () => setError(t("connect.disconnectFailed")),
  });

  function onConnect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const key = apiKey.trim();
    if (!key) {
      setError(t("connect.keyRequired"));
      return;
    }
    setError(undefined);
    connectMutation.mutate(key);
  }

  const visibleModels = useMemo(() => {
    if (!picker) return [];
    const q = modelSearch.trim().toLowerCase();
    return [...picker.models]
      .filter(
        (m) =>
          !q ||
          m.id.toLowerCase().includes(q) ||
          m.name.toLowerCase().includes(q),
      )
      .sort((a, b) => Number(b.free) - Number(a.free))
      .slice(0, 50);
  }, [picker, modelSearch]);

  return (
    <AppShell>
      <main className="rise-in mx-auto w-full max-w-3xl flex-1 pt-8 sm:pt-12">
        <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
          {t("connect.title")}{" "}
          <span className="serif-accent">{t("connect.titleAccent")}</span>
        </h1>
        <p className="mt-2 max-w-xl text-sm text-muted-foreground">
          {t("connect.subtitle")}
        </p>

        {error ? (
          <p
            role="alert"
            className="mt-6 flex items-start gap-2.5 rounded-2xl bg-destructive px-4 py-3 text-sm font-medium text-destructive-foreground"
          >
            <AlertCircle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            {error}
          </p>
        ) : null}

        {savedModel ? (
          <div className="glass app-panel mt-6 space-y-3 p-5" role="status">
            <p className="flex items-start gap-2.5 text-sm font-medium">
              <CheckCircle2 aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
              {t("connect.modelSaved", { model: savedModel })}
            </p>
            <Button asChild>
              <Link to="/app">{t("connect.goToNotebooks")}</Link>
            </Button>
          </div>
        ) : null}

        {connections.isPending ? (
          <p
            aria-busy="true"
            className="mt-8 flex items-center gap-2 text-sm text-muted-foreground"
          >
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            {t("shell.loading")}
          </p>
        ) : connections.isError ? (
          <div className="glass app-panel mt-8 space-y-3 p-5">
            <p role="alert" className="text-sm">
              {t("connect.loadFailed")}
            </p>
            <Button
              type="button"
              variant="outline"
              onClick={() => void connections.refetch()}
            >
              {t("shell.retry")}
            </Button>
          </div>
        ) : connections.data.length > 0 ? (
          <section aria-label={t("connect.connectedTitle")} className="mt-8">
            <h2 className="text-sm font-semibold uppercase tracking-wide text-muted-foreground">
              {t("connect.connectedTitle")}
            </h2>
            <ul className="mt-3 space-y-3">
              {connections.data.map((connection) => {
                const isUsable = usable?.connection.id === connection.id;
                return (
                  <li key={connection.id} className="glass app-panel p-5">
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0">
                        <p className="flex items-center gap-2 font-semibold">
                          <PlugZap aria-hidden="true" className="size-4 shrink-0" />
                          <span className="truncate">
                            {connection.label || connection.kind}
                          </span>
                          {connection.credential_last4 ? (
                            <span className="text-sm font-normal text-muted-foreground">
                              ····{connection.credential_last4}
                            </span>
                          ) : null}
                        </p>
                        <p className="mt-1 text-sm text-muted-foreground">
                          {isUsable
                            ? t("connect.defaultModel", {
                                model: usable.model,
                              })
                            : connection.default_model
                              ? t("connect.defaultModel", {
                                  model: connection.default_model,
                                })
                              : t("connect.noDefaultModel")}
                        </p>
                      </div>
                      <span
                        className={cn(
                          "inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-semibold",
                          connection.status === "active"
                            ? "bg-primary text-primary-foreground"
                            : "bg-secondary text-secondary-foreground",
                        )}
                      >
                        {connection.status === "active" ? (
                          <CheckCircle2 aria-hidden="true" className="size-3.5" />
                        ) : (
                          <AlertCircle aria-hidden="true" className="size-3.5" />
                        )}
                        {connection.status === "active"
                          ? t("connect.statusActive")
                          : connection.status === "needs_reconnect"
                            ? t("connect.statusNeedsReconnect")
                            : t("connect.statusDisabled")}
                      </span>
                    </div>
                    <div className="mt-4 flex flex-wrap gap-1">
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={testExistingMutation.isPending}
                        aria-busy={testExistingMutation.isPending}
                        onClick={() => testExistingMutation.mutate(connection)}
                      >
                        {testExistingMutation.isPending ? (
                          <Loader2 aria-hidden="true" className="animate-spin" />
                        ) : null}
                        {connection.default_model || isUsable
                          ? t("connect.testAgain")
                          : t("connect.pickForConnection")}
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        disabled={disconnectMutation.isPending}
                        onClick={() => disconnectMutation.mutate(connection.id)}
                      >
                        <Trash2 aria-hidden="true" />
                        {disconnectMutation.isPending
                          ? t("connect.disconnecting")
                          : t("connect.disconnect")}
                      </Button>
                    </div>
                  </li>
                );
              })}
            </ul>
          </section>
        ) : (
          <div className="glass app-panel mt-8 p-5">
            <h2 className="font-semibold">{t("connect.noConnectionTitle")}</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("connect.noConnectionBody")}
            </p>
          </div>
        )}

        {picker ? (
          <section
            aria-label={t("connect.pickModel")}
            className="glass-strong app-panel mt-6 p-5"
          >
            <h2 className="text-lg font-semibold">{t("connect.pickModel")}</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              {t("connect.pickModelBody")}
            </p>
            <div className="relative mt-4">
              <Search
                aria-hidden="true"
                className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
              />
              <Input
                type="search"
                value={modelSearch}
                onChange={(e) => setModelSearch(e.target.value)}
                placeholder={t("connect.searchModels")}
                aria-label={t("connect.searchModels")}
                className="pl-9"
              />
            </div>
            {visibleModels.length === 0 ? (
              <p className="mt-4 text-sm text-muted-foreground">
                {t("connect.noModels")}
              </p>
            ) : (
              <ul className="mt-3 max-h-96 space-y-1 overflow-y-auto pr-1">
                {visibleModels.map((model) => (
                  <li key={model.id}>
                    <button
                      type="button"
                      disabled={pickMutation.isPending}
                      aria-label={t("connect.useModel", { model: model.name })}
                      onClick={() => pickMutation.mutate(model)}
                      className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 py-2 text-left transition-colors hover:bg-muted disabled:opacity-60"
                    >
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm font-medium">
                          {model.name}
                        </span>
                        <span className="block truncate text-xs text-muted-foreground">
                          {model.id}
                          {model.context_length > 0
                            ? ` · ${t("connect.context", {
                                count: Math.round(model.context_length / 1000),
                              })}`
                            : ""}
                        </span>
                      </span>
                      {model.free ? (
                        <span className="shrink-0 rounded-full bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground">
                          {t("connect.free")}
                        </span>
                      ) : null}
                      {pickMutation.isPending ? (
                        <Loader2
                          aria-hidden="true"
                          className="size-4 shrink-0 animate-spin"
                        />
                      ) : null}
                    </button>
                  </li>
                ))}
              </ul>
            )}
            {pickMutation.isPending ? (
              <p aria-busy="true" className="mt-3 text-sm text-muted-foreground">
                {t("connect.savingModel")}
              </p>
            ) : null}
          </section>
        ) : (
          <form
            onSubmit={onConnect}
            className="glass-strong app-panel mt-6 space-y-4 p-5"
          >
            <div className="space-y-2">
              <Label htmlFor={`${ids}-key`}>{t("connect.keyLabel")}</Label>
              <div className="relative">
                <KeyRound
                  aria-hidden="true"
                  className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
                />
                <Input
                  id={`${ids}-key`}
                  type={showKey ? "text" : "password"}
                  autoComplete="off"
                  spellCheck={false}
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  placeholder={t("connect.keyPlaceholder")}
                  className="pl-9 pr-12"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="absolute right-0.5 top-1/2 -translate-y-1/2"
                  onClick={() => setShowKey((v) => !v)}
                  aria-label={showKey ? t("connect.hideKey") : t("connect.showKey")}
                  aria-pressed={showKey}
                >
                  {showKey ? (
                    <EyeOff aria-hidden="true" />
                  ) : (
                    <Eye aria-hidden="true" />
                  )}
                </Button>
              </div>
              <p className="text-sm text-muted-foreground">
                {t("connect.keyHint")}
              </p>
            </div>
            <Button
              type="submit"
              disabled={connectMutation.isPending}
              aria-busy={connectMutation.isPending}
            >
              {connectMutation.isPending ? (
                <Loader2 aria-hidden="true" className="animate-spin" />
              ) : (
                <PlugZap aria-hidden="true" />
              )}
              {connectMutation.isPending
                ? t("connect.testing")
                : t("connect.testAndConnect")}
            </Button>
          </form>
        )}
      </main>
    </AppShell>
  );
}
