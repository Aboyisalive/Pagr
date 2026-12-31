// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertCircle,
  CheckCircle2,
  Cloud,
  Cpu,
  Eye,
  EyeOff,
  Gauge,
  KeyRound,
  Loader2,
  LogIn,
  PlugZap,
  Search,
  Trash2,
  WifiOff,
} from "lucide-react";
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type InputHTMLAttributes,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import { createPortal } from "react-dom";
import {
  Link,
  useLocation,
  useNavigate,
  useSearchParams,
} from "react-router-dom";

import { AppShell } from "@/components/app/AppShell";
import { FloatingHeader } from "@/components/app/FloatingHeader";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { AccountSettings } from "@/features/account/AccountSettings";
import { OnDevicePanel } from "@/features/ondevice/OnDevicePanel";
import { fetchMe, meQueryKey, updateMe } from "@/lib/api/auth";
import { ApiProblemError, type User } from "@/lib/api/client";
import { appConfigQueryKey, fetchAppConfig } from "@/lib/api/config";
import {
  chatGptSignInUrl,
  connectionsQueryKey,
  createKeyConnection,
  deleteConnection,
  fetchUsageToday,
  listConnections,
  openRouterSignInUrl,
  providerPreset,
  providerPresets,
  testConnection,
  usageQueryKey,
  usableConnection,
  type ConnectionAdapter,
  type KeyConnectionKind,
  type ProviderConnection,
  type ProviderModel,
  type ProviderPresetId,
  updateConnectionDefaultModel,
} from "@/lib/api/connections";
import { useModalDialog } from "@/lib/useModalDialog";
import { useOnline } from "@/lib/useOnline";
import { cn } from "@/lib/utils";
import { useUiStore } from "@/store/ui";

/**
 * Connect flow (Phase 11 provider selector). One decision at a time:
 * 1) on this device vs bring your own AI, 2) for BYO, sign in
 * (limited providers) vs an API key, 3) for a key, provider dropdown
 * -> paste key -> model dropdown (manual id as fallback). Consent,
 * masked connections, set-default and the usage meter are unchanged.
 */

interface KeyInput {
  kind: KeyConnectionKind;
  provider: ProviderPresetId;
  providerLabel: string;
  apiKey: string;
  adapter?: ConnectionAdapter;
  baseUrl?: string;
  label?: string;
}

interface PickerState {
  connectionId: string;
  models: ProviderModel[];
  // True when this is the user's first connection: after picking a
  // model they go straight to their notebooks. Reconnecting or
  // adding another connection from settings stays on this page.
  firstConnection?: boolean;
}

type PathChoice = "on-device" | "byo";
type ByoChoice = "sign-in" | "api-key";

function Badge({ children }: { children: string }) {
  return (
    <span className="inline-flex h-6 shrink-0 items-center self-center whitespace-nowrap rounded-full bg-secondary px-2.5 text-xs font-semibold leading-none text-secondary-foreground">
      {children}
    </span>
  );
}

function ChoiceCard({
  selected,
  onSelect,
  icon,
  title,
  body,
}: {
  selected: boolean;
  onSelect: () => void;
  icon: ReactNode;
  title: string;
  body: string;
}) {
  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={onSelect}
      className={cn(
        "app-panel min-h-11 p-5 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
        selected ? "glass-strong ring-2 ring-primary" : "glass hover:bg-muted",
      )}
    >
      <span className="flex items-center gap-2 font-semibold">
        {icon}
        {title}
        {selected ? (
          <CheckCircle2
            aria-hidden="true"
            className="ml-auto size-5 shrink-0"
          />
        ) : null}
      </span>
      <span className="mt-1 block text-sm leading-relaxed text-muted-foreground">
        {body}
      </span>
    </button>
  );
}

function UsageMeter() {
  const { t } = useTranslation();
  const usage = useQuery({ queryKey: usageQueryKey, queryFn: fetchUsageToday });
  if (usage.isPending) return null;
  if (usage.isError) {
    return (
      <p role="alert" className="mt-6 text-sm text-muted-foreground">
        {t("connect2.usageLoadFailed")}
      </p>
    );
  }
  const { calls, ok_calls: okCalls, error_calls: errorCalls } = usage.data;
  const okPct = calls > 0 ? Math.round((okCalls / calls) * 100) : 100;
  return (
    <section
      aria-label={t("connect2.usageTitle")}
      className="glass app-panel mt-6 p-5"
    >
      <h2 className="flex items-center gap-2 text-sm font-semibold uppercase tracking-wide text-muted-foreground">
        <Gauge aria-hidden="true" className="size-4" />
        {t("connect2.usageTitle")}
      </h2>
      <p className="mt-2 text-2xl font-bold tracking-tight">
        {t("connect2.usageCalls", { count: calls })}
      </p>
      <div
        role="meter"
        aria-label={t("connect2.usageTitle")}
        aria-valuemin={0}
        aria-valuemax={Math.max(calls, 1)}
        aria-valuenow={okCalls}
        className="mt-3 h-2 overflow-hidden rounded-full bg-secondary"
      >
        <div
          className="h-full rounded-full bg-primary transition-[width]"
          style={{ width: `${okPct}%` }}
        />
      </div>
      <p className="mt-2 text-sm text-muted-foreground">
        {t("connect2.usageTokens", {
          tokensIn: usage.data.tokens_in.toLocaleString(),
          tokensOut: usage.data.tokens_out.toLocaleString(),
        })}
        {errorCalls > 0
          ? ` · ${t("connect2.usageErrors", { count: errorCalls })}`
          : ""}
      </p>
      <p className="mt-1 text-sm text-muted-foreground">
        {t("connect2.usageBody")} {t("connect2.usageFreeNote")}
      </p>
    </section>
  );
}

function AutoSummarizeSetting() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const me = useQuery({ queryKey: meQueryKey, queryFn: fetchMe });
  const [failed, setFailed] = useState(false);
  const toggle = useMutation({
    mutationFn: (next: boolean) => updateMe({ auto_summarize: next }),
    onSuccess: async () => {
      setFailed(false);
      await queryClient.invalidateQueries({ queryKey: meQueryKey });
    },
    onError: () => setFailed(true),
  });
  if (!me.data) return null;
  const on = Boolean(me.data.auto_summarize);
  return (
    <section
      aria-label={t("connect2.autoSummarizeTitle")}
      className="glass app-panel mt-6 p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 max-w-xl">
          <h2 className="font-semibold">{t("connect2.autoSummarizeTitle")}</h2>
          <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
            {t("connect2.autoSummarizeBody")}
          </p>
          {failed ? (
            <p role="alert" className="mt-2 text-sm text-destructive-text">
              {t("connect2.autoSummarizeFailed")}
            </p>
          ) : null}
        </div>
        <Button
          type="button"
          variant={on ? "default" : "outline"}
          aria-pressed={on}
          disabled={toggle.isPending}
          onClick={() => toggle.mutate(!on)}
        >
          {on ? t("connect2.autoSummarizeOn") : t("connect2.autoSummarizeOff")}
        </Button>
      </div>
    </section>
  );
}

function normalizeLocalBaseUrl(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, "");
  return trimmed.endsWith("/v1") ? trimmed : `${trimmed}/v1`;
}

/**
 * Props for provider API-key fields. Browsers deliberately ignore
 * autoComplete="off" on password inputs and offer the saved Pagr
 * account password instead — alarming, and one tap from sending the
 * account password to a provider. "new-password" tells the browser
 * this is not the current credential, the data-* attributes tell
 * password managers to leave the field alone, and read-only until
 * first focus stops anything being filled in on page load.
 */
function useApiKeyFieldProps(): InputHTMLAttributes<HTMLInputElement> {
  const [editable, setEditable] = useState(false);
  return {
    name: "pagr-provider-api-key",
    autoComplete: "new-password",
    autoCapitalize: "none",
    autoCorrect: "off",
    spellCheck: false,
    readOnly: !editable,
    onFocus: () => setEditable(true),
    // Password-manager opt-outs (1Password, LastPass, Bitwarden,
    // Dashlane). React passes data-* attributes through Input.
    ...({
      "data-1p-ignore": "true",
      "data-lpignore": "true",
      "data-bwignore": "true",
      "data-form-type": "other",
    } as InputHTMLAttributes<HTMLInputElement>),
  };
}

function LocalEndpointForm() {
  const { t } = useTranslation();
  const ids = useId();
  const localEndpoint = useUiStore((s) => s.localEndpoint);
  const setLocalEndpoint = useUiStore((s) => s.setLocalEndpoint);
  const setModelPath = useUiStore((s) => s.setModelPath);
  const [baseUrl, setBaseUrl] = useState(localEndpoint?.baseUrl ?? "");
  const [model, setModel] = useState(localEndpoint?.model ?? "");
  const [apiKey, setApiKey] = useState(localEndpoint?.apiKey ?? "");
  const apiKeyField = useApiKeyFieldProps();
  const [state, setState] = useState<"idle" | "testing" | "saved" | "failed">(
    "idle",
  );

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const url = normalizeLocalBaseUrl(baseUrl);
    const modelId = model.trim();
    if (!baseUrl.trim() || !modelId) {
      setState("failed");
      return;
    }
    setState("testing");
    try {
      const response = await fetch(`${url}/models`, {
        headers: apiKey.trim()
          ? { authorization: `Bearer ${apiKey.trim()}` }
          : undefined,
      });
      if (!response.ok) throw new Error(String(response.status));
      setLocalEndpoint({
        baseUrl: url,
        model: modelId,
        apiKey: apiKey.trim() || undefined,
      });
      setModelPath("local-endpoint");
      setState("saved");
    } catch {
      setState("failed");
    }
  }

  return (
    <form
      onSubmit={(e) => void submit(e)}
      autoComplete="off"
      className="space-y-4"
    >
      <div>
        <h3 className="font-semibold">{t("connect2.localTitle")}</h3>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("connect2.localBody")}
        </p>
        {localEndpoint ? (
          <p className="mt-1 text-sm font-medium">
            {t("connect2.localCurrent", {
              model: localEndpoint.model,
              url: localEndpoint.baseUrl,
            })}
          </p>
        ) : null}
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor={`${ids}-url`}>{t("connect2.localUrlLabel")}</Label>
          <Input
            id={`${ids}-url`}
            type="url"
            inputMode="url"
            value={baseUrl}
            onChange={(e) => setBaseUrl(e.target.value)}
            placeholder={t("connect2.localUrlPlaceholder")}
            spellCheck={false}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${ids}-model`}>
            {t("connect2.localModelLabel")}
          </Label>
          <Input
            id={`${ids}-model`}
            value={model}
            onChange={(e) => setModel(e.target.value)}
            placeholder={t("connect2.localModelPlaceholder")}
            spellCheck={false}
          />
        </div>
        <div className="space-y-2 sm:col-span-2">
          <Label htmlFor={`${ids}-key`}>{t("connect2.localKeyLabel")}</Label>
          <Input
            id={`${ids}-key`}
            type="password"
            {...apiKeyField}
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
          />
        </div>
      </div>
      {state === "saved" && localEndpoint ? (
        <p role="status" className="text-sm font-medium">
          {t("connect2.localSaved", {
            model: localEndpoint.model,
            url: localEndpoint.baseUrl,
          })}
        </p>
      ) : null}
      {state === "failed" ? (
        <p role="alert" className="text-sm text-destructive-text">
          {t("connect2.localFailed")}
        </p>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          disabled={state === "testing"}
          aria-busy={state === "testing"}
        >
          {state === "testing" ? (
            <Loader2 aria-hidden="true" className="animate-spin" />
          ) : (
            <PlugZap aria-hidden="true" />
          )}
          {state === "testing"
            ? t("connect2.localTesting")
            : t("connect2.localTest")}
        </Button>
        {localEndpoint ? (
          <Button
            type="button"
            variant="ghost"
            onClick={() => {
              setLocalEndpoint(undefined);
              setState("idle");
            }}
          >
            <Trash2 aria-hidden="true" />
            {t("connect2.localRemove")}
          </Button>
        ) : null}
      </div>
    </form>
  );
}

const providerHintKeys: Record<ProviderPresetId, string> = {
  nvidia: "connect2.providerHintNvidia",
  google: "connect2.providerHintGoogle",
  meta: "connect2.providerHintMeta",
  openai: "connect2.providerHintOpenai",
  openrouter: "connect2.providerHintOpenrouter",
  anthropic: "connect2.providerHintAnthropic",
  deepseek: "connect2.providerHintDeepseek",
  custom: "connect2.providerHintCustom",
};

function ApiKeyForm({
  provider,
  onProviderChange,
  pending,
  onSubmit,
}: {
  provider: ProviderPresetId;
  onProviderChange: (provider: ProviderPresetId) => void;
  pending: boolean;
  onSubmit: (input: KeyInput) => void;
}) {
  const { t } = useTranslation();
  const ids = useId();
  const [apiKey, setApiKey] = useState("");
  const apiKeyField = useApiKeyFieldProps();
  const [showKey, setShowKey] = useState(false);
  const [adapter, setAdapter] = useState<ConnectionAdapter>("openai_chat");
  const [baseUrl, setBaseUrl] = useState("");
  const [label, setLabel] = useState("");
  const [error, setError] = useState<string | undefined>();
  const preset = providerPreset(provider);
  const custom = provider === "custom";

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const key = apiKey.trim();
    if (!key) {
      setError(t("connect.keyRequired"));
      return;
    }
    setError(undefined);
    onSubmit({
      kind: preset.kind,
      provider,
      providerLabel: custom
        ? label.trim() || t("connect2.providerCustomOption")
        : preset.label,
      apiKey: key,
      ...(custom
        ? {
            adapter,
            baseUrl: baseUrl.trim() || undefined,
            label: label.trim() || undefined,
          }
        : {}),
    });
  }

  const selectClass =
    "min-h-11 w-full rounded-xl border border-input bg-transparent px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

  return (
    <form onSubmit={submit} autoComplete="off" className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor={`${ids}-provider`}>
            {t("connect2.providerDropdownLabel")}
          </Label>
          <select
            id={`${ids}-provider`}
            value={provider}
            onChange={(e) =>
              onProviderChange(e.target.value as ProviderPresetId)
            }
            className={selectClass}
          >
            {providerPresets.map((option) => (
              <option key={option.id} value={option.id}>
                {option.id === "custom"
                  ? t("connect2.providerCustomOption")
                  : option.label}
              </option>
            ))}
          </select>
        </div>
        <div className="space-y-2">
          <Label htmlFor={`${ids}-key`}>
            {custom
              ? t("connect2.personalKeyLabel")
              : t("connect2.keyLabelFor", { provider: preset.label })}
          </Label>
          <div className="relative">
            <KeyRound
              aria-hidden="true"
              className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              id={`${ids}-key`}
              type={showKey ? "text" : "password"}
              {...apiKeyField}
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder={
                custom
                  ? t("connect.keyPlaceholder")
                  : t("connect2.keyPlaceholderFor", {
                      provider: preset.label,
                    })
              }
              className="pl-9 pr-12"
              aria-invalid={error ? true : undefined}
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
        </div>
      </div>
      <p className="text-sm text-muted-foreground">
        {t(providerHintKeys[provider])} {t("connect.keyHint")}
      </p>
      {provider === "meta" ? (
        <ol className="space-y-1 text-sm text-muted-foreground">
          <li>{t("connect2.metaGuide1")}</li>
          <li>{t("connect2.metaGuide2")}</li>
          <li>{t("connect2.metaGuide3")}</li>
        </ol>
      ) : null}
      {custom ? (
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor={`${ids}-adapter`}>
              {t("connect2.providerLabel")}
            </Label>
            <select
              id={`${ids}-adapter`}
              value={adapter}
              onChange={(e) => setAdapter(e.target.value as ConnectionAdapter)}
              className={selectClass}
            >
              <option value="openai_chat">
                {t("connect2.providerOpenAiChat")}
              </option>
              <option value="openai_responses">
                {t("connect2.providerOpenAiResponses")}
              </option>
              <option value="anthropic">
                {t("connect2.providerAnthropic")}
              </option>
            </select>
          </div>
          <div className="space-y-2">
            <Label htmlFor={`${ids}-label`}>{t("connect2.labelLabel")}</Label>
            <Input
              id={`${ids}-label`}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder={t("connect2.labelPlaceholder")}
              maxLength={100}
            />
          </div>
          <div className="space-y-2 sm:col-span-2">
            <Label htmlFor={`${ids}-base`}>{t("connect2.baseUrlLabel")}</Label>
            <Input
              id={`${ids}-base`}
              type="url"
              inputMode="url"
              value={baseUrl}
              onChange={(e) => setBaseUrl(e.target.value)}
              placeholder={t("connect2.baseUrlPlaceholder")}
              spellCheck={false}
            />
          </div>
        </div>
      ) : null}
      {error ? (
        <p role="alert" className="text-sm text-destructive-text">
          {error}
        </p>
      ) : null}
      <Button type="submit" disabled={pending} aria-busy={pending}>
        {pending ? (
          <Loader2 aria-hidden="true" className="animate-spin" />
        ) : (
          <PlugZap aria-hidden="true" />
        )}
        {pending ? t("connect.testing") : t("connect.testAndConnect")}
      </Button>
    </form>
  );
}

export function ConnectPage({ user }: { user: User }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const online = useOnline();
  const selectedConnectionId = useUiStore((s) => s.selectedConnectionId);
  const selectedModel = useUiStore((s) => s.selectedModel);
  const setSelectedModel = useUiStore((s) => s.setSelectedModel);
  const clearSelectedModel = useUiStore((s) => s.clearSelectedModel);
  const modelPath = useUiStore((s) => s.modelPath);
  const setModelPath = useUiStore((s) => s.setModelPath);
  const onDeviceDownloaded = useUiStore((s) => s.onDeviceDownloaded);
  const localEndpoint = useUiStore((s) => s.localEndpoint);

  const connections = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const config = useQuery({
    queryKey: appConfigQueryKey,
    queryFn: fetchAppConfig,
  });
  const usable = usableConnection(connections.data, {
    connectionId: selectedConnectionId,
    model: selectedModel,
  });

  const [error, setError] = useState<string | undefined>();
  const [picker, setPicker] = useState<PickerState | undefined>();
  const [modelSearch, setModelSearch] = useState("");
  const [pickedModel, setPickedModel] = useState("");
  const [manualModel, setManualModel] = useState("");
  const [savedModel, setSavedModel] = useState<string | undefined>();
  const [pathChoice, setPathChoice] = useState<PathChoice>(
    modelPath === "on-device" ? "on-device" : "byo",
  );
  const [byoChoice, setByoChoice] = useState<ByoChoice>("api-key");
  const [provider, setProvider] = useState<ProviderPresetId>("nvidia");
  const consentKinds = useUiStore((s) => s.consentKinds);
  const acceptConsent = useUiStore((s) => s.acceptConsent);
  const [pendingConsent, setPendingConsent] = useState<
    { kind: string; provider: string; action: () => void } | undefined
  >();
  const requireConsent = (
    kind: string,
    provider: string,
    action: () => void,
  ) => {
    if (consentKinds.includes(kind)) action();
    else setPendingConsent({ kind, provider, action });
  };
  const submitKey = (input: KeyInput) =>
    requireConsent(`provider:${input.provider}`, input.providerLabel, () =>
      connectMutation.mutate(input),
    );

  // Consent modal: trap Tab, Escape cancels, background scroll locks,
  // and cancelling returns focus to the button that asked. Continuing
  // suppresses that return — the action either leaves for the
  // provider's sign-in or starts connecting, and neither should have
  // focus pulled back to the trigger.
  const consentContinueRef = useRef<HTMLButtonElement>(null);
  const {
    dialogRef: consentDialogRef,
    suppressReturnFocus: suppressConsentReturnFocus,
  } = useModalDialog({
    open: Boolean(pendingConsent),
    onEscape: () => setPendingConsent(undefined),
    initialFocusRef: consentContinueRef,
  });

  const connectedParam = searchParams.get("connected");
  const connectionErrorParam = searchParams.get("connection_error");

  useEffect(() => {
    const target = location.hash.replace("#", "");
    if (target === "on-device") setPathChoice("on-device");
    if (target === "sign-in") {
      setPathChoice("byo");
      setByoChoice("sign-in");
    }
    if (["byo", "api-key", "meta", "advanced"].includes(target)) {
      setPathChoice("byo");
      setByoChoice("api-key");
      if (target === "meta") setProvider("meta");
      if (target === "advanced") setProvider("custom");
    }
  }, [location.hash]);

  // OAuth return (?connected=…): a first connection goes straight
  // to notebooks; reconnecting from settings (a connection already
  // existed, so there are now several, or this one still needs a
  // model picked) stays here with the banner.
  // Remembered across the OAuth round-trip: reconnecting the same
  // provider can keep the connection count at one, so the count
  // alone cannot tell a first connect from a settings reconnect.
  const markOAuthStart = () => {
    try {
      sessionStorage.setItem(
        "pagr-oauth-had-connection",
        (connections.data?.length ?? 0) > 0 ? "1" : "0",
      );
    } catch {
      // Storage unavailable: the count check below still applies.
    }
  };
  useEffect(() => {
    if (!connectedParam || !connections.data || !usable) return;
    let hadConnection: string | null = null;
    try {
      hadConnection = sessionStorage.getItem("pagr-oauth-had-connection");
      sessionStorage.removeItem("pagr-oauth-had-connection");
    } catch {
      hadConnection = null;
    }
    if (hadConnection === "1") return;
    if (connections.data.length === 1) {
      navigate("/app", { replace: true });
    }
  }, [connectedParam, connections.data, usable, navigate]);

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: connectionsQueryKey });

  const connectMutation = useMutation({
    mutationFn: async (input: KeyInput): Promise<PickerState> => {
      const connection = await createKeyConnection(input);
      try {
        const result = await testConnection(connection.id);
        if (!result.ok) throw new Error("test failed");
        return {
          connectionId: connection.id,
          models: result.models,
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
      setModelSearch("");
      setManualModel("");
      setPickedModel(state.models[0]?.id ?? "");
      setPicker({
        ...state,
        firstConnection: (connections.data?.length ?? 0) === 0,
      });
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
      // Phase 7: PATCH default_model directly (no recreate hack).
      await updateConnectionDefaultModel(picker.connectionId, model.id);
      return { connectionId: picker.connectionId, model: model.id };
    },
    onSuccess: async ({ connectionId, model }) => {
      const firstConnection = picker?.firstConnection;
      setSelectedModel(connectionId, model);
      setModelPath("connection");
      setPicker(undefined);
      await invalidate();
      // First connect: straight to notebooks. Reconnecting or
      // adding a connection from settings: stay, with the banner.
      if (firstConnection) navigate("/app");
      else setSavedModel(model);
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
      setModelSearch("");
      setManualModel("");
      setPickedModel(state.models[0]?.id ?? "");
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
      .sort((a, b) => Number(b.free) - Number(a.free));
  }, [picker, modelSearch]);

  const chatgptComingSoon = config.data?.chatgpt_sign_in !== "preview";
  const chatgptNeedsReconnect = connections.data?.find(
    (c) => c.kind === "chatgpt_plan" && c.status === "needs_reconnect",
  );

  const kindLabel = (connection: ProviderConnection): string => {
    switch (connection.kind) {
      case "openrouter":
        return t("connect2.kindOpenrouter");
      case "meta":
        return t("connect2.kindMeta");
      case "chatgpt_plan":
        return t("connect2.kindChatgpt");
      case "local_endpoint":
        return t("connect2.kindLocal");
      default:
        return t("connect2.kindApiKey");
    }
  };

  return (
    <AppShell wide hideHeader>
      <FloatingHeader user={user} />
      <main className="rise-in mx-auto w-full max-w-3xl flex-1 pt-5 sm:pt-8">
        <h1 className="text-3xl font-bold tracking-tight sm:text-4xl">
          {t("connect.title")}{" "}
          <span className="serif-accent">{t("connect.titleAccent")}</span>
        </h1>
        <p className="mt-2 max-w-xl text-sm text-muted-foreground">
          {t("connect.subtitle")}
        </p>

        {!online ? (
          <p
            role="status"
            className="glass app-panel mt-6 flex items-start gap-2.5 px-4 py-3 text-sm"
          >
            <WifiOff aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            {t("connect2.offlineNote")}
          </p>
        ) : null}

        {connectedParam ? (
          <p
            role="status"
            className="glass app-panel mt-6 flex items-start gap-2.5 px-4 py-3 text-sm font-medium"
          >
            <CheckCircle2
              aria-hidden="true"
              className="mt-0.5 size-4 shrink-0"
            />
            {t("connect2.connectedBanner")}
          </p>
        ) : null}
        {connectionErrorParam ? (
          <p
            role="alert"
            className="mt-6 flex items-start gap-2.5 rounded-2xl bg-destructive px-4 py-3 text-sm font-medium text-destructive-foreground"
          >
            <AlertCircle
              aria-hidden="true"
              className="mt-0.5 size-4 shrink-0"
            />
            {connectionErrorParam === "disabled"
              ? t("connect2.connectionErrorDisabled")
              : t("connect2.connectionError")}
          </p>
        ) : null}

        {error ? (
          <p
            role="alert"
            className="mt-6 flex items-start gap-2.5 rounded-2xl bg-destructive px-4 py-3 text-sm font-medium text-destructive-foreground"
          >
            <AlertCircle
              aria-hidden="true"
              className="mt-0.5 size-4 shrink-0"
            />
            {error}
          </p>
        ) : null}

        {savedModel ? (
          <div className="glass app-panel mt-6 space-y-3 p-5" role="status">
            <p className="flex items-start gap-2.5 text-sm font-medium">
              <CheckCircle2
                aria-hidden="true"
                className="mt-0.5 size-4 shrink-0"
              />
              {t("connect.modelSaved", { model: savedModel })}
            </p>
            <Button asChild>
              <Link to="/app">{t("connect.goToNotebooks")}</Link>
            </Button>
          </div>
        ) : null}

        {pendingConsent
          ? createPortal(
              // Modal, not an inline card: the sign-in buttons sit far
              // down the page, so an inline consent card rendered at
              // the top was off-screen and clicking OpenRouter looked
              // like it did nothing (alpha report 2026-12-30). Portal
              // escapes backdrop-filter ancestors that trap fixed
              // overlays, same as AddSourceModal.
              <div
                className="app-scope fixed inset-0 z-50 flex items-end justify-center bg-black/60 p-3 sm:items-center"
                onPointerDown={(e) => {
                  if (e.target === e.currentTarget)
                    setPendingConsent(undefined);
                }}
              >
                <section
                  ref={consentDialogRef}
                  role="dialog"
                  aria-modal="true"
                  tabIndex={-1}
                  aria-label={t("connect2.consentTitle", {
                    provider: pendingConsent.provider,
                  })}
                  className="app-panel w-full max-w-lg space-y-3 border border-[var(--glass-border)] bg-card p-5 text-card-foreground shadow-2xl sm:p-6"
                >
                  <h2 className="text-lg font-semibold">
                    {t("connect2.consentTitle", {
                      provider: pendingConsent.provider,
                    })}
                  </h2>
                  <p className="text-sm leading-relaxed text-muted-foreground">
                    {t("connect2.consentBody", {
                      provider: pendingConsent.provider,
                    })}
                  </p>
                  <div className="flex flex-wrap gap-2">
                    <Button
                      ref={consentContinueRef}
                      type="button"
                      onClick={() => {
                        acceptConsent(pendingConsent.kind);
                        const action = pendingConsent.action;
                        suppressConsentReturnFocus();
                        setPendingConsent(undefined);
                        action();
                      }}
                    >
                      {t("connect2.consentContinue")}
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      onClick={() => setPendingConsent(undefined)}
                    >
                      {t("connect2.consentCancel")}
                    </Button>
                  </div>
                </section>
              </div>,
              document.body,
            )
          : null}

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
                const inUse =
                  isUsable &&
                  modelPath !== "on-device" &&
                  modelPath !== "local-endpoint";
                return (
                  <li key={connection.id} className="glass app-panel p-5">
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0 flex-1">
                        <p className="flex flex-wrap items-center gap-2 font-semibold">
                          <PlugZap
                            aria-hidden="true"
                            className="size-4 shrink-0"
                          />
                          <span className="min-w-0 truncate">
                            {connection.label || kindLabel(connection)}
                          </span>
                          <Badge>{kindLabel(connection)}</Badge>
                          {connection.credential_last4 ? (
                            <span className="text-sm font-normal text-muted-foreground">
                              ····{connection.credential_last4}
                            </span>
                          ) : null}
                        </p>
                        <p className="mt-1 text-sm text-muted-foreground [overflow-wrap:anywhere]">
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
                          "inline-flex h-6 shrink-0 items-center gap-1.5 self-start whitespace-nowrap rounded-full px-2.5 text-xs font-semibold leading-none",
                          connection.status === "active"
                            ? "bg-primary text-primary-foreground"
                            : "bg-secondary text-secondary-foreground",
                        )}
                      >
                        {connection.status === "active" ? (
                          <CheckCircle2
                            aria-hidden="true"
                            className="size-3.5"
                          />
                        ) : (
                          <AlertCircle
                            aria-hidden="true"
                            className="size-3.5"
                          />
                        )}
                        {connection.status === "active"
                          ? t("connect.statusActive")
                          : connection.status === "needs_reconnect"
                            ? t("connect.statusNeedsReconnect")
                            : t("connect.statusDisabled")}
                      </span>
                    </div>
                    <div className="mt-4 flex flex-wrap items-center gap-2">
                      {isUsable && !inUse ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() => setModelPath("connection")}
                        >
                          {t("connect2.useThisPath")}
                        </Button>
                      ) : null}
                      {inUse ? <Badge>{t("connect2.inUse")}</Badge> : null}
                      {selectedConnectionId === connection.id ? (
                        <Badge>{t("connect2.defaultBadge")}</Badge>
                      ) : connection.status === "active" &&
                        connection.default_model ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() => {
                            setSelectedModel(
                              connection.id,
                              connection.default_model as string,
                            );
                            setModelPath("connection");
                          }}
                        >
                          {t("connect2.setDefault")}
                        </Button>
                      ) : null}
                      {connection.kind !== "chatgpt_plan" ? (
                        <Button asChild variant="ghost" size="sm">
                          <a
                            href={
                              connection.kind === "meta"
                                ? "#meta"
                                : connection.kind === "api_key"
                                  ? "#advanced"
                                  : "#sign-in"
                            }
                            onClick={() => {
                              setPathChoice("byo");
                              if (connection.kind === "openrouter") {
                                setByoChoice("sign-in");
                              } else {
                                setByoChoice("api-key");
                                setProvider(
                                  connection.kind === "meta"
                                    ? "meta"
                                    : "custom",
                                );
                              }
                            }}
                          >
                            {t("connect2.reconnect")}
                          </a>
                        </Button>
                      ) : null}
                      {connection.kind === "chatgpt_plan" &&
                      connection.status === "needs_reconnect" &&
                      !chatgptComingSoon ? (
                        <Button asChild variant="outline" size="sm">
                          <a
                            href={chatGptSignInUrl(connection.id)}
                            onClick={markOAuthStart}
                          >
                            {t("connect2.chatgptReconnect")}
                          </a>
                        </Button>
                      ) : null}
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={testExistingMutation.isPending}
                        aria-busy={testExistingMutation.isPending}
                        onClick={() => testExistingMutation.mutate(connection)}
                      >
                        {testExistingMutation.isPending ? (
                          <Loader2
                            aria-hidden="true"
                            className="animate-spin"
                          />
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
        ) : onDeviceDownloaded || localEndpoint ? null : (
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
            {picker.models.length === 0 ? (
              <p className="mt-4 text-sm text-muted-foreground">
                {t("connect2.noModelsListed")}
              </p>
            ) : (
              <>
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
                  <div className="mt-4 flex flex-col gap-3 sm:flex-row sm:items-end">
                    <div className="min-w-0 flex-1 space-y-2">
                      <Label htmlFor="connect-model-dropdown">
                        {t("connect2.modelDropdownLabel")}
                      </Label>
                      <select
                        id="connect-model-dropdown"
                        value={
                          visibleModels.some((m) => m.id === pickedModel)
                            ? pickedModel
                            : (visibleModels[0]?.id ?? "")
                        }
                        onChange={(e) => setPickedModel(e.target.value)}
                        className="min-h-11 w-full rounded-xl border border-input bg-transparent px-3 text-sm text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        {visibleModels.map((model) => (
                          <option key={model.id} value={model.id}>
                            {model.name}
                            {model.free ? ` · ${t("connect.free")}` : ""}
                            {model.context_length > 0
                              ? ` · ${t("connect.context", {
                                  count: Math.round(
                                    model.context_length / 1000,
                                  ),
                                })}`
                              : ""}
                          </option>
                        ))}
                      </select>
                    </div>
                    <Button
                      type="button"
                      disabled={pickMutation.isPending}
                      aria-busy={pickMutation.isPending}
                      onClick={() => {
                        const model =
                          visibleModels.find((m) => m.id === pickedModel) ??
                          visibleModels[0];
                        if (model) pickMutation.mutate(model);
                      }}
                    >
                      {pickMutation.isPending ? (
                        <Loader2 aria-hidden="true" className="animate-spin" />
                      ) : null}
                      {t("connect2.useThisModel")}
                    </Button>
                  </div>
                )}
              </>
            )}
            <div className="mt-5 border-t border-[var(--glass-border)] pt-5">
              <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
                <div className="min-w-0 flex-1 space-y-2">
                  <Label htmlFor="connect-model-manual">
                    {t("connect2.manualModelLabel")}
                  </Label>
                  <Input
                    id="connect-model-manual"
                    value={manualModel}
                    onChange={(e) => setManualModel(e.target.value)}
                    placeholder={t("connect2.manualModelPlaceholder")}
                    spellCheck={false}
                    autoComplete="off"
                  />
                </div>
                <Button
                  type="button"
                  variant="outline"
                  disabled={pickMutation.isPending || !manualModel.trim()}
                  onClick={() =>
                    pickMutation.mutate({
                      id: manualModel.trim(),
                      name: manualModel.trim(),
                      free: false,
                      context_length: 0,
                    })
                  }
                >
                  {t("connect2.useTypedModel")}
                </Button>
              </div>
              <p className="mt-2 text-sm text-muted-foreground">
                {t("connect2.manualModelBody")}
              </p>
            </div>
            {pickMutation.isPending ? (
              <p
                aria-busy="true"
                className="mt-3 text-sm text-muted-foreground"
              >
                {t("connect.savingModel")}
              </p>
            ) : null}
          </section>
        ) : (
          <>
            <section aria-label={t("connect2.stepWhere")} className="mt-8">
              <h2 className="text-sm font-semibold uppercase tracking-wide text-muted-foreground">
                {t("connect2.stepWhere")}
              </h2>
              <div className="mt-3 grid gap-3 sm:grid-cols-2">
                <ChoiceCard
                  selected={pathChoice === "on-device"}
                  onSelect={() => setPathChoice("on-device")}
                  icon={<Cpu aria-hidden="true" className="size-5" />}
                  title={t("connect2.choiceOnDevice")}
                  body={t("connect2.choiceOnDeviceBody")}
                />
                <ChoiceCard
                  selected={pathChoice === "byo"}
                  onSelect={() => setPathChoice("byo")}
                  icon={<Cloud aria-hidden="true" className="size-5" />}
                  title={t("connect2.choiceByo")}
                  body={t("connect2.choiceByoBody")}
                />
              </div>
            </section>

            {pathChoice === "on-device" ? (
              <section
                id="on-device"
                aria-label={t("ondevice.title")}
                className="glass-strong app-panel mt-6 scroll-mt-24 p-5"
              >
                <h2 className="flex items-center gap-2 text-lg font-semibold">
                  <Cpu aria-hidden="true" className="size-5" />
                  {t("ondevice.title")}
                </h2>
                <p className="mt-1 text-sm leading-relaxed text-muted-foreground">
                  {t("ondevice.body")}
                </p>
                <OnDevicePanel />
              </section>
            ) : (
              <>
                <section aria-label={t("connect2.stepHow")} className="mt-8">
                  <h2 className="text-sm font-semibold uppercase tracking-wide text-muted-foreground">
                    {t("connect2.stepHow")}
                  </h2>
                  <div className="mt-3 grid gap-3 sm:grid-cols-2">
                    <ChoiceCard
                      selected={byoChoice === "sign-in"}
                      onSelect={() => setByoChoice("sign-in")}
                      icon={<LogIn aria-hidden="true" className="size-5" />}
                      title={t("connect2.choiceSignIn")}
                      body={t("connect2.choiceSignInBody")}
                    />
                    <ChoiceCard
                      selected={byoChoice === "api-key"}
                      onSelect={() => setByoChoice("api-key")}
                      icon={<KeyRound aria-hidden="true" className="size-5" />}
                      title={t("connect2.choiceApiKey")}
                      body={t("connect2.choiceApiKeyBody")}
                    />
                  </div>
                </section>

                {byoChoice === "sign-in" ? (
                  <section
                    id="sign-in"
                    aria-label={t("connect2.signInTitle")}
                    className="glass-strong app-panel mt-6 space-y-5 p-5"
                  >
                    <div>
                      <h2 className="text-lg font-semibold">
                        {t("connect2.signInTitle")}
                      </h2>
                      <p className="mt-1 text-sm text-muted-foreground">
                        {t("connect2.signInLimited")}
                      </p>
                    </div>
                    <div className="space-y-2">
                      <div className="flex flex-wrap items-center gap-2">
                        {chatgptComingSoon ? (
                          <Button type="button" disabled aria-disabled="true">
                            {t("connect2.chatgpt")}
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            disabled={!online}
                            onClick={() =>
                              requireConsent("chatgpt_plan", "ChatGPT", () => {
                                markOAuthStart();
                                window.location.assign(
                                  chatGptSignInUrl(chatgptNeedsReconnect?.id),
                                );
                              })
                            }
                          >
                            {chatgptNeedsReconnect
                              ? t("connect2.chatgptReconnect")
                              : t("connect2.chatgpt")}
                          </Button>
                        )}
                        <Badge>
                          {chatgptComingSoon
                            ? t("connect2.comingSoon")
                            : t("connect2.preview")}
                        </Badge>
                      </div>
                      <p className="text-sm text-muted-foreground">
                        {chatgptComingSoon
                          ? t("connect2.chatgptComingSoon")
                          : t("connect2.chatgptBody")}{" "}
                        <a
                          href="https://chatgpt.com/#settings"
                          target="_blank"
                          rel="noreferrer noopener"
                          className="font-semibold underline underline-offset-4"
                        >
                          {t("connect2.chatgptUsageSettings")}
                        </a>
                      </p>
                    </div>
                    <div className="space-y-2">
                      <Button
                        type="button"
                        variant="outline"
                        disabled={!online}
                        onClick={() =>
                          requireConsent("openrouter", "OpenRouter", () => {
                            markOAuthStart();
                            window.location.assign(openRouterSignInUrl());
                          })
                        }
                      >
                        {t("connect2.openrouterSignIn")}
                      </Button>
                      <p className="text-sm text-muted-foreground">
                        {t("connect2.openrouterBody")}
                      </p>
                    </div>
                  </section>
                ) : (
                  <section
                    id="api-key"
                    aria-label={t("connect2.apiKeyTitle")}
                    className="glass-strong app-panel mt-6 scroll-mt-24 p-5"
                  >
                    <h2 className="mb-4 flex flex-wrap items-center gap-2 text-lg font-semibold">
                      {t("connect2.apiKeyTitle")}
                      {provider === "meta" ? (
                        <Badge>{t("connect2.preview")}</Badge>
                      ) : null}
                    </h2>
                    <ApiKeyForm
                      provider={provider}
                      onProviderChange={setProvider}
                      pending={connectMutation.isPending}
                      onSubmit={submitKey}
                    />
                    <details className="mt-6 border-t border-[var(--glass-border)] pt-4">
                      <summary className="min-h-11 cursor-pointer py-2 text-sm font-semibold">
                        {t("connect2.ownEndpointTitle")}
                      </summary>
                      <div className="pt-3">
                        <LocalEndpointForm />
                      </div>
                    </details>
                  </section>
                )}
              </>
            )}
          </>
        )}
        <UsageMeter />
        <AutoSummarizeSetting />
        <AccountSettings />
      </main>
    </AppShell>
  );
}
