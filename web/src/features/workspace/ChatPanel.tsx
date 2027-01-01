// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertCircle,
  ArrowUp,
  Check,
  Copy,
  RefreshCw,
  Loader2,
  NotebookPen,
  Quote,
  Square,
  X,
} from "lucide-react";
import {
  Suspense,
  lazy,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router-dom";

import { Markdown } from "@/components/Markdown";
import { Button } from "@/components/ui/button";
import {
  chatsQueryKey,
  createChat,
  listChats,
  listMessages,
  messagesQueryKey,
  streamChatMessage,
  ChatStreamError,
  type AnswerBasis,
  type Citation,
  type Message,
  type WebCitation,
} from "@/lib/api/chat";
import { ApiProblemError } from "@/lib/api/client";
import type { ProviderConnection } from "@/lib/api/connections";
import { answerOnDevice } from "@/features/ondevice/generate";
import { useModelPaths } from "@/features/ondevice/useModelPath";
import { ModelPicker } from "@/features/workspace/ModelPicker";
import type { TextAnchor } from "@/lib/highlight/match";
import { useOnline } from "@/lib/useOnline";
import { useUiStore, type ModelPath } from "@/store/ui";
import { languageCode } from "@/lib/languages";
import { cn } from "@/lib/utils";

// Chat dictation (voice_capture flag) is lazy like the voice
// sheet: flag-off users download none of the recorder/Whisper code.
const ChatDictation = lazy(() =>
  import("@/features/voice/ChatDictation").then((m) => ({
    default: m.ChatDictation,
  })),
);

interface LocalMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  citations: Citation[];
  webCitations: WebCitation[];
  answerBasis?: AnswerBasis;
  webUnavailable?: boolean;
  pending?: boolean;
  note?: string;
  error?: string;
  errorCode?: string;
}

/**
 * Only http(s) URLs become links. Web citation URLs normally come
 * from the server's validated web search, but a stored/crafted
 * javascript:/data: URL must never render as a clickable anchor:
 * render it as plain text instead (Phase 12 hardening).
 */
function safeWebHref(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    return url.protocol === "http:" || url.protocol === "https:"
      ? raw
      : undefined;
  } catch {
    return undefined;
  }
}

/** Compact web-citation label: domain only, not the full URL. */
function webHost(raw: string): string {
  try {
    return new URL(raw).hostname.replace(/^www\./, "");
  } catch {
    return raw;
  }
}

function renderCitationToken(
  token: string,
  citations: Citation[],
  webCitations: WebCitation[],
  onShowSource: (citation: Citation) => void,
  citationLabel: (n: number, title: string) => string,
  webCitationLabel: (n: number, title: string) => string,
): ReactNode | null {
  const webMatch = /^\[W(\d+)\]$/.exec(token);
  if (webMatch) {
    const web = webCitations.find((c) => c.n === Number(webMatch[1]));
    if (!web) return null;
    const href = safeWebHref(web.url);
    if (!href) {
      return (
        <span className="citation-chip mx-0.5">
          W{web.n}
          <span className="sr-only">
            {" "}
            — {webCitationLabel(web.n, web.title)}
          </span>
        </span>
      );
    }
    return (
      <a
        href={href}
        target="_blank"
        rel="noreferrer noopener"
        className="citation-chip mx-0.5"
        aria-label={webCitationLabel(web.n, web.title)}
      >
        W{web.n}
      </a>
    );
  }
  const match = /^\[(\d+)\]$/.exec(token);
  const citation = match
    ? citations.find((c) => c.n === Number(match[1]))
    : undefined;
  if (!citation) return null;
  return (
    <button
      type="button"
      className="citation-chip mx-0.5"
      aria-label={citationLabel(citation.n, citation.source_title)}
      onClick={() => onShowSource(citation)}
    >
      {citation.n}
    </button>
  );
}

/** Honest basis label under an assistant answer (Phase 7 UI). */
function basisNote(
  t: (key: string) => string,
  basis?: AnswerBasis,
  webUnavailable?: boolean,
): string | undefined {
  switch (basis) {
    case "sources_web_checked":
      return t("workspace.webChecked");
    case "from_web":
      return t("workspace.fromWeb");
    case "general":
      return webUnavailable
        ? t("workspace.generalUnverified")
        : t("workspace.notFromSources");
    case "sources":
      return webUnavailable ? t("workspace.webCheckUnavailable") : undefined;
    case "sources_dont_cover":
      return t("workspace.sourcesDontCover");
    default:
      return undefined;
  }
}

function MessageView({
  role,
  content,
  citations,
  webCitations = [],
  answerBasis,
  webUnavailable,
  note,
  error,
  errorCode,
  pending,
  messageId,
  onShowSource,
  onSaveToNote,
  onRegenerate,
}: {
  role: "user" | "assistant";
  content: string;
  citations: Citation[];
  webCitations?: WebCitation[];
  answerBasis?: AnswerBasis;
  webUnavailable?: boolean;
  note?: string;
  error?: string;
  errorCode?: string;
  pending?: boolean;
  messageId?: string;
  onShowSource: (citation: Citation) => void;
  onSaveToNote?: (input: {
    content: string;
    citations: Citation[];
    messageId?: string;
  }) => Promise<void>;
  /** Resend the last question for a fresh answer (Phase 7). */
  onRegenerate?: () => void;
}) {
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">(
    "idle",
  );
  const [saveState, setSaveState] = useState<
    "idle" | "saving" | "saved" | "failed"
  >("idle");
  const { t } = useTranslation();
  if (role === "user") {
    return (
      <div className="flex justify-end">
        <div className="max-w-[85%] rounded-3xl rounded-br-lg bg-primary px-4 py-2.5 text-primary-foreground sm:max-w-[75%]">
          <p className="sr-only">{t("workspace.you")}</p>
          <p className="whitespace-pre-wrap text-[15px] leading-relaxed">
            {content}
          </p>
        </div>
      </div>
    );
  }
  return (
    <div className="glass app-panel px-4 py-3.5">
      <p className="sr-only">{t("workspace.assistant")}</p>
      {content ? (
        <div>
          <Markdown
            content={content}
            renderCitation={(token) =>
              renderCitationToken(
                token,
                citations,
                webCitations,
                onShowSource,
                (n, title) => t("workspace.citationLabel", { n, title }),
                (n, title) => t("workspace.webCitationLabel", { n, title }),
              )
            }
          />
          {pending ? <span className="ask-caret" aria-hidden="true" /> : null}
        </div>
      ) : pending ? (
        <p
          aria-busy="true"
          className="flex items-center gap-2 text-sm text-muted-foreground"
        >
          <Loader2 aria-hidden="true" className="size-4 animate-spin" />
          {t("workspace.thinking")}
        </p>
      ) : null}
      {(note ?? basisNote(t, answerBasis, webUnavailable)) ? (
        <p className="mt-2 text-xs font-medium text-muted-foreground">
          {note ?? basisNote(t, answerBasis, webUnavailable)}
        </p>
      ) : null}
      {error ? (
        <div role="alert" className="mt-2 text-sm text-destructive-text">
          <p className="flex items-start gap-2">
            <AlertCircle
              aria-hidden="true"
              className="mt-0.5 size-4 shrink-0"
            />
            {error}
          </p>
          {errorCode === "rate_limited" ? (
            <p className="mt-1 pl-6">{t("workspace.errorWait")}</p>
          ) : errorCode ? (
            <p className="mt-1 pl-6">
              <Link
                to="/app/connect"
                className="font-semibold underline underline-offset-4"
              >
                {errorCode === "auth_failed"
                  ? t("workspace.errorReconnect")
                  : errorCode === "no_credits"
                    ? t("workspace.errorAddCredits")
                    : t("workspace.errorChooseAnother")}
              </Link>
            </p>
          ) : null}
        </div>
      ) : null}
      {content && !pending ? (
        <div className="mt-2.5 flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => {
              const done = () => setCopyState("copied");
              const fail = () => setCopyState("failed");
              if (navigator.clipboard?.writeText) {
                navigator.clipboard.writeText(content).then(done, fail);
              } else {
                fail();
              }
            }}
            className="inline-flex min-h-9 items-center gap-1.5 rounded-full bg-secondary px-3 text-xs font-semibold text-secondary-foreground transition-colors hover:text-foreground"
          >
            {copyState === "copied" ? (
              <Check aria-hidden="true" className="size-3.5" />
            ) : (
              <Copy aria-hidden="true" className="size-3.5" />
            )}
            {copyState === "copied"
              ? t("workspace.copiedAnswer")
              : t("workspace.copyAnswer")}
          </button>
          {onRegenerate ? (
            <button
              type="button"
              onClick={onRegenerate}
              className="inline-flex min-h-9 items-center gap-1.5 rounded-full bg-secondary px-3 text-xs font-semibold text-secondary-foreground transition-colors hover:text-foreground"
            >
              <RefreshCw aria-hidden="true" className="size-3.5" />
              {t("workspace.regenerateAnswer")}
            </button>
          ) : null}
          {copyState === "failed" ? (
            <span role="alert" className="text-xs text-destructive-text">
              {t("workspace.copyAnswerFailed")}
            </span>
          ) : null}
          {onSaveToNote ? (
            <>
              <button
                type="button"
                disabled={saveState === "saving" || saveState === "saved"}
                onClick={() => {
                  setSaveState("saving");
                  onSaveToNote({ content, citations, messageId })
                    .then(() => setSaveState("saved"))
                    .catch(() => setSaveState("failed"));
                }}
                className="inline-flex min-h-9 items-center gap-1.5 rounded-full bg-secondary px-3 text-xs font-semibold text-secondary-foreground transition-colors hover:text-foreground disabled:opacity-70"
              >
                {saveState === "saving" ? (
                  <Loader2
                    aria-hidden="true"
                    className="size-3.5 animate-spin"
                  />
                ) : (
                  <NotebookPen aria-hidden="true" className="size-3.5" />
                )}
                {saveState === "saved"
                  ? t("workspace.savedToNote")
                  : t("workspace.saveToNote")}
              </button>
              {saveState === "failed" ? (
                <span role="alert" className="text-xs text-destructive-text">
                  {t("workspace.saveToNoteFailed")}
                </span>
              ) : null}
            </>
          ) : null}
        </div>
      ) : null}
      {citations.length > 0 ? (
        <div className="mt-2 border-t border-[var(--glass-border)] pt-2">
          <h2 className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
            {t("workspace.citationsLabel")}
          </h2>
          <ul className="mt-1 space-y-0.5">
            {citations.map((citation) => (
              <li key={`${citation.n}-${citation.chunk_id}`}>
                <button
                  type="button"
                  onClick={() => onShowSource(citation)}
                  aria-label={t("workspace.openSourceViewer", {
                    title: citation.source_title,
                  })}
                  className="flex w-full items-center gap-2 rounded-lg px-1.5 py-1 text-left transition-colors hover:bg-muted"
                >
                  <span className="citation-chip shrink-0">{citation.n}</span>
                  <span className="min-w-0">
                    <span className="block truncate text-[13px] font-medium leading-tight">
                      {citation.source_title}
                      {citation.page
                        ? ` · ${t("workspace.page", { page: citation.page })}`
                        : ""}
                    </span>
                    <span className="block truncate text-[11px] leading-tight text-muted-foreground">
                      {citation.quote}
                    </span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      {webCitations.length > 0 ? (
        <div className="mt-2 border-t border-[var(--glass-border)] pt-2">
          <h2 className="text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
            {t("workspace.webCitationsLabel")}
          </h2>
          <ul className="mt-1 space-y-0.5">
            {webCitations.map((web) => {
              const href = safeWebHref(web.url);
              const entryClass =
                "flex w-full items-center gap-2 rounded-lg px-1.5 py-1 text-left transition-colors hover:bg-muted";
              const entry = (
                <>
                  <span className="citation-chip shrink-0">W{web.n}</span>
                  <span className="min-w-0">
                    <span className="block truncate text-[13px] font-medium leading-tight">
                      {web.title}
                    </span>
                    <span className="block truncate text-[11px] leading-tight text-muted-foreground">
                      {webHost(web.url)}
                    </span>
                  </span>
                </>
              );
              return (
                <li key={`W${web.n}-${web.url}`}>
                  {href ? (
                    <a
                      href={href}
                      target="_blank"
                      rel="noreferrer noopener"
                      aria-label={t("workspace.webCitationLabel", {
                        n: web.n,
                        title: web.title,
                      })}
                      className={entryClass}
                    >
                      {entry}
                    </a>
                  ) : (
                    <div className={entryClass}>{entry}</div>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ) : null}
    </div>
  );
}

export function ChatPanel({
  notebookId,
  enabledSourceIds,
  usable,
  language,
  voiceCapture = false,
  onShowSource,
  onSaveToNote,
  pendingSelection,
  onClearSelection,
}: {
  notebookId: string;
  enabledSourceIds: string[];
  usable?: { connection: ProviderConnection; model: string };
  language?: string;
  /** Server voice_capture flag: shows the dictation mic. */
  voiceCapture?: boolean;
  onShowSource: (citation: Citation) => void;
  pendingSelection?: {
    text: string;
    sourceId: string;
    sourceTitle: string;
    anchor?: TextAnchor;
  };
  onClearSelection?: () => void;
  onSaveToNote?: (input: {
    content: string;
    citations: Citation[];
    messageId?: string;
  }) => Promise<void>;
}) {
  const { t } = useTranslation();
  const online = useOnline();
  const { active, available, browserEngine, activeModelLabel } = useModelPaths(
    usable,
    notebookId,
  );
  const setModelPath = useUiStore((s) => s.setModelPath);
  const canChat = Boolean(active) && online;
  const queryClient = useQueryClient();
  const ids = useId();
  const [draft, setDraft] = useState("");
  // Answers use the notebook output language, set only in notebook
  // Settings (left sidebar) — no per-chat selector in the composer.
  const answerLanguage = languageCode(language);
  const [local, setLocal] = useState<LocalMessage[]>([]);
  const [streaming, setStreaming] = useState(false);
  const [banner, setBanner] = useState<string | undefined>();
  const abortRef = useRef<AbortController | undefined>(undefined);
  const composerRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (pendingSelection) composerRef.current?.focus();
  }, [pendingSelection]);
  const endRef = useRef<HTMLDivElement>(null);

  const chats = useQuery({
    queryKey: chatsQueryKey(notebookId),
    queryFn: () => listChats(notebookId),
  });
  const activeChatId = chats.data?.[0]?.id;

  const messages = useQuery({
    queryKey: messagesQueryKey(activeChatId ?? "none"),
    // One chat view, no Load-more UI: fetch the widest page the API
    // allows so a long conversation is not silently cut at 200.
    queryFn: () => listMessages(activeChatId as string, { limit: 500 }),
    enabled: Boolean(activeChatId),
  });

  const serverMessages: Message[] = messages.data ?? [];
  const lastQuestion = [...serverMessages, ...local]
    .filter((m) => m.role === "user" && m.content)
    .at(-1)?.content;
  const lastAssistantId = [...serverMessages, ...local]
    .filter((m) => m.role === "assistant")
    .at(-1)?.id;
  const regenerate =
    lastQuestion && canChat && !streaming
      ? () => void send(lastQuestion)
      : undefined;
  const isEmpty = serverMessages.length === 0 && local.length === 0;

  useEffect(() => {
    if (typeof endRef.current?.scrollIntoView === "function") {
      endRef.current.scrollIntoView({ block: "end" });
    }
  }, [serverMessages.length, local]);

  const createChatMutation = useMutation({
    mutationFn: () => createChat(notebookId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({
        queryKey: chatsQueryKey(notebookId),
      });
    },
  });

  async function send(content: string) {
    setBanner(undefined);
    const userLocal: LocalMessage = {
      id: `local-user-${Date.now()}`,
      role: "user",
      content,
      citations: [],
      webCitations: [],
    };
    const assistantLocal: LocalMessage = {
      id: `local-assistant-${Date.now()}`,
      role: "assistant",
      content: "",
      citations: [],
      webCitations: [],
      pending: true,
    };
    setLocal((prev) => [...prev, userLocal, assistantLocal]);
    setStreaming(true);
    const controller = new AbortController();
    abortRef.current = controller;

    const patchAssistant = (patch: Partial<LocalMessage>) =>
      setLocal((prev) =>
        prev.map((m) => (m.id === assistantLocal.id ? { ...m, ...patch } : m)),
      );

    try {
      const chatId =
        activeChatId ?? (await createChatMutation.mutateAsync()).id;
      let doneNote: string | undefined;
      let doneBasis: AnswerBasis | undefined;
      let doneWebUnavailable = false;
      if (browserEngine) {
        const history = [
          ...serverMessages.map((m) => ({ role: m.role, content: m.content })),
          ...local
            .filter((m) => m.content)
            .map((m) => ({ role: m.role, content: m.content })),
        ];
        const result = await answerOnDevice({
          engine: browserEngine,
          notebookId,
          chatId,
          question: content,
          language: answerLanguage,
          sourceIds: enabledSourceIds,
          history,
          selection: pendingSelection
            ? {
                text: pendingSelection.text,
                source_id: pendingSelection.sourceId,
                anchor: pendingSelection.anchor,
              }
            : undefined,
          signal: controller.signal,
          onToken: (text) => patchAssistant({ content: text }),
          onCitations: (citations) => patchAssistant({ citations }),
        });
        if (result.mockedSave) doneNote = t("workspace.savedOnDeviceOnly");
        patchAssistant({ pending: false, note: doneNote });
        await queryClient.invalidateQueries({
          queryKey: messagesQueryKey(chatId),
        });
        await queryClient.invalidateQueries({
          queryKey: chatsQueryKey(notebookId),
        });
        if (!result.mockedSave) {
          setLocal((prev) =>
            prev.filter(
              (m) => m.id !== userLocal.id && m.id !== assistantLocal.id,
            ),
          );
        }
        return;
      }
      await streamChatMessage(
        chatId,
        {
          content,
          language: answerLanguage,
          sourceIds: enabledSourceIds,
          connectionId: usable?.connection.id,
          model: usable?.model,
          selection: pendingSelection
            ? {
                text: pendingSelection.text,
                source_id: pendingSelection.sourceId,
                anchor: pendingSelection.anchor,
              }
            : undefined,
        },
        {
          onToken: (text) =>
            setLocal((prev) =>
              prev.map((m) =>
                m.id === assistantLocal.id
                  ? { ...m, content: m.content + text }
                  : m,
              ),
            ),
          onCitations: (citations, webCitations) =>
            patchAssistant({ citations, webCitations }),
          onDone: (done) => {
            doneBasis = done.answer_basis;
            doneWebUnavailable = Boolean(done.web_unavailable);
            if (!doneBasis && done.not_from_sources) {
              doneNote = t("workspace.notFromSources");
            }
          },
        },
        controller.signal,
      );
      patchAssistant({
        pending: false,
        note: doneNote,
        answerBasis: doneBasis,
        webUnavailable: doneWebUnavailable,
      });
      // Server copy is authoritative once persisted.
      await queryClient.invalidateQueries({
        queryKey: messagesQueryKey(chatId),
      });
      await queryClient.invalidateQueries({
        queryKey: chatsQueryKey(notebookId),
      });
      setLocal((prev) =>
        prev.filter((m) => m.id !== userLocal.id && m.id !== assistantLocal.id),
      );
    } catch (err) {
      if (controller.signal.aborted) {
        patchAssistant({ pending: false, note: t("workspace.stopped") });
      } else if (err instanceof ChatStreamError) {
        patchAssistant({
          pending: false,
          error: err.message,
          errorCode: err.code,
        });
      } else if (browserEngine) {
        patchAssistant({
          pending: false,
          error: t("workspace.onDeviceAnswerFailed"),
        });
      } else if (err instanceof ApiProblemError && err.status === 422) {
        setLocal((prev) => prev.filter((m) => m.id !== assistantLocal.id));
        setBanner(t("workspace.noConnection"));
      } else {
        patchAssistant({ pending: false, error: t("workspace.chatFailed") });
      }
    } finally {
      setStreaming(false);
      abortRef.current = undefined;
    }
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const content = draft.trim();
    if (!content || streaming || !canChat) return;
    setDraft("");
    onClearSelection?.();
    void send(content);
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault();
      event.currentTarget.form?.requestSubmit();
    }
  }

  return (
    <section
      aria-label={t("workspace.chat")}
      className="flex min-h-0 flex-1 flex-col"
    >
      <div className="chat-scroll min-h-0 flex-1 overflow-y-auto px-0.5 py-2">
        {chats.isPending || (activeChatId && messages.isPending) ? (
          <p
            aria-busy="true"
            className="flex items-center gap-2 px-1 py-4 text-sm text-muted-foreground"
          >
            <Loader2 aria-hidden="true" className="size-4 animate-spin" />
            {t("shell.loading")}
          </p>
        ) : isEmpty ? (
          <div className="flex h-full flex-col items-center justify-center px-4 py-10 text-center">
            <h2 className="text-2xl font-bold tracking-tight sm:text-3xl">
              {t("workspace.chatEmptyTitle")}{" "}
              <span className="serif-accent">
                {t("workspace.chatEmptyAccent")}
              </span>
            </h2>
            <p className="mt-2 max-w-sm text-sm text-muted-foreground">
              {t("workspace.chatEmptyBody")}
            </p>
          </div>
        ) : (
          <div className="mx-auto flex w-full max-w-3xl flex-col gap-3 pb-2">
            {serverMessages.map((message) => (
              <MessageView
                key={message.id}
                role={message.role}
                content={message.content}
                citations={message.citations.items}
                webCitations={message.web_citations?.items ?? []}
                answerBasis={message.answer_basis}
                webUnavailable={message.web_unavailable}
                messageId={message.id}
                onShowSource={onShowSource}
                onSaveToNote={onSaveToNote}
                onRegenerate={
                  message.id === lastAssistantId ? regenerate : undefined
                }
              />
            ))}
            {local.map((message) => (
              <MessageView
                key={message.id}
                role={message.role}
                content={message.content}
                citations={message.citations}
                webCitations={message.webCitations}
                answerBasis={message.answerBasis}
                webUnavailable={message.webUnavailable}
                note={message.note}
                error={message.error}
                errorCode={message.errorCode}
                pending={message.pending}
                onShowSource={onShowSource}
                onSaveToNote={onSaveToNote}
                onRegenerate={
                  message.id === lastAssistantId && !message.pending
                    ? regenerate
                    : undefined
                }
              />
            ))}
            <div ref={endRef} />
          </div>
        )}
      </div>

      {banner ? (
        <p
          role="alert"
          className="mx-auto mb-2 flex w-full max-w-3xl flex-wrap items-center gap-2 rounded-2xl bg-destructive px-4 py-2.5 text-sm font-medium text-destructive-foreground"
        >
          <AlertCircle aria-hidden="true" className="size-4 shrink-0" />
          {banner}
          <Link to="/app/connect" className="underline underline-offset-4">
            {t("connect.bannerAction")}
          </Link>
        </p>
      ) : null}

      <form onSubmit={onSubmit} className="mx-auto w-full max-w-3xl pb-1">
        {pendingSelection ? (
          <div className="mb-2 flex items-start gap-2 rounded-2xl bg-secondary px-3 py-2 text-secondary-foreground">
            <Quote aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            <p className="min-w-0 flex-1 text-xs leading-relaxed">
              <span className="font-semibold">
                {t("workspace.askAboutSelection")} ·{" "}
                {pendingSelection.sourceTitle}
                {pendingSelection.anchor
                  ? ` · ${t("workspace.page", { page: pendingSelection.anchor.page })}`
                  : ""}
              </span>
              <span className="mt-0.5 line-clamp-2 block">
                {pendingSelection.text}
              </span>
            </p>
            <button
              type="button"
              aria-label={t("workspace.clearSelection")}
              onClick={onClearSelection}
              className="flex size-8 shrink-0 items-center justify-center rounded-full hover:bg-muted"
            >
              <X aria-hidden="true" className="size-4" />
            </button>
          </div>
        ) : null}
        <p
          className="flex flex-wrap items-center gap-1.5 px-1 pb-1.5 text-xs text-muted-foreground"
          aria-live="polite"
        >
          <span className="inline-flex items-center gap-1 rounded-full bg-secondary px-2.5 py-1 font-semibold text-secondary-foreground">
            {enabledSourceIds.length > 0
              ? t("workspace.selectedSources", {
                  count: enabledSourceIds.length,
                })
              : t("workspace.noSourcesOn")}
          </span>
          {activeModelLabel
            ? t("workspace.answeringWith", { model: activeModelLabel })
            : ""}
        </p>
        <ModelPicker notebookId={notebookId} usable={usable} />
        {available.length > 1 ? (
          <div
            role="group"
            aria-label={t("workspace.modelPickerLabel")}
            className="flex flex-wrap gap-1 px-2 pb-2"
          >
            {available.map((path: ModelPath) => (
              <button
                key={path}
                type="button"
                aria-pressed={active === path}
                onClick={() => setModelPath(path)}
                className={cn(
                  "min-h-9 rounded-full px-3 text-xs font-semibold transition-colors",
                  active === path
                    ? "bg-primary text-primary-foreground"
                    : "bg-secondary text-secondary-foreground hover:text-foreground",
                )}
              >
                {path === "connection"
                  ? t("workspace.pathConnection")
                  : path === "on-device"
                    ? t("workspace.pathOnDevice")
                    : t("workspace.pathLocal")}
              </button>
            ))}
          </div>
        ) : null}
        <div
          className={cn(
            "glass-strong relative flex items-end gap-2 rounded-[1.75rem] p-2",
            !active && "opacity-80",
          )}
        >
          <label htmlFor={`${ids}-composer`} className="sr-only">
            {t("workspace.chat")}
          </label>
          <textarea
            ref={composerRef}
            id={`${ids}-composer`}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={onKeyDown}
            rows={1}
            maxLength={10000}
            disabled={!canChat}
            placeholder={
              !online
                ? t("shell2.offline")
                : active
                  ? t("workspace.composerPlaceholder")
                  : t("workspace.connectModelPlaceholder")
            }
            className="max-h-36 min-h-11 min-w-0 flex-1 resize-none bg-transparent px-3 py-2.5 text-base text-foreground placeholder:text-muted-foreground focus-visible:outline-none disabled:cursor-not-allowed sm:text-[15px]"
          />
          {voiceCapture ? (
            <Suspense fallback={null}>
              <ChatDictation
                language={language}
                disabled={streaming}
                onTranscript={(text) => {
                  // Editable draft only: dictation never sends.
                  setDraft((prev) =>
                    (prev.trim() ? `${prev.trimEnd()} ${text}` : text).slice(
                      0,
                      10000,
                    ),
                  );
                  composerRef.current?.focus();
                }}
              />
            </Suspense>
          ) : null}
          {streaming ? (
            <Button
              type="button"
              size="icon"
              className="shrink-0"
              aria-label={t("workspace.stop")}
              onClick={() => abortRef.current?.abort()}
            >
              <Square aria-hidden="true" />
            </Button>
          ) : active ? (
            <Button
              type="submit"
              size="icon"
              className="shrink-0"
              aria-label={t("workspace.send")}
              disabled={!draft.trim()}
            >
              <ArrowUp aria-hidden="true" />
            </Button>
          ) : (
            <Button asChild className="shrink-0">
              <Link to="/app/start">
                {t("workspace.connectModelPlaceholder")}
              </Link>
            </Button>
          )}
        </div>
      </form>
    </section>
  );
}
