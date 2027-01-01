// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from "@tanstack/react-query";
import { Loader2, Square, X } from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { connectionsQueryKey, listConnections } from "@/lib/api/connections";
import { cn } from "@/lib/utils";

import {
  browserSpeechSupported,
  hasDictationConsent,
  loadDictationMode,
  pickCloudConnection,
  saveDictationChoice,
  startBrowserDictation,
  transcribeViaCloud,
  type CloudDictationTarget,
  type DictationMode,
} from "./dictation";
import { DictationModeChoice } from "./DictationModeChoice";
import { transcribeOnDevice, type Transcription } from "./transcribe";
import {
  MIC_CONSTRAINTS,
  loadWhisperModelChoice,
  pickRecorderMimeType,
  saveWhisperModelChoice,
  whisperLanguageHint,
  type WhisperModelChoice as Choice,
} from "./whisper";

const MAX_DICTATION_SECONDS = 120;

type Phase = "idle" | "settings" | "recording" | "transcribing";

function formatElapsed(totalSeconds: number): string {
  const seconds = Math.max(0, Math.floor(totalSeconds));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

/** 5 vertical rounded bars, varying heights, drawn in currentColor. */
function WaveformIcon() {
  const bars = [
    { x: 2, height: 5 },
    { x: 6, height: 11 },
    { x: 10, height: 17 },
    { x: 14, height: 9 },
    { x: 18, height: 13 },
  ];
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 24 24"
      fill="currentColor"
      className="size-5"
    >
      {bars.map((bar) => (
        <rect
          key={bar.x}
          x={bar.x}
          y={12 - bar.height / 2}
          width="2.6"
          height={bar.height}
          rx="1.3"
        />
      ))}
    </svg>
  );
}

/**
 * Chat dictation: record, transcribe in the chosen mode (cloud via
 * the user's own connected provider, browser speech, or on-device
 * Whisper), and hand the text to the composer as an editable
 * draft. It never sends the message. The first tap shows the
 * settings sheet (mode choice with honest costs/privacy) before
 * the microphone opens; later taps record straight away in the
 * saved mode. Rendered by ChatPanel only while the voice_capture
 * flag is on (which is also when connections are fetched).
 */
export function ChatDictation({
  language,
  onTranscript,
  disabled = false,
}: {
  /** Notebook output language, used as the transcription hint. */
  language?: string;
  onTranscript: (text: string) => void;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const ids = useId();
  const [phase, setPhase] = useState<Phase>("idle");
  const [mode, setMode] = useState<DictationMode>(
    () => loadDictationMode() ?? "device",
  );
  const [model, setModel] = useState<Choice>(() => loadWhisperModelChoice());
  const [elapsed, setElapsed] = useState(0);
  const [progress, setProgress] = useState(0);
  const [status, setStatus] = useState<string | undefined>();
  const [error, setError] = useState<string | undefined>();
  const [sheetNotice, setSheetNotice] = useState<string | undefined>();
  const [interim, setInterim] = useState("");

  const connectionsQuery = useQuery({
    queryKey: connectionsQueryKey,
    queryFn: () => listConnections(),
  });
  const pickedCloud = useMemo(
    () => pickCloudConnection(connectionsQuery.data),
    [connectionsQuery.data],
  );
  const browserSupported = browserSpeechSupported();

  const dictateButtonRef = useRef<HTMLButtonElement>(null);
  const settingsStartRef = useRef<HTMLButtonElement>(null);
  const recorderRef = useRef<MediaRecorder | undefined>(undefined);
  const streamRef = useRef<MediaStream | undefined>(undefined);
  const chunksRef = useRef<Blob[]>([]);
  const startedAtRef = useRef(0);
  const discardRef = useRef(false);
  const transcriptionRef = useRef<Transcription | undefined>(undefined);
  const cloudAbortRef = useRef<AbortController | undefined>(undefined);
  const browserStopRef = useRef<(() => void) | undefined>(undefined);
  const modeRef = useRef<DictationMode>(mode);
  modeRef.current = mode;
  const modeEditedRef = useRef(false);
  const phaseRef = useRef<Phase>("idle");
  phaseRef.current = phase;

  function chooseModel(choice: Choice) {
    setModel(choice);
    saveWhisperModelChoice(choice);
  }

  function chooseMode(next: DictationMode) {
    modeEditedRef.current = true;
    setMode(next);
  }

  function stopTracks() {
    streamRef.current?.getTracks().forEach((track) => track.stop());
    streamRef.current = undefined;
  }

  // Preferred mode when nothing is saved yet.
  function defaultMode(): DictationMode {
    if (pickedCloud) return "cloud";
    if (browserSupported) return "browser";
    return "device";
  }

  // Release the microphone, worker, upload and recogniser on
  // unmount, always. Discard first so a late browser final cannot
  // insert text into a gone composer.
  useEffect(
    () => () => {
      discardRef.current = true;
      try {
        browserStopRef.current?.();
      } catch {
        // Recognition was already gone.
      }
      cloudAbortRef.current?.abort();
      streamRef.current?.getTracks().forEach((track) => track.stop());
      transcriptionRef.current?.cancel();
    },
    [],
  );

  // Focus the settings action when the sheet opens; Escape closes
  // it and returns focus to the dictate button.
  useEffect(() => {
    if (phase === "settings") settingsStartRef.current?.focus();
  }, [phase]);

  // While the sheet is up and the user has not picked yet, follow
  // the best available default (connections may load after the tap).
  useEffect(() => {
    if (
      phase === "settings" &&
      !modeEditedRef.current &&
      !loadDictationMode()
    ) {
      setMode(defaultMode());
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [phase, pickedCloud, browserSupported]);

  // Elapsed timer + cap: at the limit, stop and transcribe what
  // was captured rather than discarding it.
  useEffect(() => {
    if (phase !== "recording") return;
    const timer = setInterval(() => {
      const total = (Date.now() - startedAtRef.current) / 1000;
      setElapsed(total);
      if (total >= MAX_DICTATION_SECONDS) {
        if (modeRef.current === "browser") {
          browserStopRef.current?.();
        } else {
          recorderRef.current?.stop();
        }
      }
    }, 250);
    return () => clearInterval(timer);
  }, [phase]);

  function insertText(text: string) {
    const trimmed = text.trim();
    if (trimmed) {
      onTranscript(trimmed);
      setStatus(t("voice.chatDictateInserted"));
    } else {
      setStatus(t("voice.chatDictateNoSpeech"));
    }
  }

  async function transcribeCloud(
    blob: Blob,
    target: CloudDictationTarget,
    connectionId: string | undefined,
  ) {
    setPhase("transcribing");
    setStatus(t("voice.dictationTranscribingCloud", { label: target.label }));
    const controller = new AbortController();
    cloudAbortRef.current = controller;
    const durationMs = Math.min(
      600_000,
      Math.max(1, Date.now() - startedAtRef.current),
    );
    try {
      const result = await transcribeViaCloud(blob, {
        durationMs,
        language: whisperLanguageHint(language, i18n.language),
        signal: controller.signal,
        connectionId,
      });
      insertText(result.text);
      setPhase("idle");
    } catch (cloudError) {
      if (
        controller.signal.aborted ||
        (cloudError instanceof Error && cloudError.name === "AbortError")
      ) {
        setStatus(undefined);
      } else if (cloudError instanceof TypeError) {
        // Network failure: fetch's message would not help the user.
        setError(t("voice.dictationCloudFailed"));
        setStatus(undefined);
      } else {
        // The server's problem detail, shown honestly.
        setError(
          cloudError instanceof Error && cloudError.message
            ? cloudError.message
            : t("voice.dictationCloudFailed"),
        );
        setStatus(undefined);
      }
      setPhase("idle");
    } finally {
      if (cloudAbortRef.current === controller) {
        cloudAbortRef.current = undefined;
      }
    }
  }

  async function transcribeDevice(blob: Blob) {
    setPhase("transcribing");
    setProgress(0);
    setStatus(t("voice.chatDictateTranscribing", { progress: 0 }));
    const job = transcribeOnDevice(
      blob,
      (value) => {
        const percent = Math.round(value * 100);
        setProgress(percent);
        setStatus(t("voice.chatDictateTranscribing", { progress: percent }));
      },
      {
        model,
        language: whisperLanguageHint(language, i18n.language),
      },
    );
    transcriptionRef.current = job;
    try {
      insertText(await job.promise);
      setPhase("idle");
    } catch (transcribeError) {
      if (
        transcribeError instanceof Error &&
        transcribeError.message === "cancelled"
      ) {
        setStatus(undefined);
      } else {
        setError(t("voice.chatDictateFailed"));
        setStatus(undefined);
      }
      setPhase("idle");
    } finally {
      transcriptionRef.current = undefined;
    }
  }

  function startBrowserRecording() {
    if (!window.isSecureContext) {
      setError(t("voice.insecure"));
      setPhase("idle");
      return;
    }
    discardRef.current = false;
    setInterim("");
    startedAtRef.current = Date.now();
    setElapsed(0);
    browserStopRef.current = startBrowserDictation({
      language: whisperLanguageHint(language, i18n.language) ?? i18n.language,
      onInterim: (text) => {
        if (!discardRef.current) setInterim(text);
      },
      onFinal: (text) => {
        browserStopRef.current = undefined;
        if (discardRef.current) {
          setStatus(undefined);
          setPhase("idle");
          return;
        }
        setInterim("");
        insertText(text);
        setPhase("idle");
      },
      onError: (browserError) => {
        browserStopRef.current = undefined;
        setInterim("");
        setPhase("idle");
        if (browserError.message.includes("no-speech")) {
          setStatus(t("voice.chatDictateNoSpeech"));
        } else if (
          browserError.message.includes("not-allowed") ||
          browserError.message.includes("service-not-allowed")
        ) {
          setError(t("voice.micDenied"));
        } else if (browserError.message.includes("audio-capture")) {
          setError(t("voice.micMissing"));
        } else {
          setError(t("voice.chatDictateFailed"));
        }
      },
    });
    setPhase("recording");
    setStatus(t("voice.chatDictateRecording", { time: "0:00" }));
  }

  async function startRecording(recordingMode: DictationMode) {
    setError(undefined);
    setStatus(undefined);
    setInterim("");
    if (recordingMode === "browser") {
      startBrowserRecording();
      return;
    }
    if (!window.isSecureContext) {
      setError(t("voice.insecure"));
      setPhase("idle");
      return;
    }
    if (
      typeof MediaRecorder === "undefined" ||
      !navigator.mediaDevices?.getUserMedia
    ) {
      setError(t("voice.unsupported"));
      setPhase("idle");
      return;
    }
    let stream: MediaStream;
    try {
      stream = await navigator.mediaDevices.getUserMedia(MIC_CONSTRAINTS);
    } catch (micError) {
      const name = micError instanceof DOMException ? micError.name : "";
      setError(
        name === "NotAllowedError" || name === "SecurityError"
          ? t("voice.micDenied")
          : name === "NotFoundError" || name === "OverconstrainedError"
            ? t("voice.micMissing")
            : t("voice.micFailed"),
      );
      setPhase("idle");
      return;
    }
    streamRef.current = stream;
    const picked = pickRecorderMimeType();
    const recorder = new MediaRecorder(
      stream,
      picked ? { mimeType: picked } : undefined,
    );
    recorderRef.current = recorder;
    chunksRef.current = [];
    discardRef.current = false;
    recorder.ondataavailable = (event) => {
      if (event.data.size > 0) chunksRef.current.push(event.data);
    };
    recorder.onstop = () => {
      stopTracks();
      recorderRef.current = undefined;
      if (discardRef.current) {
        setStatus(undefined);
        setPhase("idle");
        return;
      }
      const blob = new Blob(chunksRef.current, {
        type: recorder.mimeType || picked || "audio/webm",
      });
      if (recordingMode === "cloud") {
        const target = pickedCloud?.target ?? {
          label: "your provider",
          model: "",
          costKey: "custom" as const,
        };
        void transcribeCloud(blob, target, pickedCloud?.connection.id);
      } else {
        // Device mode is only ever started after an explicit
        // device choice (sheet or saved mode), so the Whisper
        // download can only happen here, on demand.
        void transcribeDevice(blob);
      }
    };
    startedAtRef.current = Date.now();
    setElapsed(0);
    recorder.start(1000);
    setPhase("recording");
    setStatus(t("voice.chatDictateRecording", { time: "0:00" }));
  }

  function openSettings(notice?: string) {
    setError(undefined);
    setStatus(undefined);
    setSheetNotice(notice);
    modeEditedRef.current = false;
    setMode(loadDictationMode() ?? defaultMode());
    setPhase("settings");
  }

  function onDictateTap() {
    if (phase === "recording") {
      if (modeRef.current === "browser") {
        browserStopRef.current?.();
      } else {
        recorderRef.current?.stop();
      }
      return;
    }
    if (phase !== "idle") return;
    // First tap ever, or a saved mode that is no longer usable:
    // the settings sheet comes first, mic stays closed.
    if (!hasDictationConsent()) {
      openSettings();
      return;
    }
    const saved = loadDictationMode();
    if (saved === "cloud" && connectionsQuery.isSuccess && !pickedCloud) {
      openSettings(t("voice.dictationConnectionGone"));
      return;
    }
    if (saved === "browser" && !browserSupported) {
      openSettings(t("voice.dictationModeBrowserUnavailable"));
      return;
    }
    const startMode = saved ?? defaultMode();
    setMode(startMode);
    void startRecording(startMode);
  }

  function effectiveMode(): DictationMode {
    if (mode === "cloud" && !pickedCloud) return defaultMode();
    if (mode === "browser" && !browserSupported) return "device";
    return mode;
  }

  function confirmSettings() {
    const chosen = effectiveMode();
    setMode(chosen);
    saveDictationChoice(chosen);
    setSheetNotice(undefined);
    void startRecording(chosen);
  }

  function cancelSettings() {
    setSheetNotice(undefined);
    setPhase("idle");
    dictateButtonRef.current?.focus();
  }

  function discardRecording() {
    discardRef.current = true;
    setInterim("");
    if (modeRef.current === "browser") {
      browserStopRef.current?.();
    } else {
      recorderRef.current?.stop();
    }
  }

  function cancelTranscription() {
    if (cloudAbortRef.current) {
      cloudAbortRef.current.abort();
    } else {
      transcriptionRef.current?.cancel();
    }
  }

  const panelOpen = phase !== "idle" || Boolean(error) || Boolean(status);

  return (
    <>
      {panelOpen ? (
        <div
          role={phase === "settings" ? "dialog" : undefined}
          aria-label={
            phase === "settings" ? t("voice.dictationSettingsTitle") : undefined
          }
          onKeyDown={(event) => {
            if (event.key === "Escape" && phase === "settings") {
              event.stopPropagation();
              cancelSettings();
            }
          }}
          className="absolute right-0 bottom-full z-20 mb-2 max-h-[calc(100dvh-8rem)] overflow-y-auto w-[min(24rem,calc(100vw-2rem))] rounded-3xl border border-[var(--glass-border)] bg-card p-4 text-card-foreground shadow-2xl"
        >
          {phase === "settings" ? (
            <div className="space-y-3">
              <h3 className="text-sm font-semibold">
                {t("voice.dictationSettingsTitle")}
              </h3>
              <p className="text-sm text-muted-foreground">
                {t("voice.chatDictatePrivacy")}
              </p>
              {sheetNotice ? (
                <p
                  role="alert"
                  className="rounded-xl bg-secondary px-3 py-2 text-sm text-secondary-foreground"
                >
                  {sheetNotice}
                </p>
              ) : null}
              <DictationModeChoice
                value={mode}
                onChange={chooseMode}
                cloudTarget={pickedCloud?.target}
                browserSupported={browserSupported}
                whisperModel={model}
                onWhisperModelChange={chooseModel}
                idPrefix={ids}
              />
              <div className="flex flex-wrap gap-2">
                <Button
                  ref={settingsStartRef}
                  type="button"
                  className="min-h-11 flex-1 rounded-full"
                  onClick={confirmSettings}
                >
                  <WaveformIcon />
                  {t("voice.chatDictateStart")}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  className="min-h-11 rounded-full"
                  onClick={cancelSettings}
                >
                  {t("voice.chatDictateCancel")}
                </Button>
              </div>
            </div>
          ) : phase === "recording" ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center gap-2">
                <p className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
                  <span
                    aria-hidden="true"
                    className="size-3 shrink-0 animate-pulse rounded-full bg-destructive"
                  />
                  {t("voice.chatDictateRecording", {
                    time: formatElapsed(elapsed),
                  })}
                </p>
                <Button
                  type="button"
                  size="sm"
                  className="min-h-11 rounded-full"
                  onClick={() => {
                    if (modeRef.current === "browser") {
                      browserStopRef.current?.();
                    } else {
                      recorderRef.current?.stop();
                    }
                  }}
                >
                  <Square aria-hidden="true" />
                  {t("voice.chatDictateStop")}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="min-h-11 rounded-full"
                  onClick={discardRecording}
                >
                  <X aria-hidden="true" />
                  {t("voice.chatDictateDiscard")}
                </Button>
              </div>
              {modeRef.current === "browser" && interim ? (
                <p className="text-sm text-muted-foreground">{interim}</p>
              ) : null}
            </div>
          ) : phase === "transcribing" ? (
            <div className="flex flex-wrap items-center gap-2">
              <p className="flex min-w-0 flex-1 items-center gap-2 text-sm font-semibold">
                <Loader2
                  aria-hidden="true"
                  className="size-4 shrink-0 animate-spin"
                />
                {modeRef.current === "cloud" ? (
                  (status ??
                  t("voice.dictationTranscribingCloud", {
                    label: pickedCloud?.target.label ?? "your provider",
                  }))
                ) : (
                  <>{t("voice.chatDictateTranscribing", { progress })}</>
                )}
              </p>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="min-h-11 rounded-full"
                onClick={cancelTranscription}
              >
                {t("voice.chatDictateCancelTranscribe")}
              </Button>
            </div>
          ) : error ? (
            <div className="space-y-3">
              <p role="alert" className="text-sm font-medium">
                {error}
              </p>
              <Button
                type="button"
                variant="outline"
                className="min-h-11 rounded-full"
                onClick={() => openSettings()}
              >
                {t("voice.dictationSettingsButton")}
              </Button>
            </div>
          ) : status ? (
            <div className="space-y-3">
              <p className="text-sm text-muted-foreground">{status}</p>
              <Button
                type="button"
                variant="outline"
                className="min-h-11 rounded-full"
                onClick={() => openSettings()}
              >
                {t("voice.dictationSettingsButton")}
              </Button>
            </div>
          ) : null}
        </div>
      ) : null}

      {/* Screen-reader announcements for every state change. */}
      <span aria-live="polite" className="sr-only">
        {phase === "recording"
          ? t("voice.chatDictateRecording", { time: formatElapsed(elapsed) })
          : phase === "transcribing"
            ? (status ?? "")
            : (error ?? status ?? "")}
      </span>

      <Button
        ref={dictateButtonRef}
        type="button"
        variant="ghost"
        size="icon"
        className={cn("shrink-0", phase === "recording" && "text-destructive")}
        aria-label={
          phase === "recording" ? t("voice.stop") : t("voice.chatDictate")
        }
        aria-expanded={phase === "settings"}
        disabled={disabled || phase === "transcribing"}
        onClick={onDictateTap}
      >
        {phase === "transcribing" ? (
          <Loader2 aria-hidden="true" className="animate-spin" />
        ) : phase === "recording" ? (
          <Square aria-hidden="true" />
        ) : (
          <WaveformIcon />
        )}
      </Button>
    </>
  );
}
